package screens_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A safe update, up to the moment the installer starts (ADR-0026). Each test ends with an
// update that works, so a failure must leave nothing behind that stops the next try, and the
// next try gets the same full checks.

func TestAnUpdateStopsWhenTheWorkspaceCannotBeBackedUp(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	app.changeSomething()
	allow := testenv.RefuseNewFiles(t, filepath.Dir(u.root))
	existing := testenv.BackupsBeside(t, u.root)
	for range 2 {
		app.refuses(u.saysBackupFailed)
	}
	if now := testenv.BackupsBeside(t, u.root); !slices.Equal(now, existing) {
		t.Errorf("backups = %v, want %v", now, existing)
	}
	if u.fetches() != 0 {
		t.Error("the update was downloaded without a backup")
	}
	allow()
	app.updates()
}

func (u *updating) saysBackupFailed(told string) bool { return testenv.SaysBackupFailed(told, u.root) }

// Rolecall keeps the backups of the latest three updates. Every other backup stays, however
// old it is and whatever it is called.
func TestOnlyTheLatestThreeUpdateBackupsAreKept(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	const kept = 3
	u := newUpdating(t)
	app := u.open()

	owned := map[string]map[string]string{}
	keep := func(backup string) { owned[backup] = testenv.WorkspaceState(t, backup) }
	copied := func(from, to string) {
		t.Helper()
		if err := os.CopyFS(to, os.DirFS(from)); err != nil {
			t.Fatal(err)
		}
		keep(to)
	}
	saved := func(to string) {
		t.Helper()
		if page, err := app.submit("/settings/backup", map[string][]string{"destination": {to}}); err != nil || !strings.Contains(page, "Backup saved") {
			t.Fatal(page, err)
		}
		keep(to)
	}
	first := testenv.BackupsBeside(t, u.root)
	if len(first) != 1 {
		t.Fatalf("backups from V1's first open = %v, want 1 (#521)", first)
	}
	keep(first[0])
	copied(first[0], u.root+"-backup-v23-20260101-090000.000") // before a format upgrade (ADR-0021)
	saved(u.root + "-backup-mine")

	// automatic are the update backups still where Rolecall made them, oldest first, and saved
	// what each must give the Owner back.
	var automatic []string
	savedIn := map[string]testenv.Before{}
	update := func() {
		t.Helper()
		app.checkFinds()
		app.changeSomething()
		automatic = append(automatic, app.updates())
		savedIn[automatic[len(automatic)-1]] = u.before
		automatic = automatic[max(0, len(automatic)-kept):]
		var left []string
		for _, backup := range testenv.BackupsBeside(t, u.root) {
			if _, ok := owned[backup]; !ok {
				left = append(left, backup)
			}
		}
		if want := slices.Sorted(slices.Values(automatic)); !slices.Equal(left, want) {
			t.Fatalf("update backups = %v, want %v", left, want)
		}
		for _, backup := range automatic {
			testenv.RequireFullBackup(t, u.root, backup, savedIn[backup])
		}
		for backup, was := range owned {
			if _, err := os.Stat(backup); err != nil {
				t.Fatalf("a backup that is not from an update was removed: %v", err)
			}
			testenv.RequireUnchanged(t, backup, was)
		}
		app = u.open()
	}

	update()
	// The Owner copies the first one, and saves another with a name like it.
	copied(automatic[0], automatic[0]+"-keep")
	saved(automatic[0] + "-mine")
	for range kept + 1 {
		update()
	}
	// The Owner moves away the one that is next to go, and saves a backup where it was.
	moved, place := filepath.Join(t.TempDir(), "moved"), automatic[0]
	if err := os.Rename(place, moved); err != nil {
		t.Fatal(err)
	}
	automatic = automatic[1:]
	keep(moved)
	saved(place)
	for range kept {
		update()
	}
}

