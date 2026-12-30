package screens_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// What the tests in updates_install_test.go use: a stand-in for GitHub, one for the installer,
// and an Owner with a Workspace from before V1. Nothing here reaches the internet.

const (
	runningVersion = "v1.1.0"
	offeredVersion = "v1.2.0"

	// updateFile is the release file the stand-in installer takes, and otherFile the one for
	// another computer in the same release.
	updateFile    = "rolecall_linux_amd64.deb"
	otherFile     = "rolecall_linux_arm64.deb"
	checksumsFile = "checksums.txt"
	signatureFile = "checksums.txt.sig"
	updateSize    = 4 << 20

	// installPath is what **Install and restart** posts to. It answers once the installer has
	// taken over, or with what went wrong.
	installPath = "/updates/install"
	// clickTime is the longest a click may take here.
	clickTime = 60 * time.Second
)

// What the Owner is told when an update stops. Any wording with one of these words will do.
var (
	saysNotGenuine     = regexp.MustCompile(`(?i)genuine|signature|signed|verif|prove`)
	saysDownloadFailed = regexp.MustCompile(`(?i)download|internet|connect|network|offline`)
	saysInstallFailed  = regexp.MustCompile(`(?i)install`)
	saysAnything       = regexp.MustCompile(`\S`)
)

// release is one release on the stand-in for GitHub, as it is served.
type release struct {
	tag         string
	unfinished  bool
	files       map[string][]byte
	unavailable string // a file that is listed, but cannot be fetched
}

// contents is a file no other name shares.
func contents(name string, size int) []byte {
	data := make([]byte, size)
	_, _ = rand.NewChaCha8(sha256.Sum256([]byte(name))).Read(data)
	return data
}

// publish is a genuine release of tag, signed with key.
func publish(key ed25519.PrivateKey, tag string) *release { return publishSized(key, tag, updateSize) }

// publishSized is publish with an update of size bytes.
func publishSized(key ed25519.PrivateKey, tag string, size int) *release {
	r := &release{tag: tag, files: map[string][]byte{
		updateFile: contents(tag+updateFile, size),
		otherFile:  contents(tag+otherFile, updateSize),
	}}
	r.sign(key, tag)
	return r
}

// sign writes the checksums of the release's files and signs them as the release of tag.
//
// This is the only place that knows how a release is signed: Ed25519 over the version and
// checksums.txt, so that the files of one version cannot be served as another (#554).
func (r *release) sign(key ed25519.PrivateKey, tag string) {
	delete(r.files, checksumsFile)
	delete(r.files, signatureFile)
	var sums bytes.Buffer
	for _, name := range slices.Sorted(maps.Keys(r.files)) {
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(r.files[name]), name)
	}
	r.files[checksumsFile] = sums.Bytes()
	r.files[signatureFile] = ed25519.Sign(key, []byte("Rolecall release "+tag+"\n"+sums.String()))
}

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return public, private
}

// updating is an Owner with a Workspace from before V1, a release to update to and an
// installer that only notes what it was given.
type updating struct {
	t          *testing.T
	root, home string
	key        ed25519.PrivateKey // signs releases
	nextKey    ed25519.PrivateKey // trusted too, to replace key one day
	trusted    []ed25519.PublicKey
	genuine    *release // the first release
	github     *httptest.Server
	ended      chan struct{}
	now        time.Time
	limit      int             // the last rule changeSomething saved
	seeded     map[string]bool // what was in the Workspace folder before Rolecall opened it
	before     testenv.Before  // the Owner's data at the last click

	mu       sync.Mutex
	release  *release
	offline  bool
	clicked  bool     // the Owner has clicked Install and restart in this run of the app
	existing []string // the backups there were at the last click
	checks   int      // requests for the latest release
	fetched  int      // requests for the update itself
	copied   string   // a copy of the last click's backup, taken before anything was sent
	// serve, when set, answers a request for the update itself.
	serve  func(w http.ResponseWriter, r *http.Request, data []byte)
	passed int // how often the app said the last click's update passed its check
	// onPassed, when set, runs each time it says so.
	onPassed func()
	// installer, when set, copies the update to the computer instead of io.Copy.
	installer func(to io.Writer, update io.Reader) error
	// installed is the digest of what the installer was given, each time it could read all of it.
	installed [][sha256.Size]byte
}

