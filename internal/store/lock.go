package store

import (
	"context"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// The Workspace lock: one writer at a time, whichever program it is in. The Desktop app
// and every MCP server write through this package, so every
// method here that writes takes the lock itself and holds it from its first read to its
// last rename. It is the system's lock on an open file (flock, or LockFileEx on Windows),
// which goes when the program that holds it ends, however it ends, so a crash never leaves a Workspace locked.
//
// What it does not cover is why a write still looks at the bytes again before it
// renames: the Owner's Editor does not take it.
//
// Locks are taken in this order, and never the other way round:
//
//  1. a front end's own: tracker.Session's, and the turn of the MCP server's write tools;
//  2. the Workspace lock: this process's turn, then the file;
//  3. attachMu.
//
// It is held only while files are read and written: never during network access, while
// pandoc or typst runs, or while a person is asked something.

// lockFile is the Workspace lock, an empty file in the Workspace folder. It stays when no
// one holds it: deleting it could leave two programs each holding a file of that name.
const lockFile = ".rolecall-lock"

// lockWait is how long a write waits for the others before it gives up.
const lockWait = 10 * time.Second

// placeShare is the part of the wait, one in this many, that a write stands in line at most.
const placeShare = 2

// yieldFor is how long a program that wrote while others waited stays out of line when it
// comes back: more than the longest gap between two of their tries, and a try after it.
const yieldFor = 100 * time.Millisecond

// ErrLocked reports that other writers kept the Workspace lock for lockWait. The
// os.PathError around it names the lock file.
var ErrLocked = errors.New("another program is still writing to this Workspace after 10 seconds, so this change was not made; try again")

// ErrCannotLock refuses a write on a disk that has no way to lock files. It is read by the
// Owner as it stands, wherever it reaches them, so it says what to do.
var ErrCannotLock error = cannotLock{}

type cannotLock struct{}

func (cannotLock) Error() string {
	return "This disk cannot lock files, so Rolecall cannot safely save there. Nothing was changed. " +
		"Copy the whole Workspace folder to a disk on this computer, then open the copy."
}

// lockless holds the folders that SimulateDiskWithoutLocks named.
var lockless sync.Map

// SimulateDiskWithoutLocks is for tests of what the Owner is told: until undo is called, every
// Workspace in or below dir is refused as on a disk that cannot lock files. It only ever
// refuses writes.
func SimulateDiskWithoutLocks(dir string) (undo func()) {
	dir = filepath.Clean(dir)
	lockless.Store(dir, true)
	return func() { lockless.Delete(dir) }
}

// tryOrRefuse is tryLock, or the refusal where a test stands a disk without locks.
func tryOrRefuse(f *os.File) error {
	if err := simulatedLockFailure(f); err != nil {
		return err
	}
	return tryLock(f)
}

func simulatedLockFailure(f *os.File) (err error) {
	lockless.Range(func(dir, _ any) bool {
		if within, relErr := filepath.Rel(dir.(string), f.Name()); relErr == nil && filepath.IsLocal(within) {
			err = ErrCannotLock
		}
		return err == nil
	})
	return err
}

// ErrNotImported refuses a write to a Workspace that Open found still in its old files.
// OpenWorkspace imports them; until then Rolecall only reads them.
var ErrNotImported = errors.New("this Workspace has not been imported yet, so nothing was changed; open it in Rolecall first")

// errNoLocks reports a file system that has no locks.
var errNoLocks = errors.New("the file system has no locks")

// errLockHeld reports that another open file holds the lock.
var errLockHeld = errors.New("the lock is held")

// errClosed refuses a write that begins once the Store is closing.
var errClosed = errors.New("this Workspace is closed, so this change was not made")

// errCloseInside refuses to close the Store that a change was given.
var errCloseInside = errors.New("a Workspace cannot be closed by a change that is writing to it")

// workspaceLock is one Store's way to the Workspace lock.
type workspaceLock struct {
	path string
	wait time.Duration
	// turn holds one value while a writer of this Store has the lock, so they queue here
	// and one of them at a time asks for the file.
	turn chan struct{}
	// try is tryLock; tests stand in for a file system without locks.
	try func(*os.File) error
	// place is openPlace; tests stand in for a program that is slow to look.
	place func(*os.File) (try func() error, leave func())
	// waited is set once the write whose turn it is has had to wait for another program, and
	// yieldUntil is when this Store next asks. Only the writer whose turn it is reads or sets them.
	waited     bool
	noLocks    bool // the disk has none, as the last writer found
	yieldUntil time.Time
	// looked, which only tests set, runs in open between the look at the path and the open.
	looked func()

	mu sync.Mutex
	// writers counts the writes that wait for the lock or have it. One is added only under
	// mu while closed is unset, so none starts once Close waits for them.
	writers sync.WaitGroup
	active  int // the same count, to read
	closed  bool
	// ending is set when the program is about to end. After that, wrote is set by each write
	// until Writing reads it, and gaveUp once one has waited for the file in vain.
	ending, wrote, gaveUp bool
}

// enter counts a write, unless the Store is closing. leave ends it.
func (l *workspaceLock) enter() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false
	}
	l.writers.Add(1)
	l.active++
	return true
}

