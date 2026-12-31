package screens_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestFailedUpdatesKeepBackupsFromSuccessfulHandoffs(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	last := app.updates()

	app = u.open()
	app.checkFinds()
	_, otherKey := newKey(t)
	u.set(func() { u.release = publish(otherKey, offeredVersion) })
	for range 5 {
		app.refuses(saysNotGenuine.MatchString)
	}
	if _, err := os.Stat(last); err != nil {
		t.Fatalf("the successful update's backup is gone: %v", err)
	}
	if n := len(testenv.BackupsBeside(t, u.root)); n != 5 {
		t.Errorf("got %d backups, want the first-open backup, the successful update backup and three failed attempts", n)
	}
}

func TestUpdateRetentionKeepsBackupsTheOwnerChanged(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	old := app.updates()
	note := filepath.Join(old, "owner-note.txt")
	put(t, note, "Keep this copy")
	app = u.open()
	app.checkFinds()
	edited := filepath.Join(app.updates(), store.FeedbackFile)
	put(t, edited, "Keep this edited feedback")
	for range 3 {
		app = u.open()
		app.checkFinds()
		app.updates()
	}
	if got, err := os.ReadFile(note); err != nil || string(got) != "Keep this copy" {
		t.Errorf("the Owner's note was lost: %v", err)
	}
	if got, err := os.ReadFile(edited); err != nil || string(got) != "Keep this edited feedback" {
		t.Errorf("the Owner's edited backup file was lost: %v", err)
	}
}

func TestInstallRequiresTheOfferedVersionAndAnEntireRead(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	u.set(func() { u.release = publish(u.key, "v1.3.0") })
	app.refuses(func(told string) bool { return strings.Contains(told, "version changed") })
	if u.fetches() != 0 {
		t.Fatal("downloaded a newer version the Owner was not offered")
	}
	u.set(func() {
		u.release = u.genuine
		u.installer = func(out io.Writer, update io.Reader) error {
			// Simulate a broken installer returning success after reading just one byte.
			_, err := io.CopyN(out, update, 1)
			return err
		}
	})
	app.checkFinds()
	told, err := app.click()
	if err != nil || !strings.Contains(told, "could not take the full update") {
		t.Fatalf("incomplete installer read: %v, %s", err, told)
	}
	app.changeSomething()
	u.set(func() { u.installer = nil })
	app.updates()
}

func TestUpdateRejectsAmbiguousNames(t *testing.T) {
	for _, name := range []string{"duplicate asset", "duplicate checksum"} {
		t.Run(name, func(t *testing.T) {
			u := newUpdating(t)
			r := publish(u.key, offeredVersion)
			if name == "duplicate asset" {
				r.duplicateAsset = updateFile
			} else {
				r.files[checksumsFile] = fmt.Appendf(r.files[checksumsFile], "%x  %s\n", sha256.Sum256(r.files[updateFile]), updateFile)
				r.files[signatureFile] = ed25519.Sign(u.key, append([]byte("Rolecall release "+r.tag+"\n"), r.files[checksumsFile]...))
			}
			u.set(func() { u.release = r })
			app := u.open()
			app.checkFinds()
			app.refuses(saysAnything.MatchString)
			if u.fetches() != 0 || u.passes() != 0 {
				t.Fatal("downloaded the update with an ambiguous name")
			}
			u.set(func() { u.release = u.genuine })
			app.updates()
		})
	}
}

func TestHandoffHoldsLeaseAndRejectsAnotherClick(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()

	u.set(func() {
		u.installer = func(out io.Writer, update io.Reader) error {
			lease, err := store.HoldWorkspaceUpdateUse(u.root, false)
			if lease != nil {
				_ = lease.Close()
			}
			if !errors.Is(err, store.ErrUpdateInUse) {
				t.Errorf("the installer did not hold the exclusive lease: %v", err)
			}
			told, err := app.submit(installPath, nil)
			if err != nil || !strings.Contains(told, "already being prepared") {
				t.Errorf("another click was not refused: %v, %s", err, told)
			}
			_, err = io.Copy(out, update)
			return err
		}
	})
	app.updates()
}

