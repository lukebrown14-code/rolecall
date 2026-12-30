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
	"slices"
	"strconv"
	"strings"
	"sync"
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

// contents is a file no other name shares, always updateSize long.
func contents(name string) []byte {
	data := make([]byte, updateSize)
	_, _ = rand.NewChaCha8(sha256.Sum256([]byte(name))).Read(data)
	return data
}

// publish is a genuine release of tag, signed with key.
func publish(key ed25519.PrivateKey, tag string) *release {
	r := &release{tag: tag, files: map[string][]byte{
		updateFile: contents(tag + updateFile),
		otherFile:  contents(tag + otherFile),
	}}
	r.sign(key, tag)
	return r
}

// sign writes the checksums of the release's files and signs them as the release of tag.
//
// This is the only place that knows how a release is signed: Ed25519 over the version and
// checksums.txt, so that the files of one version cannot be served as another. The Owner has
// yet to approve that (#554). Another method changes this function and UpdateInstaller.Key,
// and no test.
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
	key        ed25519.PrivateKey
	public     ed25519.PublicKey
	github     *httptest.Server
	ended      chan struct{}
	now        time.Time
	limit      int // the last rule changeSomething saved

	mu       sync.Mutex
	release  *release
	offline  bool
	clicked  bool     // the Owner has clicked Install and restart in this run of the app
	existing []string // the backups there were at the last click
	checks   int      // requests for the latest release
	fetched  int      // requests for the update itself
	// serve, when set, answers a request for the update itself.
	serve func(w http.ResponseWriter, r *http.Request, data []byte)
	// installer, when set, runs instead of reading the update to its end.
	installer func(update io.Reader) ([]byte, error)
	installed [][]byte // what the installer was given, each time it could read all of it
}

func newUpdating(t *testing.T) *updating {
	t.Helper()
	u := &updating{
		t: t, root: testenv.BeforeV1Workspace(t, "../../../../fixtures"), home: t.TempDir(),
		ended: make(chan struct{}), now: time.Date(2026, 9, 1, 12, 0, 0, 0, time.Local),
		limit: 30,
	}
	// Wherever a download is kept, it is kept in here.
	for name, folder := range map[string]string{"HOME": "", "XDG_CACHE_HOME": ".cache", "XDG_STATE_HOME": ".state", "TMPDIR": "tmp"} {
		folder = filepath.Join(u.home, folder)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, folder)
	}
	u.public, u.key = newKey(t)
	u.release = publish(u.key, offeredVersion)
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
		http.Redirect(w, r, "/stored/"+name, http.StatusFound)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/stored/")
	data, ok := release.files[name]
	if !ok || name == release.unavailable {
		http.NotFound(w, r)
		return
	}
	u.mu.Lock()
	if !u.clicked {
		u.t.Errorf("%s was downloaded without a click", name)
	}
	if name == updateFile {
		u.fetched++
		if len(u.added()) == 0 {
			u.t.Error("the update was downloaded before the Workspace was backed up")
		}
	}
	u.mu.Unlock()
	if name == updateFile && serve != nil {
		serve(w, r, data)
		return
	}
	_, _ = w.Write(data)
}

// added are the backups made since the last click. The caller holds mu.
func (u *updating) added() []string {
	return slices.DeleteFunc(testenv.BackupsBeside(u.t, u.root), func(backup string) bool {
		return slices.Contains(u.existing, backup)
	})
}

// install is the stand-in for the installer.
func (u *updating) install(_ context.Context, update io.Reader) error {
	u.mu.Lock()
	clicked, read := u.clicked, u.installer
	u.mu.Unlock()
	if !clicked {
		u.t.Error("the installer started without a click")
	}
	if read == nil {
		read = io.ReadAll
	}
	data, err := read(update)
	if err != nil {
		return err
	}
	u.set(func() { u.installed = append(u.installed, data) })
	return nil
}

func (u *updating) installs() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.installed)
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
		screens.WithUpdateInstaller(screens.UpdateInstaller{Key: u.public, File: updateFile, Install: u.install}),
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
	if page := app.check(); !strings.Contains(page, offeredVersion) {
		app.t.Fatalf("the check did not find %s:\n%s", offeredVersion, page)
	}
}

// click clicks Install and restart. An app that closes for the installer may not answer.
func (app *opened) click() (string, error) {
	existing := testenv.BackupsBeside(app.t, app.root)
	app.u.set(func() { app.u.clicked, app.u.existing = true, existing })
	return app.submit(installPath, nil)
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

// recordOwnerData is testenv.RecordBefore without the files Rolecall keeps for itself, such as
// the activity log, which an update may write to.
func (u *updating) recordOwnerData() testenv.Before {
	u.t.Helper()
	before := testenv.RecordBefore(u.t, u.root)
	maps.DeleteFunc(before.State, func(name, _ string) bool {
		return strings.HasPrefix(name, ".rolecall-") && !strings.HasPrefix(name, ".rolecall-original")
	})
	return before
}

// refuses clicks Install and restart, which must stop with a reason that matches says. The
// installer never starts, no data changes, and the app that is open still works.
func (app *opened) refuses(says func(string) bool) {
	app.t.Helper()
	u := app.u
	installs, before := u.installs(), u.recordOwnerData()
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
	if err := testenv.DataProblem(app.t, app.root, before); err != nil {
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
	installs, before := u.installs(), u.recordOwnerData()
	told, err := app.click()
	if got := u.installs() - installs; got != 1 {
		app.t.Fatalf("the installer took the update %d times, want 1; err = %v, the app said:\n%s", got, err, told)
	}
	if !bytes.Equal(u.installed[installs], contents(offeredVersion+updateFile)) {
		app.t.Error("the installer was given another file")
	}
	app.close()
	if err := testenv.DataProblem(app.t, app.root, before); err != nil {
		app.t.Errorf("the update changed the Workspace: %v", err)
	}
	u.mu.Lock()
	added := u.added()
	u.mu.Unlock()
	if len(added) != 1 {
		app.t.Fatalf("backups made for the update = %v, want 1", added)
	}
	testenv.RequireFullBackup(app.t, app.root, added[0], before)
	return added[0]
}

// swap puts data in place of every copy of the update on this computer, as another program run
// by the same user could. In place, it writes over the file, so that a program that has it open
// reads the new bytes. Otherwise it puts another file at the same path.
func (u *updating) swap(data []byte, inPlace bool) {
	for _, folder := range []string{u.home, filepath.Dir(u.root)} {
		_ = filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return nil // it may have been removed since
			}
			if info, err := entry.Info(); err != nil || info.Size() != updateSize {
				return nil
			}
			if inPlace {
				_ = os.Chmod(path, 0o600)
				_ = os.WriteFile(path, data, 0o600)
				return nil
			}
			other := filepath.Join(u.home, "other-program")
			if err := os.WriteFile(other, data, 0o600); err == nil {
				_ = os.Rename(other, path)
			}
			return nil
		})
	}
}

// errNotRead is what the stand-in installer reports when it could not start.
var errNotRead = errors.New("could not start")
