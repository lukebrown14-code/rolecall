package screens_test

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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

	var automatic []string
	for n := range kept + 2 {
		app.checkFinds()
		app.changeSomething()
		automatic = append(automatic, app.updates())
		var left []string
		for _, backup := range testenv.BackupsBeside(t, u.root) {
			if _, ok := owned[backup]; !ok {
				left = append(left, backup)
			}
		}
		want := slices.Sorted(slices.Values(automatic[max(0, len(automatic)-kept):]))
		if !slices.Equal(left, want) {
			t.Fatalf("update backups after update %d = %v, want %v", n+1, left, want)
		}
		app = u.open()
		if n == 0 {
			// The Owner keeps the first one, and saves another with a name like it.
			copied(automatic[0], automatic[0]+"-keep")
			saved(automatic[0] + "-mine")
		}
	}
	for backup, was := range owned {
		if _, err := os.Stat(backup); err != nil {
			t.Errorf("a backup that is not from an update was removed: %v", err)
			continue
		}
		testenv.RequireUnchanged(t, backup, was)
	}
}

// A release that this project did not sign as the version it offers is refused each time.
func TestAnUpdateThatIsNotGenuineIsRefused(t *testing.T) {
	t.Skip("#554 backs up, downloads and checks an update")
	forged := contents("made by someone else")
	for name, change := range map[string]func(t *testing.T, u *updating, r *release){
		"no signature": func(_ *testing.T, _ *updating, r *release) { delete(r.files, signatureFile) },
		"signature cannot be fetched": func(_ *testing.T, _ *updating, r *release) {
			r.unavailable = signatureFile
		},
		"empty signature": func(_ *testing.T, _ *updating, r *release) { r.files[signatureFile] = nil },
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
			genuine := u.release
			offered := publish(u.key, offeredVersion)
			change(t, u, offered)
			u.set(func() { u.release = offered })
			app := u.open()
			app.checkFinds()
			for range 2 {
				app.refuses(saysNotGenuine.MatchString)
			}
			u.set(func() { u.release = genuine })
			app.checkFinds()
			app.updates()
		})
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
			genuine, other := u.release, publish(u.key, listed.tag)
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
	forged := contents("made by another program")
	genuine := contents(offeredVersion + updateFile)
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
		} else if !bytes.Equal(u.installed[installs], genuine) {
			t.Fatal("the installer was given a file that was not checked")
		}
		app.close()
	}

	for name, inPlace := range map[string]bool{"written over": true, "replaced": false} {
		for when, first := range map[string]int64{"before the installer reads it": 0, "while the installer reads it": updateSize / 2} {
			t.Run(name+" "+when, func(t *testing.T) {
				u := newUpdating(t)
				u.set(func() {
					u.installer = func(update io.Reader) ([]byte, error) {
						var data bytes.Buffer
						if _, err := io.CopyN(&data, update, first); err != nil {
							return nil, err
						}
						u.swap(forged, inPlace)
						_, err := data.ReadFrom(update)
						return data.Bytes(), err
					}
				})
				try(t, u)
				u.set(func() { u.installer = nil })
				app := u.open()
				app.checkFinds()
				app.updates()
			})
		}
	}

	// The moment between the check and the installer cannot be seen from here, so the other
	// program swaps the file back and forth throughout. This cannot fail an update that is
	// safe. It catches one that opens the file again after checking it in most runs, not all.
	t.Run("replaced again and again", func(t *testing.T) {
		const tries = 12
		u := newUpdating(t)
		stop, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			for {
				for _, data := range [][]byte{forged, genuine} {
					select {
					case <-stop:
						return
					default:
						u.swap(data, false)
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
		app := u.open()
		app.checkFinds()
		app.updates()
	})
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
			u.installer = func(io.Reader) ([]byte, error) { return nil, errNotRead }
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
		before := u.recordOwnerData()
		clicked := make(chan struct{})
		go func() {
			defer close(clicked)
			_, _ = app.click()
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
		if err := testenv.DataProblem(t, u.root, before); err != nil {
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
		answered := make(chan struct{})
		var told string
		var err error
		go func() {
			defer close(answered)
			told, err = app.click()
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
	if err := config.Patch(config.Path(u.home), "automatic_update_checks", true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		app := u.open()
		for deadline := time.Now().Add(10 * time.Second); !strings.Contains(body(t, app.get("/updates/notice")), offeredVersion); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the automatic check did not find the update")
			}
		}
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
	app := u.open()
	app.checkFinds()
	app.updates()
}
