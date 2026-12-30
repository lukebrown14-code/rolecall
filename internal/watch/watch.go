// Package watch batches Workspace filesystem changes for any application that shows or
// indexes them, independent of a particular UI.
package watch

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/thirdparty/fsnotify"
	"github.com/lukebrown14-code/rolecall/internal/watch/internal/debounce"
)

// archiveDir is the track-level folder the Watcher never looks into.
const archiveDir = "_archive"

// Changed carries the Application folders touched since the last batch.
type Changed struct {
	Folders []string
}

// Watcher turns file system events under jobs/ into batches of changed Application
// folders. It watches jobs/, each track folder, each Application folder, its out/ and its
// attached/ with the folders in it, adds watches as folders appear, and ignores _archive/.
type Watcher struct {
	jobs    string
	fs      *fsnotify.Watcher
	ready   chan []string // folder batches waiting to be handed to the reader
	batches chan Changed  // batches for the reader; closed when the Watcher stops
	done    chan struct{}
	once    sync.Once
	deb     *debounce.Debouncer
	mu      sync.Mutex
	dirs    map[string]bool // directories currently watched
}

func Start(jobs string, window time.Duration) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &Watcher{jobs: jobs, fs: fsw, ready: make(chan []string, batchBuffer), batches: make(chan Changed, batchBuffer), done: make(chan struct{}), dirs: map[string]bool{}}
	w.deb = debounce.New(func(f func()) { time.AfterFunc(window, f) }, w.deliver)
	if _, err := os.Stat(jobs); err == nil {
		w.addTree(jobs, false)
	}
	go w.loop()
	return w, nil
}

// deliver queues one debounced batch of folders for the loop to hand to the reader.
func (w *Watcher) deliver(folders []string) {
	select {
	case w.ready <- folders:
	case <-w.done:
	}
}

func (w *Watcher) Close() {
	if w == nil {
		return
	}
	w.once.Do(func() {
		close(w.done)
		_ = w.fs.Close()
	})
}

// Batches is the channel of change batches, for as long as the Watcher runs: it is
// closed by Close, so a reader that ranges over it stops with the Watcher.
func (w *Watcher) Batches() <-chan Changed { return w.batches }

// loop never blocks on the reader, so a folder that appears while nobody reads is still
// watched. What has not fitted in batches waits as the one batch next, which later changes
// are merged into, each folder once, so it grows with the paths touched and
// not with the number of changes.
func (w *Watcher) loop() {
	defer close(w.batches)
	var next Changed
	for {
		var out chan<- Changed // nil, so never chosen, while nothing waits
		if len(next.Folders) > 0 {
			out = w.batches
		}
		select {
		case ev, ok := <-w.fs.Events:
			if !ok {
				return
			}
			w.handle(ev)
		case _, ok := <-w.fs.Errors:
			if !ok {
				return
			}
			w.rescanAll()
		case folders := <-w.ready:
			next.Folders = merge(next.Folders, folders)
		case out <- next:
			next = Changed{}
		case <-w.done:
			return
		}
	}
}

// merge adds more to have, sorted and each once.
func merge(have, more []string) []string {
	have = append(have, more...)
	slices.Sort(have)
	return slices.Compact(have)
}

// rescanAll reports every track and Application folder as changed, after an fsnotify
// error (such as a queue overflow) may have dropped events: each track folder rescans the
// Applications already known below it, and re-walking jobs/ restores lost watches and
// reports Applications that appeared unseen. A track that went away is reported too, so
// its Applications are dropped.
func (w *Watcher) rescanAll() {
	w.mu.Lock()
	var tracks []string
	for d := range w.dirs {
		if p, ok := w.parts(d); ok && len(p) == depthTrack {
			tracks = append(tracks, d)
		}
	}
	w.mu.Unlock()
	for _, t := range tracks {
		if _, err := os.Stat(t); err != nil {
			w.forget(t)
		}
		w.deb.Add(t)
	}
	if _, err := os.Stat(w.jobs); err == nil {
		w.addTree(w.jobs, true)
	}
	if entries, err := os.ReadDir(w.jobs); err == nil {
		for _, e := range entries {
			if e.IsDir() && e.Name() != archiveDir {
				w.deb.Add(filepath.Join(w.jobs, e.Name()))
			}
		}
	}
}