// A release that this project did not sign as the version it offers is refused each time.
func TestAnUpdateThatIsNotGenuineIsRefused(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	forged := contents("made by someone else", updateSize)
	for name, change := range map[string]func(t *testing.T, u *updating, r *release){
		"no signature": func(_ *testing.T, _ *updating, r *release) { delete(r.files, signatureFile) },
		"signature cannot be fetched": func(_ *testing.T, _ *updating, r *release) {
			r.unavailable = signatureFile
		},
		"empty signature": func(_ *testing.T, _ *updating, r *release) { r.files[signatureFile] = nil },
		"signature cut short": func(_ *testing.T, _ *updating, r *release) {
			r.files[signatureFile] = r.files[signatureFile][:63]
		},
		"signed with an unknown key": func(t *testing.T, _ *updating, r *release) {
			_, key := newKey(t)
			r.sign(key, r.tag)
		},
		"signed by someone else": func(t *testing.T, _ *updating, r *release) {
			_, key := newKey(t)
			r.files[updateFile] = forged
			r.sign(key, r.tag)
		},
		"file changed": func(_ *testing.T, _ *updating, r *release) { r.files[updateFile] = forged },
		"file and checksums changed": func(_ *testing.T, u *updating, r *release) {
			signature := r.files[signatureFile]
			r.files[updateFile] = forged
			r.sign(u.key, r.tag)
			r.files[signatureFile] = signature
		},
		"file is not in the checksums": func(_ *testing.T, u *updating, r *release) {
			file := r.files[updateFile]
			delete(r.files, updateFile)
			r.sign(u.key, r.tag)
			r.files[updateFile] = file
		},
		"file for another computer": func(_ *testing.T, _ *updating, r *release) {
			r.files[updateFile] = r.files[otherFile]
		},
		// Everything in these is genuine but the version it is offered as.
		"version before this one": func(_ *testing.T, u *updating, r *release) {
			r.files = publish(u.key, "v1.0.0").files
		},
		"version before the one offered": func(_ *testing.T, u *updating, r *release) {
			r.files = publish(u.key, "v1.1.5").files
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpdating(t)
			offered := publish(u.key, offeredVersion)
			change(t, u, offered)
			u.set(func() { u.release = offered })
			app := u.open()
			app.checkFinds()
			for range 2 {
				app.refuses(saysNotGenuine.MatchString)
				if got := u.passes(); got != 0 {
					t.Errorf("UpdateInstaller.Checked ran %d times for an update that is not genuine", got)
				}
			}
			u.set(func() { u.release = u.genuine })
			app.checkFinds()
			app.updates()
		})
	}
}

// The app trusts two keys, so that one can replace the other. Neither is only a spare.
func TestAnUpdateSignedWithEitherTrustedKeyIsInstalled(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	u := newUpdating(t)
	for _, key := range []ed25519.PrivateKey{u.key, u.nextKey} {
		u.set(func() { u.release = publish(key, offeredVersion) })
		app := u.open()
		app.checkFinds()
		app.updates()
	}
}

// An update is over 120 MB, so it must go through a file. Half of it is far more than any
// buffer needs, and far less than keeping the whole file takes.
const (
	largeUpdate = 128 << 20
	mostHeap    = largeUpdate / 2
)

func TestALargeUpdateIsNotHeldOnTheGoHeap(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	u := newUpdating(t)
	u.genuine = publishSized(u.key, offeredVersion, largeUpdate)
	u.set(func() { u.release = u.genuine })
	app := u.open()
	app.checkFinds()
	most := watchGoHeap(t, largeUpdate, func(m *heapWatch) {
		u.set(func() {
			u.serve, u.onPassed = m.serve, m.sample
			u.installer = func(to io.Writer, update io.Reader) error {
				m.sample()
				_, err := io.Copy(to, update)
				return err
			}
		})
		app.updates()
	})
	if most >= mostHeap {
		t.Errorf("the update used %d MiB of the Go heap for a file of %d MiB, want under %d", most>>20, largeUpdate>>20, mostHeap>>20)
	}
}