func newUpdating(t *testing.T) *updating {
	t.Helper()
	u := &updating{
		t: t, root: testenv.BeforeV1Workspace(t, "../../../../fixtures"), home: t.TempDir(),
		ended: make(chan struct{}), now: time.Date(2026, 9, 1, 12, 0, 0, 0, time.Local),
		limit: 30,
	}
	put(t, filepath.Join(u.root, store.FeedbackFile), "- 2026-08-30: The list could show the salary (fictional).\n")
	entries, err := os.ReadDir(u.root)
	if err != nil {
		t.Fatal(err)
	}
	u.seeded = map[string]bool{}
	for _, entry := range entries {
		u.seeded[entry.Name()] = true
	}
	// Wherever a download is kept, on any system, it is kept in here.
	for name, folder := range map[string]string{
		"HOME": "", "USERPROFILE": "", "XDG_CACHE_HOME": ".cache", "XDG_STATE_HOME": ".state", "LOCALAPPDATA": "local",
		"TMPDIR": "tmp", "TMP": "tmp", "TEMP": "tmp",
	} {
		folder = filepath.Join(u.home, folder)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, folder)
	}
	var public, nextPublic ed25519.PublicKey
	public, u.key = newKey(t)
	nextPublic, u.nextKey = newKey(t)
	u.trusted = []ed25519.PublicKey{public, nextPublic}
	u.genuine = publish(u.key, offeredVersion)
	u.release = u.genuine
	u.github = httptest.NewServer(http.HandlerFunc(u.answer))
	t.Cleanup(func() {
		close(u.ended)
		u.github.Close()
	})
	return u
}

// set changes what the stand-ins do.
func (u *updating) set(change func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	change()
}