func (l *workspaceLock) leave() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active--
	l.wrote = l.ending
	l.writers.Done()
}

// close takes no more writes and returns when the last one has ended.
func (l *workspaceLock) close() {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	l.writers.Wait()
}

// failed notes why the writer whose turn it is did not get the lock.
func (l *workspaceLock) failed(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ending && errors.Is(err, ErrLocked) {
		l.gaveUp = true
	}
}

func (l *workspaceLock) hopeless() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.gaveUp
}

// Ending tells the Store that the program is about to end. Writes go on, but once one has
// waited for the lock in vain the rest are refused at once, so another program that keeps
// the lock holds up the end for one wait and not for one after another.
func (s *Store) Ending() {
	s.lock.mu.Lock()
	defer s.lock.mu.Unlock()
	s.lock.ending = true
}

// Writing reports, after Ending, whether a write is in progress or has ended since Writing
// was last asked, so whoever asked for it may still be answering.
func (s *Store) Writing() bool {
	s.lock.mu.Lock()
	defer s.lock.mu.Unlock()
	writing := s.lock.active > 0 || s.lock.wrote
	s.lock.wrote = false
	return writing
}

func newWorkspaceLock(root string) *workspaceLock {
	return &workspaceLock{path: filepath.Join(root, lockFile), wait: lockWait, turn: make(chan struct{}, 1), try: tryOrRefuse, place: openPlace}
}

// Exclusively runs change while no other writer of the Workspace, in this program or
// another, can write, so what it reads stays true until it returns. change writes through
// the Store it is given, which has the lock already, and does not keep it. A write through
// any other Store would wait for change to end, and so fail. change closes neither: Close is
// refused on the Store it is given, and on this one would wait for change for ever.
//
// Each method that writes does this by itself. A caller needs it only to make one change
// of several, or of a read and a write. It waits at most lockWait (ErrLocked), and not
// past the end of ctx. Nothing slow belongs in change: no network, no other program, no
// question to a person. A Workspace that is not imported yet is ErrNotImported.
func (s *Store) Exclusively(ctx context.Context, change func(*Store) error) error {
	if s.locked {
		return change(s)
	}
	if s.legacy {
		return ErrNotImported
	}
	return s.holdingLock(ctx, change)
}

// holdingLock is Exclusively for the one write a folder that is not imported yet can take,
// IgnoreLockAndKept. Every other write goes through Exclusively.
func (s *Store) holdingLock(ctx context.Context, change func(*Store) error) error {
	if !s.lock.enter() {
		return s.lock.failure(errClosed)
	}
	defer s.lock.leave()
	release, err := s.lock.take(ctx)
	if err != nil {
		return err
	}
	defer release()
	// An upgrade holds this lock too, so the answer stays true until change returns.
	if err := s.refuseIfUpgraded(); err != nil {
		return err
	}
	if err := s.refuseIfReplaced(); err != nil {
		return err
	}
	// The last look before the change: a caller told that it was cancelled can rely on
	// nothing having been written.
	if ctx.Err() != nil {
		return s.lock.failure(context.Cause(ctx))
	}
	held := *s
	held.locked = true
	return held.settleDatabase(change(&held))
}

// exclusively is Exclusively for a method that has no context to wait by.
func (s *Store) exclusively(change func(*Store) error) error {
	return s.Exclusively(context.Background(), change)
}

// writing is exclusively for a change that also has a result, which it returns with an error too.
func writing[T any](s *Store, change func(*Store) (T, error)) (out T, err error) {
	err = s.exclusively(func(s *Store) error {
		var err error
		out, err = change(s)
		return err
	})
	return out, err
}

// take waits for the lock and returns what gives it back.
func (l *workspaceLock) take(ctx context.Context) (release func(), err error) {
	if ctx.Err() != nil {
		return nil, l.failure(ctx.Err())
	}
	callers, limited := ctx.Deadline()
	own := time.Now().Add(l.wait)
	ctx, cancel := context.WithDeadlineCause(ctx, own, ErrLocked)
	defer cancel()
	select {
	case l.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, l.failure(context.Cause(ctx))
	}
	if l.hopeless() { // the writer before this one waited in vain
		<-l.turn
		return nil, l.failure(ErrLocked)
	}
	l.waited = false
	f, err := l.acquire(ctx)
	// Some network disks have no locks. Writing goes on there, as it did before there was a
	// lock: refusing would shut the Owner out of their own Workspace. The turn still keeps this
	// program's writers apart, and each write still looks at the bytes just before it renames,
	// so two programs are less safe there but not unguarded. Windows refuses instead
	// (ErrCannotLock).
	noLocks := errors.Is(err, errNoLocks)
	if err != nil && !noLocks {
		l.failed(err) // before the turn passes, so the next writer sees it
		<-l.turn
		return nil, err
	}
	l.noLocks = noLocks
	release = func() {
		if !noLocks {
			// Looked at while the lock is still had, so whoever is in line is still there.
			try, leave := l.place(f)
			if l.waited || errors.Is(try(), errLockHeld) {
				l.yieldUntil = time.Now().Add(yieldFor)
			}
			leave()
			// Unlocked before it is closed, as a program started this instant may share the file.
			_ = unlock(f)
			_ = f.Close()
		}
		<-l.turn
	}
	// Opening and asking for the lock can take long, and the caller may have cancelled, or the
	// time limit passed, meanwhile.
	reason := context.Cause(ctx)
	// On a computer that stalled, the clock can pass a limit before ctx is told. The caller's
	// own limit is not a wait in vain, which would refuse the next write too.
	if now := time.Now(); reason == nil && limited && callers.Before(own) && !now.Before(callers) {
		reason = context.DeadlineExceeded
	} else if reason == nil && !now.Before(own) {
		reason = ErrLocked
	}
	if reason != nil {
		err := l.failure(reason)
		l.failed(err)
		release()
		return nil, err
	}
	return release, nil
}