// The Go heap check must see a download that takes room for the whole file before it asks for
// it, and must not count memory that was used and dropped.
func TestTheGoHeapCheckSeesAWholeFileAndIgnoresWhatWasDropped(t *testing.T) {
	data := contents("large", largeUpdate)
	download := func(read func(get func() io.Reader)) uint64 {
		return watchGoHeap(t, len(data), func(m *heapWatch) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { m.serve(w, r, data) }))
			defer server.Close()
			read(func() io.Reader {
				res, err := server.Client().Get(server.URL)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = res.Body.Close() })
				return res.Body
			})
		})
	}

	const piece = 1 << 20
	for name, tc := range map[string]struct {
		read  func(get func() io.Reader)
		whole bool
	}{
		"room for the whole file, taken before the download": {func(get func() io.Reader) {
			file := make([]byte, len(data)) // GitHub gives the size before the download
			if _, err := io.ReadFull(get(), file); err != nil || !bytes.Equal(file, data) {
				t.Fatalf("the download failed: %v", err)
			}
		}, true},
		"every piece kept": {func(get func() io.Reader) {
			from, kept := get(), [][]byte{}
			for range len(data) / piece {
				kept = append(kept, make([]byte, piece))
				if _, err := io.ReadFull(from, kept[len(kept)-1]); err != nil {
					t.Fatal(err)
				}
			}
			runtime.KeepAlive(kept)
		}, true},
		"the whole file read back and dropped": {func(get func() io.Reader) {
			path := filepath.Join(t.TempDir(), updateFile)
			file, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			if _, err := io.Copy(file, get()); err != nil {
				t.Fatal(err)
			}
			if back, err := os.ReadFile(path); err != nil || len(back) != len(data) {
				t.Fatalf("read it back: %v", err)
			}
		}, true},
		"every piece dropped": {func(get func() io.Reader) {
			from := get()
			for range len(data) / piece {
				if _, err := io.ReadFull(from, make([]byte, piece)); err != nil {
					t.Fatal(err)
				}
			}
		}, false},
	} {
		most := download(tc.read)
		t.Logf("%s: %d MiB", name, most>>20)
		if (most >= mostHeap) != tc.whole {
			t.Errorf("%s: measured as %d MiB, and the limit is %d", name, most>>20, mostHeap>>20)
		}
	}
}