func TestAnotherRolecallHandoffIsExplained(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	lease, err := store.HoldWorkspaceUpdateUse(u.root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	app.refuses(func(told string) bool { return strings.Contains(told, "Another copy of Rolecall") })
}

func TestDownloadConnectionErrorsForReleaseProof(t *testing.T) {
	for _, name := range []string{checksumsFile, signatureFile} {
		t.Run(name, func(t *testing.T) {
			u := newUpdating(t)
			u.set(func() { u.release.disconnect = name })
			app := u.open()
			app.checkFinds()
			app.refuses(saysDownloadFailed.MatchString)
		})
	}
}

func TestUpdateRemovesTemporaryPackageOnSuccessAndFailure(t *testing.T) {
	u := newUpdating(t)
	found := func() []string {
		t.Helper()
		var names []string
		if err := u.eachFile(func(path string, _ os.FileInfo) {
			if strings.HasPrefix(filepath.Base(path), "rolecall-update-") && filepath.Ext(path) != ".txt" {
				names = append(names, path)
			}
		}); err != nil {
			t.Fatal(err)
		}
		return names
	}
	app := u.open()
	app.checkFinds()
	u.set(func() {
		u.serve = func(w http.ResponseWriter, _ *http.Request, data []byte) {
			_, _ = w.Write(data[:len(data)/2])
			panic(http.ErrAbortHandler)
		}
	})
	app.refuses(saysDownloadFailed.MatchString)
	if got := found(); len(got) != 0 {
		t.Errorf("temporary files after a failed download: %v", got)
	}
	u.set(func() {
		u.serve = nil
		u.onPassed = func() {
			if len(found()) != 1 {
				t.Error("the test did not see exactly one temporary package")
			}
		}
		u.installer = func(io.Writer, io.Reader) error { return errors.New("installer refused") }
	})
	app.refuses(saysInstallFailed.MatchString)
	if got := found(); len(got) != 0 {
		t.Errorf("temporary files after failure: %v", got)
	}
	u.set(func() { u.installer = nil })
	app.updates()
	if got := found(); len(got) != 0 {
		t.Errorf("temporary files after handoff: %v", got)
	}
}

func TestUpdateDoesNotUseAnUnreliableLock(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	t.Cleanup(store.SimulateDiskWithoutLocks(filepath.Join(u.root, ".rolecall-update-use")))
	app.refuses(func(told string) bool { return strings.Contains(told, "could not check") })
	if u.fetches() != 0 {
		t.Fatal("downloaded while the lock was unavailable")
	}
}

func TestUpdateRetentionDistinguishesWorkspacesAtTheSamePath(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	old := app.updates()

	if err := os.Rename(u.root, filepath.Join(filepath.Dir(u.root), "previous-search")); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(u.root, os.DirFS("../../../../fixtures/v0.12-workspace")); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		app = u.open()
		app.checkFinds()
		app.updates()
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("lost the previous Workspace's backup: %v", err)
	}
}

func TestUntidyBackupDoesNotBlockAnotherUpdate(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	old := app.updates()
	testenv.RefuseNewFiles(t, old)
	for range 4 {
		app = u.open()
		app.checkFinds()
		app.updates()
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("the untidy backup should have stayed: %v", err)
	}
}

func TestUpdateExplainsAWorkspaceFileItCouldNotBackUp(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	path := filepath.Join(u.root, "cv", "general.md")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	put(t, filepath.Join(filepath.Dir(u.root), "outside.md"), "An external CV")
	if err := os.Symlink("../../outside.md", path); err != nil {
		t.Skipf("cannot make a symlink: %v", err)
	}
	told, err := app.click()
	if err != nil || !strings.Contains(told, "cv/general.md") || !strings.Contains(told, "link") || strings.Contains(told, u.root) {
		t.Errorf("the response did not explain the linked CV using a Workspace-relative path: %v, %s", err, told)
	}
	if u.fetches() != 0 {
		t.Fatal("downloaded after the Workspace backup failed")
	}
}

func TestUpdateOnlyRemovesRecordedCrashLeftoversWhenUnlocked(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "rolecall", "update-downloads-v1")
	var packageName string
	u.onPassed = func() {
		data, err := os.ReadFile(filepath.Join(dir, "active-download"))
		if err != nil {
			t.Error(err)
		}
		packageName = strings.TrimSuffix(string(data), "\n")
	}
	app.updates()
	if packageName == "" {
		t.Fatal("the test did not see the staged package record")
	}
	stale := filepath.Join(dir, packageName)
	unrelated := filepath.Join(dir, "rolecall-update-"+strings.Repeat("A", 26))
	put(t, stale, "abandoned package")
	put(t, filepath.Join(dir, "active-download"), packageName+"\n")
	put(t, unrelated, "the Owner's file")

	hold, err := store.HoldWorkspaceUpdateUse(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Close() })
	app = u.open()
	app.checkFinds()
	app.refuses(func(told string) bool { return strings.Contains(told, "Another copy of Rolecall") })
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("removed a package while its lock was held: %v", err)
	}
	_ = hold.Close()
	u.set(func() { u.onPassed = nil })
	app.updates()
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("recorded leftover was not removed: %v", err)
	}
	if content, err := os.ReadFile(unrelated); err != nil || string(content) != "the Owner's file" {
		t.Errorf("unrecorded file was changed or removed: %v", err)
	}
}

func TestAnOversizedSignedChecksumListIsRefused(t *testing.T) {
	u := newUpdating(t)
	r := publish(u.key, offeredVersion)
	r.files[checksumsFile] = append(r.files[checksumsFile], bytes.Repeat([]byte("\n"), 2<<20)...)
	r.files[signatureFile] = ed25519.Sign(u.key, append([]byte("Rolecall release "+r.tag+"\n"), r.files[checksumsFile]...))
	u.set(func() { u.release = r })
	app := u.open()
	app.checkFinds()
	app.refuses(saysNotGenuine.MatchString)
	if u.fetches() != 0 {
		t.Error("downloaded the installer after the checksum list exceeded its own size limit")
	}
}
