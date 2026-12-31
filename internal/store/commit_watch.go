package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/thirdparty/fsnotify"
)

// commitFallbackInterval is the slow fallback poll used when fsnotify is watching the
// Workspace folder for database writes, avoiding 5x/sec idle PRAGMA data_version queries.
const commitFallbackInterval = 5 * time.Second

// errNotWatched refuses a watcher once the Store is closing.
var errNotWatched = errors.New("this Workspace is closed, so it is not watched")

// WatchCommits observes commits from every writer, including other processes, until done or
// the Store's Close. SQLite data_version is comparable only on the same connection. Reserve
// one before the first HTTP request so there's no gap in which to miss a commit.
//
// Close does not wait for refresh, so refresh may call it, and may still be running after it.
func (s *Store) WatchCommits(done <-chan struct{}, interval time.Duration, refresh func()) error {
	if !s.Imported() {
		return nil
	}
	w, last, err := s.watches.start(s)
	if err != nil {
		return err
	}
	go func() {
		defer w.stop()
		select {
		case <-done:
		case <-w.stopped.Done():
		}
	}()
	go func() {
		defer s.watches.end(w)
		if w.files != nil {
			s.watchCommitsFS(w.stopped.Done(), w.files, interval, last, w.version, refresh)
			return
		}
		s.pollCommits(w.stopped.Done(), interval, last, w.version, refresh)
	}()
	return nil
}

// commitWatches are a Store's commit watchers. Each holds a connection to the database,
// which Close must see released: Windows renames and deletes no file that is held open.
type commitWatches struct {
	// closing is done once the Store begins to close, which stops every watcher.
	closing context.Context
	begin   context.CancelFunc
	// mu is held while a watcher starts and while the database closes, so neither passes the
	// other. No code of a caller runs under it.
	mu      sync.Mutex
	running map[*commitWatch]struct{}
}

func newCommitWatches() *commitWatches {
	closing, begin := context.WithCancel(context.Background())
	return &commitWatches{closing: closing, begin: begin, running: map[*commitWatch]struct{}{}}
}

// commitWatch is what one watcher holds open. files is nil where the folder cannot be watched.
type commitWatch struct {
	// stopped is done once the watcher is to end, which cancels its query.
	stopped context.Context
	stop    context.CancelFunc
	conn    *sql.Conn
	files   *fsnotify.Watcher
	once    sync.Once
	// querying keeps release from closing conn as a query begins: database/sql can then use a
	// connection that has gone, and panics.
	querying sync.Mutex
}

// version is the connection's data_version.
func (w *commitWatch) version() (v int64, err error) {
	w.querying.Lock()
	defer w.querying.Unlock()
	err = w.conn.QueryRowContext(w.stopped, "PRAGMA data_version").Scan(&v)
	return v, err
}

// release stops the watcher and closes what it holds. It waits for a query, which stop
// cancels, but not for a refresh. Every call returns only when all is closed.
func (w *commitWatch) release() {
	w.once.Do(func() {
		w.stop()
		w.querying.Lock()
		_ = w.conn.Close()
		w.querying.Unlock()
		if w.files != nil {
			_ = w.files.Close()
		}
	})
}

// start opens a watcher and reads the version it counts from. It is errNotWatched once the
// Store is closing.
func (c *commitWatches) start(s *Store) (w *commitWatch, last int64, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() {
		if c.closing.Err() != nil {
			if w != nil {
				w.release()
				delete(c.running, w) // no end follows a refused start
			}
			w, err = nil, errNotWatched
		}
	}()
	conn, err := s.db.Conn(c.closing)
	if err != nil {
		return nil, 0, err
	}
	w = &commitWatch{conn: conn}
	w.stopped, w.stop = context.WithCancel(c.closing)
	if last, err = w.version(); err != nil {
		w.release()
		return nil, 0, err
	}
	if files, err := fsnotify.NewWatcher(); err == nil {
		if err := files.Add(s.root); err == nil {
			w.files = files
		} else {
			_ = files.Close()
		}
	}
	c.running[w] = struct{}{}
	return w, last, nil
}

// end releases a watcher that has stopped.
func (c *commitWatches) end(w *commitWatch) {
	w.release()
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.running, w)
}

// close releases every watcher, then closes db. A second call waits for the first.
func (c *commitWatches) close(db *sql.DB) error {
	c.begin()
	c.mu.Lock()
	defer c.mu.Unlock()
	for w := range c.running {
		w.release()
	}
	return db.Close()
}

func isDatabaseFile(name string) bool {
	base := filepath.Base(name)
	return base == databaseName || base == databaseName+"-wal"
}

func (s *Store) watchCommitsFS(done <-chan struct{}, fsw *fsnotify.Watcher, interval time.Duration, last int64, version func() (int64, error), refresh func()) {
	fallback := max(interval, commitFallbackInterval)
	tick := time.NewTicker(fallback)
	defer tick.Stop()
	check := s.commitCheck(done, last, version, refresh)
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
	check := s.commitCheck(done, last, version, refresh)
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
// another way, so a lasting fault does not fill the log. A check that done cuts short is
// no failure. It also calls refresh when another program replaces the database.
func (s *Store) commitCheck(done <-chan struct{}, last int64, version func() (int64, error), refresh func()) func() {
	failed, replaced := "", false
	return func() {
		if now := s.DatabaseReplaced(); now != replaced {
			replaced = now
			refresh() // the open connection goes on seeing no change
		}
		v, err := version()
		select {
		case <-done:
			return
		default:
		}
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