// acquire opens the lock file and waits until its lock is this process's. Any error but
// errNoLocks refuses the write: a lock that could not be asked for was not taken.
func (l *workspaceLock) acquire(ctx context.Context) (*os.File, error) {
	for {
		if ctx.Err() != nil {
			return nil, l.failure(context.Cause(ctx))
		}
		f, err := l.open()
		if openElsewhere(err) {
			if err := l.pause(ctx); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := l.await(ctx, f); err != nil {
			_ = f.Close()
			return nil, err
		}
		// A lock on a file that was deleted or replaced meanwhile keeps no one out.
		if now, err := os.Lstat(l.path); err == nil {
			if mine, err := f.Stat(); err == nil && os.SameFile(now, mine) {
				return f, nil
			}
		}
		_ = f.Close()
	}
}

// open opens the lock file, which it makes private if there is none. A link there is
// refused, wherever it leads, so nothing is made or locked outside the Workspace.
func (l *workspaceLock) open() (*os.File, error) {
	info, missing := os.Lstat(l.path)
	if missing == nil && info.Mode()&fs.ModeSymlink != 0 {
		return nil, l.failure(ErrLinked)
	}
	if l.looked != nil {
		l.looked()
	}
	if errors.Is(missing, fs.ErrNotExist) {
		// It is empty, so why others may read it is no news. Another program may make it first.
		if f, _, err := private.CreateFile(l.path); err == nil {
			_ = f.Close()
		}
	}
	f, err := os.OpenFile(l.path, os.O_RDWR|os.O_CREATE|openOwn, privateFileMode)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = l.failure(errors.New("is not a regular file"))
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// await asks for the lock on f until it has it or ctx ends.
func (l *workspaceLock) await(ctx context.Context, f *os.File) error {
	leave, err := l.queue(ctx, f)
	if err != nil {
		return err
	}
	defer leave()
	for {
		err := l.try(f)
		if err == nil || errors.Is(err, errNoLocks) {
			return err
		}
		if errors.Is(err, ErrCannotLock) {
			return err // as it stands: the Owner reads it
		}
		if !errors.Is(err, errLockHeld) {
			return l.failure(err)
		}
		if err := l.pause(ctx); err != nil {
			return err
		}
	}
}

// queue waits to be first in line: the one program that asks for the lock. leave gives the
// place up, once the lock is had. Without it a program that writes without a break takes the
// lock back before a waiting one next looks, time after time, and the waiting one gives up.
//
// A program coming back for the lock lets waiting ones go first where it can see them: if,
// as it gave the lock up, one was in line, or it had had to wait itself, it stays out of
// line for yieldFor. This is not a strict queue. A program can occasionally be passed, and
// who next gets the place among several is chance. A write that nothing else wants pays
// nothing. The place only orders those who wait; the lock alone keeps writers apart. So
// where no place can be had, or none has come free in half of the wait, the lock is asked
// for regardless.
func (l *workspaceLock) queue(ctx context.Context, f *os.File) (leave func(), err error) {
	if rest := time.Until(l.yieldUntil); rest > 0 {
		select {
		case <-time.After(rest):
		case <-ctx.Done():
			return nil, l.failure(context.Cause(ctx))
		}
	}
	try, leave := l.place(f)
	for end := time.Now().Add(l.wait / placeShare); errors.Is(try(), errLockHeld) && time.Now().Before(end); {
		if err := l.pause(ctx); err != nil {
			leave()
			return nil, err
		}
	}
	return leave, nil
}

// pause is the time between two tries for the lock, or the failure that ctx ended it. The
// times are short, and uneven so that two programs do not keep step.
func (l *workspaceLock) pause(ctx context.Context) error {
	const shortest, spread = time.Millisecond, 4 * time.Millisecond
	l.waited = true
	select {
	case <-time.After(shortest + rand.N(spread)):
		return nil
	case <-ctx.Done():
		return l.failure(context.Cause(ctx))
	}
}

// failure is err as a caller sees it, naming the lock file.
func (l *workspaceLock) failure(err error) error {
	return &os.PathError{Op: "lock", Path: l.path, Err: err}
}
