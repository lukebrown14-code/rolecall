package mcp_test

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// brokenFS is a disk that fails to delete a file called stuck, and flushes no folder once a file
// called unconfirmed was put in place or deleted.
type brokenFS struct {
	stuck, unconfirmed atomic.Value
	failing            atomic.Bool
	// swapped is a file that a folder takes the place of once it was put in place and flushed.
	swapped, root string
	placed        bool
}

var errBroken = errors.New("injected I/O error")

func is(name *atomic.Value, path string) bool {
	want, _ := name.Load().(string)
	return want != "" && filepath.Base(path) == want
}

func (*brokenFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (*brokenFS) MkdirAll(p string, mode os.FileMode) error { return os.MkdirAll(p, mode) }
func (*brokenFS) Mkdir(p string, mode os.FileMode) error    { return os.Mkdir(p, mode) }
func (*brokenFS) RemoveAll(p string) error                  { return os.RemoveAll(p) }

func (f *brokenFS) Rename(from, to string) error {
	if f.failing.Load() {
		return errBroken
	}
	if strings.Contains(to, ".rolecall-saving-") { // on its way: only a name in use counts
		return os.Rename(from, to)
	}
	return f.place(from, to, os.Rename)
}

func (f *brokenFS) RenameNew(from, to string) error {
	return f.place(from, to, store.OSFiles{}.RenameNew)
}

func (f *brokenFS) Swap(from, to string) error { return f.place(from, to, store.OSFiles{}.Swap) }

// place gives a file a name that is in use.
func (f *brokenFS) place(from, to string, rename func(string, string) error) error {
	if f.failing.Load() {
		return errBroken
	}
	err := rename(from, to)
	if err == nil && is(&f.unconfirmed, to) {
		f.failing.Store(true)
	}
	f.placed = f.placed || err == nil && f.swapped != "" && to == f.swapped
	return err
}

func (f *brokenFS) Remove(path string) error {
	if f.failing.Load() || is(&f.stuck, path) {
		return errBroken
	}
	err := os.Remove(path)
	if err == nil && is(&f.unconfirmed, path) {
		f.failing.Store(true)
	}
	return err
}

func (f *brokenFS) SyncDir(path string) error {
	if f.failing.Load() {
		return errBroken
	}
	if path == f.root && f.placed && f.swapped != "" {
		swapped := f.swapped
		f.swapped = ""
		return errors.Join(os.Remove(swapped), os.Mkdir(swapped, 0o700))
	}
	return nil
}

func brokenSession(t *testing.T) (*sdk.ClientSession, *store.Store, *brokenFS) {
	t.Helper()
	disk := &brokenFS{}
	s, err := store.OpenWithFileSystem(testenv.ImportedFixture(t, fixtures), disk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return newSession(t, s, pluginDir(t)), s, disk
}

// A change that was made is a normal result with a warning and its recovery number, never an error:
// a client that gets an error makes the change again.
func TestAMadeChangeReturnsItsResultWithAWarning(t *testing.T) {
	t.Parallel()
	session, s, disk := brokenSession(t)
	call := func(tool, unconfirmed string, args map[string]any, texts ...string) map[string]any {
		t.Helper()
		disk.unconfirmed.Store(unconfirmed)
		result := callTool(t, session, tool, args)
		if !disk.failing.Load() && unconfirmed != "" {
			t.Fatalf("%s never put %s in place or deleted it: %s", tool, unconfirmed, errorText(t, result))
		}
		disk.unconfirmed.Store("")
		disk.failing.Store(false)
		if result.IsError {
			t.Fatalf("%s = %s", tool, errorText(t, result))
		}
		out := decode[map[string]any](t, result)
		warning, _ := out["warning"].(string)
		for _, text := range texts {
			if !strings.Contains(warning, text) {
				t.Errorf("%s warned %q, which lacks %q", tool, warning, text)
			}
		}
		if records := activity(t, s.Root()); unconfirmed != "" && (records[len(records)-1]["source"] != tool || records[len(records)-1]["outcome"] != "ok") {
			t.Errorf("%s was recorded as %v", tool, records[len(records)-1])
		}
		return out
	}
	const fern = "SWE/fern"
	content := base64.StdEncoding.EncodeToString([]byte("a file"))

	call("write_document", "gaps.md", map[string]any{"id": fern, "kind": "gaps", "markdown": "# Gaps"}, "done, but", "In use now: gaps.md")
	if out := call("edit_notes", "notes.md", map[string]any{"id": fern, "text": "My notes", "expected_revision": notesRevision(t, s, fern)}, "done, but"); out["revision"] == "" {
		t.Errorf("edit_notes = %v, want the revision", out)
	}
	if out := call("attach_file", "Mine.pdf", map[string]any{"id": fern, "document": "resume", "was": 0, "name": "Mine.pdf", "content_base64": content}, "done, but"); out["version"] == 0.0 {
		t.Errorf("attach_file = %v, want the version", out)
	}

	writeCV(t, session, "# Earlier")
	if out := call("write_cv", "general.md", map[string]any{"name": "general", "markdown": "# Alex Quinn", "replace": true}, "done, but", "general.md"); out["replaced"] != true {
		t.Errorf("write_cv = %v, want replaced", out)
	}
	deletedCV := call("delete_cv", "general.md", map[string]any{"name": "general", "revision": readCVText(t, session, "general").Revision}, "done, but", "deleted item")
	restored := call("restore_deleted_item", "general.md", map[string]any{"deleted_item": deletedCV["deleted_item"]}, "done, but", "Deleted item")
	if restored["name"] != "general" || restored["id"] != deletedCV["deleted_item"] {
		t.Errorf("restore_deleted_item = %v", restored)
	}

	attached := call("attach_general_cv_file", "CV.pdf", map[string]any{"name": "CV.pdf", "content_base64": content, "version": ""}, "done, but", "In use now: CV.pdf")
	removed := call("remove_general_cv_file", "CV.pdf", map[string]any{"version": attached["version"]}, "done, but", "CV.pdf")
	if removed["deleted_item"] == nil || removed["deleted_item"] == 0.0 {
		t.Errorf("remove_general_cv_file = %v, want its recovery number", removed)
	}
	call("restore_deleted_item", "", map[string]any{"deleted_item": removed["deleted_item"]})
}

func notesRevision(t *testing.T, s *store.Store, id string) string {
	t.Helper()
	notes, err := s.ReadNotes(filepath.Join(s.Root(), "jobs", filepath.FromSlash(id)))
	if err != nil {
		t.Fatal(err)
	}
	return notes.Revision()
}

// A CV deletion that stopped half way is an error, as it is to be finished, and names the item that
// holds all of the CV.
func TestAPartlyDeletedCVNamesItsItem(t *testing.T) {
	t.Parallel()
	session, s, disk := brokenSession(t)
	writeCV(t, session, "# Alex Quinn\n")
	if _, err := s.PublishCVPDF("general", "Alex Quinn.pdf", []byte("%PDF-1.7\nSynthetic\n%%EOF")); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"name": "general", "revision": readCVText(t, session, "general").Revision}
	disk.stuck.Store("general.md")
	got := failureOf(t, callTool(t, session, "delete_cv", args))
	disk.stuck.Store("")
	items, err := s.DeletedItems()
	if err != nil || len(items) == 0 {
		t.Fatal(items, err)
	}
	for _, text := range []string{"general.md could not be deleted", "Deleted already: Alex Quinn.pdf", "deleted item"} {
		if got.Code != mcp.ExternalFailed || !strings.Contains(got.Message, text) {
			t.Errorf("delete_cv = %+v, which lacks %q", got, text)
		}
	}
	item := deleted(t, session, "delete_cv", args)
	if item != items[0].ID {
		t.Errorf("the deletion again gave item %d, want %d", item, items[0].ID)
	}
	restoreItem(t, session, item, "")
	if _, err := os.Stat(filepath.Join(s.Root(), "cv", "out", "general", "Alex Quinn.pdf")); err != nil {
		t.Error(err)
	}
}

// The same text again is confirmed, so a disk that still fails is not reported as sound.
func TestTheSameDocumentAgainIsConfirmed(t *testing.T) {
	t.Parallel()
	session, _, disk := brokenSession(t)
	args := map[string]any{"id": "SWE/fern", "kind": "gaps", "markdown": "# Gaps"}
	disk.unconfirmed.Store("gaps.md")
	for range 2 {
		out := decode[map[string]any](t, callTool(t, session, "write_document", args))
		if warning, _ := out["warning"].(string); !strings.Contains(warning, "In use now: gaps.md") {
			t.Errorf("write_document = %v, want the warning", out)
		}
	}
	disk.unconfirmed.Store("")
	disk.failing.Store(false)
	if out := decode[map[string]any](t, callTool(t, session, "write_document", args)); out["warning"] != nil {
		t.Errorf("on a sound disk write_document = %v", out)
	}
}

// A restore that was made is a result, also when its new version cannot be looked up.
func TestAMadeChangeWithoutItsVersionIsAWarning(t *testing.T) {
	t.Parallel()
	session, s, disk := brokenSession(t)
	folder := filepath.Join(s.Root(), "jobs", "SWE", "fern")
	for _, text := range []string{"one", "two"} {
		if err := s.WriteDocument(folder, "gaps.md", []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	versions, err := s.DocumentHistory(folder, "gaps.md")
	if err != nil || len(versions) < 2 {
		t.Fatal(versions, err)
	}
	disk.root, disk.swapped = s.Root(), filepath.Join(folder, "gaps.md")
	result := callTool(t, session, "restore_document_version",
		map[string]any{"id": "SWE/fern", "file": "gaps", "version": versions[1].ID, "was": versions[0].ID})
	if result.IsError {
		t.Fatalf("restore_document_version = %s", errorText(t, result))
	}
	out := decode[map[string]any](t, result)
	if warning, _ := out["warning"].(string); !strings.Contains(warning, "document_history") || disk.swapped != "" {
		t.Errorf("restore_document_version = %v", out)
	}
}

// brokenLog is a disk that confirms and deletes nothing once a file is in manual-sweeps/.
type brokenLog struct {
	store.OSFiles
	broken *atomic.Bool
}

func (d brokenLog) RenameNew(from, to string) error {
	err := d.OSFiles.RenameNew(from, to)
	if err == nil && filepath.Base(filepath.Dir(to)) == "manual-sweeps" {
		d.broken.Store(true)
	}
	return err
}

func (d brokenLog) Rename(from, to string) error {
	if d.broken.Load() {
		return errBroken
	}
	return d.OSFiles.Rename(from, to)
}

func (d brokenLog) SyncDir(path string) error {
	if d.broken.Load() {
		return errBroken
	}
	return d.OSFiles.SyncDir(path)
}

// A record that is there has its path in the result, so a client does not record the searches again.
func TestARecordedManualSearchIsNotAnError(t *testing.T) {
	t.Parallel()
	_, root := manualWorkspace(t)
	broken := &atomic.Bool{}
	s, err := store.OpenWithFileSystem(root, brokenLog{broken: broken})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	result := callTool(t, connect(t, mcp.SweepTools(s, pluginDir(t))), "record_manual_search", map[string]any{"results": []any{searched(nil)}})
	if !broken.Load() || result.IsError {
		t.Fatalf("record_manual_search = %s, want a result", errorText(t, result))
	}
	out := decode[map[string]any](t, result)
	path, _ := out["path"].(string)
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); err != nil || path == "" {
		t.Errorf("path = %q, %v; want the file", path, err)
	}
	if warning, _ := out["warning"].(string); !strings.Contains(warning, "done, but") {
		t.Errorf("warning = %q", warning)
	}
}