// The swap in the next test must reach a file that is staged in any of the usual folders.
func TestTheStandInForAnotherProgramReachesAStagedUpdate(t *testing.T) {
	u := newUpdating(t)
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	genuine := u.genuine.files[updateFile]
	for _, folder := range []string{os.TempDir(), cache, home, os.Getenv("LOCALAPPDATA"), filepath.Dir(u.root)} {
		for _, inPlace := range []bool{true, false} {
			staged := filepath.Join(folder, "staged", updateFile)
			if err := os.MkdirAll(filepath.Dir(staged), 0o700); err != nil {
				t.Fatal(err)
			}
			// Windows does not replace a file that is open or read-only. Elsewhere neither
			// protects it, so the swap has to reach one that is both.
			protected := inPlace || runtime.GOOS != "windows"
			mode := os.FileMode(0o600)
			if protected {
				mode = 0o400
			}
			if err := os.WriteFile(staged, genuine, mode); err != nil {
				t.Fatal(err)
			}
			var open *os.File
			if protected {
				// The user who took these permissions away can give them back.
				if err := os.Chmod(filepath.Dir(staged), 0o500); err != nil {
					t.Fatal(err)
				}
				if open, err = os.Open(staged); err != nil {
					t.Fatal(err)
				}
			}
			if got := u.swap(forged, inPlace); got.swapped != 1 || got.locked != 0 || got.failed != nil {
				t.Errorf("in place %v: swap %s: %+v", inPlace, staged, got)
			}
			atPath, err := os.ReadFile(staged)
			if err != nil || !bytes.Equal(atPath, forged) {
				t.Errorf("in place %v: %s was not swapped: %v", inPlace, staged, err)
			}
			if protected {
				// Only writing in place reaches a program that has the file open.
				held, err := io.ReadAll(open)
				if err != nil || bytes.Equal(held, forged) != inPlace {
					t.Errorf("in place %v: a program that has %s open read the wrong file: %v", inPlace, staged, err)
				}
				_ = open.Close()
			}
			if err := os.RemoveAll(filepath.Dir(staged)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A swap that fails for a reason other than a lock is a fault in the harness.
func TestAFailedSwapIsNotTakenForProtection(t *testing.T) {
	u := newUpdating(t)
	put(t, filepath.Join(u.home, "staged", updateFile), string(u.genuine.files[updateFile]))
	if err := os.Mkdir(u.otherProgram(), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := u.swap(forged, false); got.swapped != 0 || got.locked != 0 || got.failed == nil {
		t.Errorf("a swap that could not write its own file: %+v", got)
	}
}

// A click when there is no newer, finished version does nothing, even if an earlier check
// found one.
func TestAnOlderVersionIsNeverInstalled(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	for name, listed := range map[string]struct {
		tag        string
		unfinished bool
	}{
		"older":      {tag: "v1.0.9"},
		"the same":   {tag: runningVersion},
		"unfinished": {tag: "v1.3.0", unfinished: true},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpdating(t)
			genuine, other := u.genuine, publish(u.key, listed.tag)
			other.unfinished = listed.unfinished
			u.set(func() { u.release = other })
			app := u.open()
			app.check()
			app.refuses(saysAnything.MatchString)
			if u.fetches() != 0 {
				t.Error("it was downloaded")
			}

			u.set(func() { u.release = genuine })
			app.checkFinds()
			u.set(func() { u.release = other })
			app.refuses(saysAnything.MatchString)

			u.set(func() { u.release = genuine })
			app.checkFinds()
			app.updates()
		})
	}
}

// Another program run by the same user changes the update after it was checked. Installing the
// checked file and installing nothing are both safe.
func TestTheInstallerGetsExactlyTheFileThatWasChecked(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	genuine := contents(offeredVersion+updateFile, updateSize)
	// try updates once while the other program is at work.
	try := func(t *testing.T, u *updating) {
		t.Helper()
		app := u.open()
		app.checkFinds()
		installs := u.installs()
		told, err := app.click()
		if u.installs() == installs {
			if err != nil || !saysAnything.MatchString(told) {
				t.Fatalf("the Owner was not told why the update stopped: %q, %v", told, err)
			}
			app.changeSomething()
		} else if u.installed[installs] != sha256.Sum256(genuine) {
			t.Fatal("the installer was given a file that was not checked")
		}
		app.close()
	}

	// The weak moment is between the check and the first use of the file afterwards. The app
	// says when it is there, so the swap always happens then.
	for name, inPlace := range map[string]bool{"written over": true, "replaced": false} {
		t.Run(name+" as soon as it is checked", func(t *testing.T) {
			u := newUpdating(t)
			u.set(func() { u.onPassed = func() { u.swapWhenChecked(inPlace) } })
			try(t, u)
			if got := u.passes(); got != 1 {
				t.Fatalf("UpdateInstaller.Checked ran %d times for one update, want 1", got)
			}
			requireSwaps(t, u.moment.tried)
			u.set(func() { u.onPassed, u.moment = nil, nil })
			app := u.open()
			app.checkFinds()
			app.updates()
		})
	}

	for name, inPlace := range map[string]bool{"written over": true, "replaced": false} {
		for when, first := range map[string]int64{"before the installer reads it": 0, "while the installer reads it": updateSize / 2} {
			t.Run(name+" "+when, func(t *testing.T) {
				u := newUpdating(t)
				var tried swaps
				u.set(func() {
					u.installer = func(to io.Writer, update io.Reader) error {
						if _, err := io.CopyN(to, update, first); err != nil {
							return err
						}
						tried.add(u.swap(forged, inPlace))
						_, err := io.Copy(to, update)
						return err
					}
				})
				try(t, u)
				requireSwaps(t, tried)
				u.set(func() { u.installer = nil })
				app := u.open()
				app.checkFinds()
				app.updates()
			})
		}
	}

	// Extra cover, and no proof: another program swaps the file back and forth throughout, and
	// may miss the weak moment. It cannot fail an update that is safe.
	t.Run("replaced again and again", func(t *testing.T) {
		const tries = 12
		u := newUpdating(t)
		stop, stopped := make(chan struct{}), make(chan struct{})
		var tried swaps
		go func() {
			defer close(stopped)
			for {
				for _, data := range [][]byte{forged, genuine} {
					select {
					case <-stop:
						return
					default:
						tried.add(u.swap(data, false))
					}
				}
			}
		}()
		func() {
			defer func() { close(stop); <-stopped }()
			for range tries {
				try(t, u)
			}
		}()
		requireSwaps(t, tried)
		app := u.open()
		app.checkFinds()
		app.updates()
	})
}

// requireSwaps fails unless the other program swapped every file it found, or was kept out of it
// by a lock.
func requireSwaps(t *testing.T, tried swaps) {
	t.Helper()
	t.Logf("the other program swapped %d files, and a lock kept it out %d times", tried.swapped, tried.locked)
	if tried.failed != nil {
		t.Errorf("the other program failed to swap a file, which proves nothing about the update: %v", tried.failed)
	}
}

// Whatever ends a download, the version that is open still works and a second try succeeds.
func TestAFailedDownloadLeavesTheOldVersionWorking(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	half := func(w http.ResponseWriter, data []byte) {
		_, _ = w.Write(data[:len(data)/2])
		_ = http.NewResponseController(w).Flush()
	}
	for name, tc := range map[string]struct {
		fail func(u *updating)
		says func(string) bool
	}{
		"server error": {func(u *updating) {
			u.serve = func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}, saysDownloadFailed.MatchString},
		"connection lost partway": {func(u *updating) {
			u.serve = func(w http.ResponseWriter, _ *http.Request, data []byte) {
				half(w, data)
				panic(http.ErrAbortHandler)
			}
		}, saysDownloadFailed.MatchString},
		// Nothing says this file is short, so it may be called damaged or not genuine.
		"ends early": {func(u *updating) {
			u.serve = func(w http.ResponseWriter, _ *http.Request, data []byte) { half(w, data) }
		}, func(told string) bool {
			return saysDownloadFailed.MatchString(told) || saysNotGenuine.MatchString(told)
		}},
		"no internet": {func(u *updating) { u.offline = true }, saysDownloadFailed.MatchString},
		"installer does not start": {func(u *updating) {
			u.installer = func(io.Writer, io.Reader) error { return errNotRead }
		}, saysInstallFailed.MatchString},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpdating(t)
			app := u.open()
			app.checkFinds()
			u.set(func() { tc.fail(u) })
			for range 2 {
				app.refuses(tc.says)
			}
			u.set(func() { u.serve, u.installer, u.offline = nil, nil, false })
			app.updates()
		})
	}

	t.Run("app closed partway", func(t *testing.T) {
		u := newUpdating(t)
		app := u.open()
		app.checkFinds()
		stalled := make(chan struct{}, 1)
		u.set(func() {
			u.serve = func(w http.ResponseWriter, r *http.Request, data []byte) {
				half(w, data)
				stalled <- struct{}{}
				select {
				case <-r.Context().Done():
				case <-u.ended:
				}
			}
		})
		app.aboutToClick()
		clicked := make(chan struct{})
		go func() {
			defer close(clicked)
			_, _ = app.submit(installPath, nil)
		}()
		select {
		case <-stalled:
		case <-clicked:
			t.Fatal("the click was answered before the update was downloaded")
		case <-time.After(clickTime):
			t.Fatal("the update was never downloaded")
		}
		app.close()
		<-clicked
		u.requireBackedUpFirst()
		if err := testenv.DataProblem(t, u.root, u.before); err != nil {
			t.Errorf("a stopped update changed the Workspace: %v", err)
		}

		u.set(func() { u.serve = nil })
		app = u.open()
		app.changeSomething()
		if u.installs() != 0 {
			t.Error("an update that was interrupted was installed")
		}
		app.checkFinds()
		app.updates()
	})
}

// aiClient is an AI client using Rolecall: a real `rolecall mcp` on the Owner's Workspace.
type aiClient struct {
	t       *testing.T
	program *exec.Cmd
	session *sdk.ClientSession
}

func (u *updating) startAIClient(binary string) *aiClient {
	u.t.Helper()
	program := exec.Command(binary, "mcp", "--dir", u.root)
	program.Env = append(os.Environ(), "HOME="+u.home)
	session, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).
		Connect(u.t.Context(), &sdk.CommandTransport{Command: program}, nil)
	if err != nil {
		u.t.Fatal(err)
	}
	u.t.Cleanup(func() { _ = session.Close() })
	return &aiClient{t: u.t, program: program, session: session}
}