// parts splits a path under jobs/ into its components, or reports false for paths
// that are outside jobs/ or under _archive/.
func (w *Watcher) parts(path string) ([]string, bool) {
	rel, err := filepath.Rel(w.jobs, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil, false
	}
	p := strings.Split(rel, string(filepath.Separator))
	return p, p[0] != archiveDir
}

// Path depths under jobs/ (number of segments below it).
const (
	depthJobs        = 0
	depthTrack       = 1
	depthApplication = 2
	depthInside      = 3 // out/ and attached/
	depthAttached    = 4 // attached/resume/ and attached/cover-letter/

	batchBuffer = 16
)

// wanted reports whether a directory at this depth under jobs/ is watched: track
// folders and Application folders always, out/ and attached/ (with the folders in it)
// inside an Application folder.
func wanted(parts []string) bool {
	switch len(parts) {
	case depthJobs, depthTrack, depthApplication:
		return true
	case depthInside:
		return parts[2] == "out" || parts[2] == "attached"
	case depthAttached:
		return parts[2] == "attached"
	}
	return false
}

// addTree watches dir and every wanted folder below it. With mark set, each
// Application folder found is reported as changed, since files may have landed
// before its watch existed.
func (w *Watcher) addTree(dir string, mark bool) {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		var p []string
		if path != w.jobs {
			var ok bool
			if p, ok = w.parts(path); !ok {
				return filepath.SkipDir
			}
		}
		if !wanted(p) {
			return filepath.SkipDir
		}
		// Add the watch before recording the folder as known: a caller that sees it
		// known may write in it at once, and that write must not fall before the watch.
		if !w.known(path) {
			_ = w.fs.Add(path)
			w.mu.Lock()
			w.dirs[path] = true
			w.mu.Unlock()
		}
		if mark && len(p) == depthApplication {
			w.deb.Add(path)
		}
		return nil
	})
}

func (w *Watcher) handle(ev fsnotify.Event) {
	if ev.Op == fsnotify.Chmod {
		return
	}
	p, ok := w.parts(ev.Name)
	if !ok {
		return
	}
	// Windows also reports a folder as written when something in it changes. That change
	// has its own event, and the folder is still there to watch.
	if ev.Op == fsnotify.Write && w.known(ev.Name) {
		return
	}
	created := ev.Has(fsnotify.Create)
	isDir := false
	if created {
		if info, err := os.Stat(ev.Name); err == nil {
			isDir = info.IsDir()
		}
	}
	if created && isDir && wanted(p) {
		w.addTree(ev.Name, true)
	}
	switch len(p) {
	case depthTrack:
		// A track folder appeared or went away: its Applications are reported by
		// addTree on creation, and as their own removals otherwise. A loose file in
		// jobs/ (a dashboard-era SHORTLIST.md) is reported too, so the refresh that
		// follows can warn about it; it is no Application, so the rescan drops it.
		if !created && w.forget(ev.Name) {
			w.deb.Add(ev.Name)
		} else if !isDir && !w.known(ev.Name) {
			w.deb.Add(ev.Name)
		}
	case depthApplication:
		if created && !isDir {
			return // loose file beside Application folders, e.g. TRACKER.md
		}
		if !created && !w.forget(ev.Name) {
			return
		}
		w.deb.Add(ev.Name)
	default:
		if !created {
			w.forget(ev.Name)
		}
		w.deb.Add(filepath.Join(w.jobs, p[0], p[1]))
	}
}

// known reports whether path is a watched directory.
func (w *Watcher) known(path string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dirs[path]
}

// forget drops a removed directory (and anything below it) from the watched set and
// reports whether it was one.
func (w *Watcher) forget(path string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	was := w.dirs[path]
	for d := range w.dirs {
		if d == path || strings.HasPrefix(d, path+string(filepath.Separator)) {
			delete(w.dirs, d)
		}
	}
	return was
}
