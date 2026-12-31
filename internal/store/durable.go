package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// syncWorkers is how many fsyncs run at once when a batch of writes is made durable
// together. Filesystems commit concurrent fsyncs in shared journal transactions, so a
// batch costs far less than the same fsyncs one after another.
const syncWorkers = 16

// durableBatch collects files and directories written without their own fsync, so a
// staged copy that nothing reads until it is published can be made durable in one pass
// just before it is.
type durableBatch struct {
	mu          sync.Mutex
	files, dirs []string
}

func (b *durableBatch) file(path string) {
	b.mu.Lock()
	b.files = append(b.files, path)
	b.mu.Unlock()
}

func (b *durableBatch) dir(path string) {
	b.mu.Lock()
	b.dirs = append(b.dirs, path)
	b.mu.Unlock()
}

// sync fsyncs every file, then every directory, so each file's data and its entry
// survive power loss. Afterwards the batch is empty. A disk that cannot flush a folder is let
// off here: who must know whether a copy is confirmed asks confirmTree.
func (b *durableBatch) sync() error {
	b.mu.Lock()
	files, dirs := b.files, b.dirs
	b.files, b.dirs = nil, nil
	b.mu.Unlock()
	slices.Sort(dirs)
	if err := syncEach(slices.Compact(files), syncFile); err != nil {
		return err
	}
	return syncEach(slices.Compact(dirs), func(dir string) error {
		_, err := confirmFolders(nil, dir)
		return err
	})
}

// syncFile fsyncs a regular file through a handle that may write, which every platform's
// flush accepts.
func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(flushFile(f), f.Close())
}

// couldNotOpen reports that err, from a batch's sync, has a file or folder that could not be
// opened, as opposed to one that did not reach the disk.
func couldNotOpen(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return slices.ContainsFunc(joined.Unwrap(), couldNotOpen)
	}
	var at *os.PathError
	return errors.As(err, &at) && at.Op == "open"
}

func syncEach(paths []string, flush func(string) error) error {
	work := make(chan string)
	errs := make([]error, syncWorkers)
	var wg sync.WaitGroup
	for i := range min(syncWorkers, len(paths)) {
		wg.Go(func() {
			for path := range work {
				if err := flush(path); err != nil && errs[i] == nil {
					errs[i] = err
				}
			}
		})
	}
	for _, path := range paths {
		work <- path
	}
	close(work)
	wg.Wait()
	return errors.Join(errs...)
}

// deferredFiles is the OS filesystem with every fsync left to its batch: an import into a
// staging folder writes through it, then syncs the batch before the folder is published.
type deferredFiles struct {
	osFiles
	batch *durableBatch
}

type unsyncedFile struct{ *os.File }

func (unsyncedFile) Sync() error { return nil }

func (d deferredFiles) CreateTemp(dir, pattern string) (AtomicFile, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return unsyncedFile{f}, nil
}

func (d deferredFiles) Rename(from, to string) error {
	if err := d.osFiles.Rename(from, to); err != nil {
		return err
	}
	d.batch.file(to)
	d.batch.dir(filepath.Dir(to))
	return nil
}

func (d deferredFiles) RenameNew(from, to string) error {
	if err := d.osFiles.RenameNew(from, to); err != nil {
		return err
	}
	d.batch.file(to)
	d.batch.dir(filepath.Dir(to))
	return nil
}

func (deferredFiles) Swap(string, string) error { return errNoSwap }

func (d deferredFiles) Mkdir(path string, mode os.FileMode) error {
	if err := os.Mkdir(path, mode); err != nil {
		return err
	}
	d.batch.dir(filepath.Dir(path))
	d.batch.dir(path)
	return nil
}

func (d deferredFiles) MkdirAll(path string, mode os.FileMode) error {
	if err := os.MkdirAll(path, mode); err != nil {
		return err
	}
	// What an import creates is at most two levels deep in an existing folder.
	d.batch.dir(path)
	d.batch.dir(filepath.Dir(path))
	d.batch.dir(filepath.Dir(filepath.Dir(path)))
	return nil
}

func (d deferredFiles) SyncDir(path string) error {
	d.batch.dir(path)
	return nil
}