// stillWorks fails unless Rolecall still answers the AI client.
func (c *aiClient) stillWorks() {
	c.t.Helper()
	if _, err := c.session.ListTools(c.t.Context(), nil); err != nil {
		c.t.Fatalf("the AI client was cut off: %v", err)
	}
}

func asksToCloseTheAIClient(told string) bool {
	return strings.Contains(told, "AI client") && strings.Contains(told, "Try again")
}

func TestAnUpdateWaitsForARunningAIClient(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	binary := build(t)
	t.Run("open before the click", func(t *testing.T) {
		u := newUpdating(t)
		app := u.open()
		app.checkFinds()
		client := u.startAIClient(binary)
		for range 2 {
			app.refuses(asksToCloseTheAIClient)
			client.stillWorks()
		}
		if u.fetches() != 0 {
			t.Error("the update was downloaded while an AI client was open")
		}
		if err := client.session.Close(); err != nil {
			t.Fatal(err)
		}
		app.updates()
	})
	// A download can take minutes, so an AI client may open during one. One that crashed is
	// not running, and must not hold up updates for good.
	t.Run("opened during the download, then crashed", func(t *testing.T) {
		u := newUpdating(t)
		app := u.open()
		app.checkFinds()
		started := make(chan *aiClient, 1)
		reached, resume := make(chan struct{}), make(chan struct{})
		u.set(func() {
			u.serve = func(w http.ResponseWriter, _ *http.Request, data []byte) {
				close(reached)
				<-resume
				_, _ = w.Write(data)
			}
		})
		// The client starts on this goroutine, since it may end the test.
		app.aboutToClick()
		answered := make(chan struct{})
		var told string
		var err error
		go func() {
			defer close(answered)
			told, err = app.submit(installPath, nil)
		}()
		select {
		case <-reached:
		case <-answered:
			t.Fatalf("the update was never downloaded: %v\n%s", err, told)
		}
		func() {
			defer close(resume)
			started <- u.startAIClient(binary)
		}()
		<-answered
		client := <-started
		u.requireBackedUpFirst()
		if u.installs() != 0 {
			t.Fatal("the installer started while an AI client was open")
		}
		if err != nil || !asksToCloseTheAIClient(told) {
			t.Errorf("the Owner was not asked to close the AI client: %v\n%s", err, told)
		}
		client.stillWorks()
		app.changeSomething()

		u.set(func() { u.serve = nil })
		if err := client.program.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = client.session.Close()
		app.updates()
	})
}