// answer is the stand-in for GitHub. As GitHub does, it sends a download on to another
// address, and gives each file's size and digest, which prove nothing about who made it.
func (u *updating) answer(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	release, offline, serve := u.release, u.offline, u.serve
	u.mu.Unlock()
	if offline {
		panic(http.ErrAbortHandler)
	}
	if r.URL.Path == "/releases/latest" {
		u.set(func() { u.checks++ })
		type asset struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			Size   int    `json:"size"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		}
		assets := []asset{}
		for _, name := range slices.Sorted(maps.Keys(release.files)) {
			data := release.files[name]
			assets = append(assets, asset{name, "uploaded", len(data), fmt.Sprintf("sha256:%x", sha256.Sum256(data)), u.github.URL + "/download/" + name})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": release.tag, "prerelease": release.unfinished, "body": "Better lists.", "assets": assets})
		return
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/download/"); ok {
		u.beforeDownload(name)
		http.Redirect(w, r, "/stored/"+name, http.StatusFound)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/stored/")
	data, ok := release.files[name]
	if !ok || name == release.unavailable {
		http.NotFound(w, r)
		return
	}
	if name == updateFile {
		u.set(func() { u.fetched++ })
	}
	if name == updateFile && serve != nil {
		serve(w, r, data)
		return
	}
	_, _ = w.Write(data)
}

// beforeDownload runs before any of a release's files is sent. At the first one after a click
// it copies the backup, so that copyProblem sees what was saved by then and nothing later.
func (u *updating) beforeDownload(name string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.clicked {
		u.t.Errorf("%s was downloaded without a click", name)
		return
	}
	if u.copied != "" {
		return
	}
	u.copied = filepath.Join(u.t.TempDir(), "copied")
	added := u.added()
	if len(added) != 1 {
		u.t.Errorf("backups made before %s was downloaded = %v, want 1", name, added)
		return
	}
	if err := os.CopyFS(u.copied, os.DirFS(added[0])); err != nil {
		u.t.Error(err)
	}
}

// requireBackedUpFirst fails unless the backup was whole before the last click downloaded
// anything, which it need not have done.
func (u *updating) requireBackedUpFirst() {
	u.t.Helper()
	u.mu.Lock()
	copied := u.copied
	u.mu.Unlock()
	if copied == "" {
		return
	}
	if err := testenv.RestoreProblem(u.t, copied, u.before); err != nil {
		u.t.Errorf("the backup was not whole when the download began: %v", err)
	}
}

// added are the backups made since the last click. The caller holds mu.
func (u *updating) added() []string {
	return slices.DeleteFunc(testenv.BackupsBeside(u.t, u.root), func(backup string) bool {
		return slices.Contains(u.existing, backup)
	})
}

// updatePassed is what the app calls once an update has passed its check.
func (u *updating) updatePassed() {
	u.mu.Lock()
	u.passed++
	run := u.onPassed
	u.mu.Unlock()
	if run != nil {
		run()
	}
}

func (u *updating) passes() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.passed
}

// install is the stand-in for the installer.
func (u *updating) install(_ context.Context, update io.Reader) error {
	u.mu.Lock()
	clicked, passed, read := u.clicked, u.passed, u.installer
	u.mu.Unlock()
	if !clicked {
		u.t.Error("the installer started without a click")
	}
	if passed != 1 {
		u.t.Errorf("UpdateInstaller.Checked ran %d times before the installer started, want 1", passed)
	}
	if read == nil {
		read = func(to io.Writer, update io.Reader) error {
			_, err := io.Copy(to, update)
			return err
		}
	}
	digest := sha256.New()
	if err := read(digest, update); err != nil {
		return err
	}
	u.set(func() { u.installed = append(u.installed, [sha256.Size]byte(digest.Sum(nil))) })
	return nil
}

func (u *updating) installs() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.installed)
}

func (u *updating) checked() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.checks
}

func (u *updating) fetches() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.fetched
}

// opened is one run of the app on the Owner's Workspace.
type opened struct {
	*live
	u     *updating
	token string
}

// open starts the app, a day after it last started.
func (u *updating) open() *opened {
	u.t.Helper()
	u.now = u.now.AddDate(0, 0, 1)
	now := u.now
	u.set(func() { u.clicked = false })
	workspace, err := store.OpenWorkspace(u.root)
	if err != nil {
		u.t.Fatal(err)
	}
	machine := screens.Machine{Path: config.Path(u.home), Read: func() (config.Config, error) {
		return config.Load(u.home, "")
	}}
	app := &opened{u: u, live: startLiveWithStore(u.t, workspace,
		screens.WithMachine(machine),
		screens.WithClock(func() time.Time { return now }),
		screens.WithUpdates(runningVersion, u.github.URL+"/releases/latest"),
		screens.WithUpdateInstaller(screens.UpdateInstaller{Keys: u.trusted, File: updateFile, Checked: u.updatePassed, Install: u.install}),
	)}
	app.client.Timeout = clickTime
	token := pageToken.FindStringSubmatch(body(u.t, app.get("/today")))
	if token == nil {
		u.t.Fatal("no page token")
	}
	app.token = token[1]
	return app
}

// close ends the run, as the Owner closing the app does.
func (app *opened) close() {
	app.t.Helper()
	if err := app.stop(); err != nil {
		app.t.Fatal(err)
	}
}

func (app *opened) submit(target string, values url.Values) (string, error) {
	req, err := http.NewRequest(http.MethodPost, app.base+target, strings.NewReader(values.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", app.origin)
	req.Header.Set(tokenHeader, app.token)
	res, err := app.client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	return string(data), err
}

// check clicks Check for updates.
func (app *opened) check() string {
	app.t.Helper()
	page, err := app.submit("/settings/updates/check", nil)
	if err != nil {
		app.t.Fatal(err)
	}
	return page
}

// checkFinds clicks Check for updates, which finds the new version.
func (app *opened) checkFinds() {
	app.t.Helper()
	if page := app.check(); !offersUpdate.MatchString(page) {
		app.t.Fatalf("the check did not find %s:\n%s", offeredVersion, page)
	}
}

// click clicks Install and restart. An app that closes for the installer may not answer.
func (app *opened) click() (string, error) {
	app.t.Helper()
	app.aboutToClick()
	told, err := app.submit(installPath, nil)
	app.u.requireBackedUpFirst()
	return told, err
}

// aboutToClick records what there is before a click. A test that needs the click to run beside
// it calls this, submits to installPath itself and then calls requireBackedUpFirst.
func (app *opened) aboutToClick() {
	app.t.Helper()
	u := app.u
	u.before = u.recordOwnerData()
	existing := testenv.BackupsBeside(app.t, app.root)
	u.set(func() { u.clicked, u.existing, u.copied, u.passed = true, existing, "", 0 })
}

// changeSomething saves one change through the app, which must still work, and edits a file.
func (app *opened) changeSomething() {
	app.t.Helper()
	app.u.limit++
	page, err := app.submit("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {strconv.Itoa(app.u.limit)}})
	if err != nil || !strings.Contains(page, "Saved") {
		app.t.Fatalf("the app no longer saves a change: %v\n%s", err, page)
	}
	put(app.t, filepath.Join(app.root, "cv", "general.md"), fmt.Sprintf("General CV, edit %d\n", app.u.limit))
}

// recordOwnerData is testenv.RecordBefore without the files an update may change: the activity
// log, and what Rolecall has added for its own use since the test began, such as a note that an
// AI client is open. The Owner's feedback notes are kept.
func (u *updating) recordOwnerData() testenv.Before {
	u.t.Helper()
	before := testenv.RecordBefore(u.t, u.root)
	maps.DeleteFunc(before.State, func(name, _ string) bool {
		if name == store.ActivityFile || name == store.ActivityFile+".1" {
			return true
		}
		return filepath.Dir(name) == "." && strings.HasPrefix(name, ".rolecall-") && !u.seeded[name]
	})
	return before
}

// refuses clicks Install and restart, which must stop with a reason that matches says. The
// installer never starts, no data changes, and the app that is open still works.
func (app *opened) refuses(says func(string) bool) {
	app.t.Helper()
	u := app.u
	installs := u.installs()
	told, err := app.click()
	if err != nil {
		app.t.Fatalf("the app did not answer: %v", err)
	}
	if !says(told) {
		app.t.Errorf("the Owner was not told why the update stopped:\n%s", told)
	}
	if u.installs() != installs {
		app.t.Fatal("the installer started")
	}
	if err := testenv.DataProblem(app.t, app.root, u.before); err != nil {
		app.t.Errorf("a stopped update changed the Workspace: %v", err)
	}
	app.changeSomething()
}

// updates clicks Install and restart, which must give the installer the genuine update once,
// after one new, full backup of the Workspace as it was at the click. The app is closed
// afterwards. It returns the backup.
func (app *opened) updates() string {
	app.t.Helper()
	u := app.u
	installs := u.installs()
	told, err := app.click()
	if got := u.installs() - installs; got != 1 {
		app.t.Fatalf("the installer took the update %d times, want 1; err = %v, the app said:\n%s", got, err, told)
	}
	if u.installed[installs] != sha256.Sum256(u.genuine.files[updateFile]) {
		app.t.Error("the installer was given another file")
	}
	app.close()
	if err := testenv.DataProblem(app.t, app.root, u.before); err != nil {
		app.t.Errorf("the update changed the Workspace: %v", err)
	}
	u.mu.Lock()
	added := u.added()
	u.mu.Unlock()
	if len(added) != 1 {
		app.t.Fatalf("backups made for the update = %v, want 1", added)
	}
	testenv.RequireFullBackup(app.t, app.root, added[0], u.before)
	return added[0]
}

// swaps is what became of the attempts to swap the update. Anything but these two is failed: a
// fault in this harness, which must not pass for an update that protects its file.
type swaps struct {
	swapped int
	locked  int // kept out by a lock on the file, which lasts as long as the update holds it
	failed  error
}

func (s *swaps) add(more swaps) {
	s.swapped += more.swapped
	s.locked += more.locked
	s.failed = errors.Join(s.failed, more.failed)
}

func (s *swaps) note(err error) {
	switch {
	case err == nil:
		s.swapped++
	case isLocked(err):
		s.locked++
	case !errors.Is(err, fs.ErrNotExist): // it may have been removed since
		s.failed = errors.Join(s.failed, err)
	}
}

// isLocked recognises a file that Windows keeps from other programs while one has it open.
// Permissions are no such protection: the user who set them can set them back.
func isLocked(err error) bool {
	const sharingViolation, lockViolation = syscall.Errno(32), syscall.Errno(33)
	return runtime.GOOS == "windows" && (errors.Is(err, sharingViolation) || errors.Is(err, lockViolation))
}

// swap puts data in place of every copy of the update on this computer, as another program run
// by the same user and set on doing it could. In place, it writes over the file, so that a
// program that has it open reads the new bytes. Otherwise it puts another file at the same
// path. An update that leaves no file to find gives it nothing to swap.
func (u *updating) swap(data []byte, inPlace bool) (all swaps) {
	for _, folder := range []string{u.home, filepath.Dir(u.root)} {
		u.swapIn(folder, data, inPlace, &all)
	}
	return all
}

func (u *updating) swapIn(folder string, data []byte, inPlace bool, all *swaps) {
	var entries []fs.DirEntry
	err := u.insist(folder, func() (err error) {
		entries, err = os.ReadDir(folder)
		return err
	})
	if err != nil {
		all.note(err)
		return
	}
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		if entry.IsDir() {
			u.swapIn(path, data, inPlace, all)
			continue
		}
		if !entry.Type().IsRegular() {
			continue
		}
		var info fs.FileInfo
		err := u.insist(path, func() (err error) {
			info, err = os.Lstat(path)
			return err
		})
		if err != nil {
			all.note(err)
			continue
		}
		if info.Size() != int64(len(data)) {
			continue
		}
		all.note(u.insist(path, func() error {
			if inPlace {
				return os.WriteFile(path, data, 0o600)
			}
			return replaceFile(path, filepath.Join(u.home, "other-program"), data)
		}))
	}
}

// staged are the files as long as the update that are left where an update could keep one.
func (u *updating) staged(t *testing.T) (found []string) {
	t.Helper()
	for _, folder := range []string{u.home, filepath.Dir(u.root)} {
		err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			info, err := entry.Info()
			if err == nil && info.Size() == updateSize {
				found = append(found, path)
			}
			return err
		})
		if err != nil {
			t.Errorf("look for a staged update: %v", err)
		}
	}
	return found
}

// insist does something to path. If permissions stop it, it sets them back, on path and on its
// folder, and tries again. It changes nothing outside the folders newUpdating made.
func (u *updating) insist(path string, do func() error) error {
	err := do()
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	for _, protected := range []string{filepath.Dir(path), path} {
		if !slices.ContainsFunc([]string{u.home, filepath.Dir(u.root)}, func(ours string) bool {
			rel, err := filepath.Rel(ours, protected)
			return err == nil && filepath.IsLocal(rel)
		}) {
			continue
		}
		if err := os.Chmod(protected, 0o700); err != nil {
			return err
		}
	}
	return do()
}

// replaceFile puts data at path as a new file, which it first writes to other.
func replaceFile(path, other string, data []byte) error {
	if err := os.WriteFile(other, data, 0o600); err != nil {
		return err
	}
	err := os.Rename(other, path)
	if err != nil && runtime.GOOS == "windows" {
		// Windows says "access denied" both for a read-only file and for one that is open.
		// Removing it first gets past the first, and names the second.
		if err = os.Remove(path); err == nil {
			err = os.Rename(other, path)
		}
	}
	if err != nil {
		_ = os.Remove(other)
	}
	return err
}

// heapWatch samples the live Go heap, and keeps the most it grew by since it began. It counts
// what the garbage collector finds still in use, so memory that was dropped does not count,
// however much of it there was or however slow the computer is. It does not see memory outside
// the Go heap, such as a mapped file, nor a use that begins and ends between two samples.
type heapWatch struct {
	mu         sync.Mutex
	start, top uint64
}

// watchLiveHeap samples while run runs. held is what the test itself keeps on the heap
// throughout. A test that ran before may still be letting go of its own, which would hide as
// much of what run uses, so it first waits until little more than held is in use.
func watchLiveHeap(t *testing.T, held int, run func(m *heapWatch)) (most uint64) {
	t.Helper()
	const besides = 32 << 20 // the rest of the test program
	m := &heapWatch{}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		m.top = 0
		m.sample()
		if m.start = m.top; m.start < uint64(held)+besides {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d MiB is in use before the test begins, want about %d", m.start>>20, held>>20)
		}
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				m.sample()
			}
		}
	}()
	func() {
		defer func() { close(stop); <-stopped }()
		run(m)
	}()
	return m.top - m.start
}

func (m *heapWatch) sample() {
	m.mu.Lock()
	defer m.mu.Unlock()
	runtime.GC()
	live := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(live)
	m.top = max(m.top, live[0].Value.Uint64())
}

// serve sends data, and measures just before the last of it, when a program that keeps the
// whole download in memory has nearly all of it.
func (m *heapWatch) serve(w http.ResponseWriter, _ *http.Request, data []byte) {
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data[:len(data)-1])
	_ = http.NewResponseController(w).Flush()
	m.sample()
	_, _ = w.Write(data[len(data)-1:])
}

// errNotRead is what the stand-in installer reports when it could not start.
var errNotRead = errors.New("could not start")
