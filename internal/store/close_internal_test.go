package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// closeSoon is far under the five seconds a query waits for a busy database.
const closeSoon = 3 * time.Second

func watchedStore(t *testing.T) *Store {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(`{"tracks":["SWE"]}`), privateFileMode); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// soon fails unless f returns within closeSoon.
func soon(t *testing.T, what string, f func() error) {
	t.Helper()
	ended := make(chan error, 1)
	go func() { ended <- f() }()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(closeSoon):
		t.Fatalf("%s did not return within %s", what, closeSoon)
	}
}

func released(t *testing.T, s *Store) {
	t.Helper()
	if open := s.db.Stats().OpenConnections; open != 0 {
		t.Errorf("%d connections are still open after Close", open)
	}
}

// commit changes the database as another program would, so that a watcher sees it.
func commit(t *testing.T, s *Store) {
	t.Helper()
	db := otherProgram(t, s)
	if _, err := db.Exec("CREATE TABLE seen_by_the_watcher (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
}

func otherProgram(t *testing.T, s *Store) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", DatabaseURL(filepath.ToSlash(filepath.Join(s.root, databaseName)), "_pragma=busy_timeout(5000)"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// occupy keeps every other connection from reading the database until the test ends.
func occupy(t *testing.T, s *Store) {
	t.Helper()
	conn, err := otherProgram(t, s).Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
}

// Close releases rolecall.sqlite even while something still watches it for commits.
func TestCloseReleasesTheDatabaseFromItsWatcher(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	if err := s.WatchCommits(make(chan struct{}), time.Millisecond, func() {}); err != nil {
		t.Fatal(err)
	}
	soon(t, "Close", s.Close)
	released(t, s)
}

// A refresh that waits for something else does not hold Close up.
func TestCloseDoesNotWaitForARefresh(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	entered, leave := make(chan struct{}, 1), make(chan struct{})
	defer close(leave)
	if err := s.WatchCommits(make(chan struct{}), time.Millisecond, func() {
		entered <- struct{}{}
		<-leave
	}); err != nil {
		t.Fatal(err)
	}
	commit(t, s)
	<-entered
	soon(t, "Close", s.Close)
	released(t, s)
}

func TestARefreshMayCloseTheStore(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	closed := make(chan error, 1)
	if err := s.WatchCommits(make(chan struct{}), time.Millisecond, func() { closed <- s.Close() }); err != nil {
		t.Fatal(err)
	}
	commit(t, s)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return")
	}
	released(t, s)
}

// A watcher's query waits while another program keeps the database. Close cancels it.
func TestCloseCancelsAWatchersQuery(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	w, _, err := s.watches.start(s)
	if err != nil {
		t.Fatal(err)
	}
	occupy(t, s)
	asked := make(chan error, 1)
	go func() {
		_, err := w.version()
		asked <- err
	}()
	time.Sleep(100 * time.Millisecond) // until the query waits
	soon(t, "Close", s.Close)
	released(t, s)
	if err := <-asked; err == nil {
		t.Error("the query was answered while another program kept the database")
	}
}

// Closing just as a watcher begins a query ends the query. It once ended the whole program.
func TestCloseAsAWatchersQueryBegins(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	for try := range 2000 {
		w, _, err := s.watches.start(s)
		if err != nil {
			t.Fatal(err)
		}
		asking, ended := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(ended)
			close(asking)
			for {
				if _, err := w.version(); err != nil {
					return
				}
			}
		}()
		<-asking
		time.Sleep(time.Duration(try%50) * time.Microsecond)
		w.release()
		<-ended
		s.watches.end(w)
	}
}

// A watcher that is starting when the Store closes says that it does not watch.
func TestCloseStopsAWatcherThatIsStarting(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	occupy(t, s)
	started := make(chan error, 1)
	go func() { started <- s.WatchCommits(make(chan struct{}), time.Millisecond, func() {}) }()
	for s.db.Stats().InUse == 0 {
		time.Sleep(time.Millisecond)
	}
	soon(t, "Close", s.Close)
	released(t, s)
	if err := <-started; err == nil {
		t.Error("WatchCommits = nil, though nothing is watched")
	}
}

// Closing begins before the last write has ended, and no watcher starts from then on.
func TestNoWatcherStartsOnceClosingHasBegun(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	if !s.lock.enter() {
		t.Fatal("the Store takes no write")
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	for begun := false; !begun; {
		s.lock.mu.Lock()
		begun = s.lock.closed
		s.lock.mu.Unlock()
	}
	if err := s.WatchCommits(make(chan struct{}), time.Millisecond, func() {}); err == nil {
		t.Error("WatchCommits = nil while the Store closes")
	}
	s.lock.leave()
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	released(t, s)
	if err := s.WatchCommits(make(chan struct{}), time.Millisecond, func() {}); err == nil {
		t.Error("WatchCommits = nil after Close")
	}
}

// closingMeanwhile is done from the moment a watcher first looks, though what the watcher
// opened before that was opened in time.
type closingMeanwhile struct{ context.Context }

func (closingMeanwhile) Err() error { return context.Canceled }

// Closing begins while a watcher opens what it needs. It is refused, and nothing keeps it.
func TestAWatcherRefusedWhileClosingIsForgotten(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	watches := newCommitWatches()
	watches.closing = closingMeanwhile{context.Background()}
	if _, _, err := watches.start(s); !errors.Is(err, errNotWatched) {
		t.Fatalf("start = %v, want errNotWatched", err)
	}
	if n := len(watches.running); n != 0 {
		t.Errorf("%d refused watchers are still listed as running", n)
	}
}

// Whichever of two calls returns first, the database is released by then.
func TestASecondCloseWaitsForTheFirst(t *testing.T) {
	t.Parallel()
	s := watchedStore(t)
	for range 3 {
		if err := s.WatchCommits(make(chan struct{}), time.Millisecond, func() {}); err != nil {
			t.Fatal(err)
		}
	}
	open := make(chan int, 2)
	for range cap(open) {
		go func() {
			_ = s.Close()
			open <- s.db.Stats().OpenConnections
		}()
	}
	for range cap(open) {
		if n := <-open; n != 0 {
			t.Errorf("%d connections are still open after Close", n)
		}
	}
}