// Rolecall finds an update by itself, and the Owner looks at every page that mentions it.
// The stand-ins fail the test if a file is fetched or the installer starts before the click.
func TestNothingIsDownloadedOrInstalledWithoutAClick(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	const settle = 300 * time.Millisecond
	u := newUpdating(t)
	// #558 shows the pop-up once for each version, but the Update button stays.
	offers := func(app *opened) bool { return offersUpdate.MatchString(body(t, app.get("/today"))) }
	app := u.open()
	if offers(app) {
		t.Fatal("an update is offered before any check")
	}
	app.close()
	if _, err := config.Patch(config.Path(u.home), "automatic_update_checks", true); err != nil {
		t.Fatal(err)
	}
	for launch := range 2 {
		checks := u.checked()
		app := u.open()
		await(t, "the automatic check", func() bool { return u.checked() > checks })
		await(t, fmt.Sprintf("the update on offer at launch %d", launch+1), func() bool { return offers(app) })
		before, backups := u.recordOwnerData(), testenv.BackupsBeside(t, u.root)
		app.checkFinds()
		for _, page := range []string{"/today", "/settings", "/updates/notice", installPath} {
			_ = body(t, app.get(page))
		}
		// Another page on this computer cannot click for the Owner.
		forged := app.post(installPath, "")
		_ = body(t, forged)
		if forged.StatusCode != http.StatusForbidden {
			t.Errorf("a post without the page's token: status %d, want 403", forged.StatusCode)
		}
		time.Sleep(settle) // for work a page started and did not wait for
		if u.fetches() != 0 || u.installs() != 0 {
			t.Fatal("an update started without a click")
		}
		if err := testenv.DataProblem(t, u.root, before); err != nil {
			t.Error(err)
		}
		if now := testenv.BackupsBeside(t, u.root); !slices.Equal(now, backups) {
			t.Errorf("backups = %v, want %v", now, backups)
		}
		app.close()
	}
	app = u.open()
	app.checkFinds()
	app.updates()
}

// offersUpdate finds the lasting sign of an update on a page: its version, or an Update button.
var offersUpdate = regexp.MustCompile(regexp.QuoteMeta(offeredVersion) + `|>\s*Update\s*<`)

// await waits for what the app does by itself.
func await(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited 10 seconds for %s", what)
		}
	}
}
