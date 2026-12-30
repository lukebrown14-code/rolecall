package store

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/thirdparty/fsnotify"
)

// commitFallbackInterval is the slow fallback poll used when fsnotify is watching the
// Workspace folder for database writes, avoiding 5x/sec idle PRAGMA data_version queries.
const commitFallbackInterval = 5 * time.Second

// WatchCommits observes commits from every writer, including other processes.
// SQLite data_version is comparable only on the same connection. Reserve one
// before the first HTTP request so there's no gap in which to miss a commit.
func (s *Store) WatchCommits(done <-chan struct{}, interval time.Duration, refresh func()) error {
	if !s.Imported() {
		return nil
	}
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		return err
	}
	stopped, started := s.watches.start(done)
	if !started {
		return conn.Close()
	}
	version := func() (int64, error) {
		var v int64
		err := conn.QueryRowContext(context.Background(), "PRAGMA data_version").Scan(&v)
		return v, err
	}
	last, err := version()
	if err != nil {
		_ = conn.Close()
		s.watches.running.Done()
		return err
	}
	var fsw *fsnotify.Watcher
	if w, err := fsnotify.NewWatcher(); err == nil {
		if err := w.Add(s.root); err == nil {
			fsw = w
		} else {
			_ = w.Close()
		}
	}
	go func() {
		defer s.watches.running.Done()
		defer func() { _ = conn.Close() }()
		if fsw != nil {
			defer func() { _ = fsw.Close() }()
			s.watchCommitsFS(stopped, fsw, interval, last, version, refresh)
			return
		}
		s.pollCommits(stopped, interval, last, version, refresh)
	}()
	return nil
}

// commitWatches are a Store's commit watchers. Each holds a connection to the database,
// which Close must see released: Windows renames and deletes no file that is held open.
type commitWatches struct {
	mu      sync.Mutex
	closing chan struct{}
	closed  bool
	running sync.WaitGroup
}

func newCommitWatches() *commitWatches { return &commitWatches{closing: make(chan struct{})} }

// start counts one watcher in, and returns what ends when done or the Store's Close does.
// It is false once the Store is closing.
func (w *commitWatches) start(done <-chan struct{}) (<-chan struct{}, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, false
	}
	w.running.Add(1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-done:
		case <-w.closing:
		}
	}()
	return stopped, true
}

// stop ends every watcher and waits until each has let go of the database.
func (w *commitWatches) stop() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.closing)
	}
	w.mu.Unlock()
	w.running.Wait()
}

func isDatabaseFile(name string) bool {
	base := filepath.Base(name)
	return base == databaseName || base == databaseName+"-wal"
}

func (s *Store) watchCommitsFS(done <-chan struct{}, fsw *fsnotify.Watcher, interval time.Duration, last int64, version func() (int64, error), refresh func()) {
	fallback := max(interval, commitFallbackInterval)
	tick := time.NewTicker(fallback)
	defer tick.Stop()
	check := s.commitCheck(last, version, refresh)
	var pending <-chan time.Time
	var timer *time.Timer
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			pending = nil
		}
	}
	defer stopTimer()
	for {
		select {
		case <-done:
			return
		case ev, ok := <-fsw.Events:
			if !ok {
				return
			}
			if ev.Op == fsnotify.Chmod || !isDatabaseFile(ev.Name) {
				continue
			}
			if timer == nil {
				timer = time.NewTimer(interval)
				pending = timer.C
			}
		case _, ok := <-fsw.Errors:
			if !ok {
				return
			}
			check()
		case <-pending:
			timer = nil
			pending = nil
			check()
		case <-tick.C:
			check()
		}
	}
}

// pollCommits calls refresh each time version, asked every interval until done, moves on
// from last.
func (s *Store) pollCommits(done <-chan struct{}, interval time.Duration, last int64, version func() (int64, error), refresh func()) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	check := s.commitCheck(last, version, refresh)
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			check()
		}
	}
}

// commitCheck returns a check that calls refresh when version has moved on since the one
// before. A failing check is recorded in the activity log once, until it succeeds or fails
// another way, so a lasting fault does not fill the log.
func (s *Store) commitCheck(last int64, version func() (int64, error), refresh func()) func() {
	failed := ""
	return func() {
		v, err := version()
		if err != nil {
			if err.Error() != failed {
				failed = err.Error()
				s.RecordActivity(Activity{Event: "background", Source: "commit_watch", Outcome: "failed", Error: failed})
			}
			return
		}
		failed = ""
		if v != last {
			last = v
			refresh()
		}
	}
}
