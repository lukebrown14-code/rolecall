package mcp

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// An Application another program moved between a tool's read and its write is refused as a
// conflict is: the client is told to read it again. Only a race reaches this from a tool.
func TestAChangedApplicationIsRefused(t *testing.T) {
	e := toError(fmt.Errorf("move: %w", &tracker.ChangedError{Folder: "/workspace/jobs/SWE/role", Status: "Applied"}))
	if e.Code != Refused || e.Path != "/workspace/jobs/SWE/role" || !strings.Contains(e.Reason, "Read the Application again") {
		t.Fatalf("%+v", e)
	}
}

// A revision conflict names the Application, not meta.yml: in a SQLite Workspace the record
// lives in rolecall.sqlite, so pointing the client at a file would send it the wrong way.
func TestAConflictDoesNotNameMetaYML(t *testing.T) {
	e := toError(fmt.Errorf("patch: %w", store.ErrConflict))
	if e.Code != Refused || strings.Contains(e.Reason, "meta.yml") || !strings.Contains(e.Reason, "Read the Application again") {
		t.Fatalf("%+v", e)
	}
}

// A file that changed under a write is a conflict, whether or not the error names the file.
func TestAFileThatChangedUnderAWriteIsRefused(t *testing.T) {
	for path, err := range map[string]error{
		"":                   store.ErrReplacedChanged,
		"/workspace/cv/a.md": &fs.PathError{Op: "write", Path: "/workspace/cv/a.md", Err: store.ErrReplacedChanged},
	} {
		e := toError(fmt.Errorf("save: %w", err))
		if e.Code != Refused || e.Path != path || e.Reason != store.ErrReplacedChanged.Error() {
			t.Errorf("%+v", e)
		}
	}
}

// A path under the Workspace is named relative to it, one elsewhere under home from ~, and
// a folder that only starts with the same name is left as it is.
func TestShownFromHidesPrivatePaths(t *testing.T) {
	testenv.SkipOnWindows(t, "the cases are Unix paths; error_paths_test covers this system's own")
	t.Setenv("HOME", "/home/owner")
	t.Setenv("USERPROFILE", "/home/owner")
	for _, c := range []struct{ path, reason, wantPath, wantReason string }{
		{"/home/owner/ws/jobs/SWE/role", "is likely the same role", "jobs/SWE/role", "is likely the same role"},
		{"/home/owner/ws", "does not exist", ".", "does not exist"},
		{"/home/owner/plugin/templates", "cannot be read", "~/plugin/templates", "cannot be read"},
		{"", "copy /home/owner/ws/cv/general.md to /home/owner/Downloads/cv.pdf", "", "copy cv/general.md to ~/Downloads/cv.pdf"},
		{"/home/owner/ws-old/jobs", "", "~/ws-old/jobs", ""},
		{"/home/owneress/x", "", "/home/owneress/x", ""},
		{"/srv/shared/file", "", "/srv/shared/file", ""},
	} {
		got := (&Error{Code: Invalid, Path: c.path, Reason: c.reason}).shownFrom("/home/owner/ws")
		if got.Path != c.wantPath || got.Reason != c.wantReason || got.Code != Invalid {
			t.Errorf("%q %q shown as %q %q, want %q %q", c.path, c.reason, got.Path, got.Reason, c.wantPath, c.wantReason)
		}
	}
}

// A change that was made is a result with a warning, and one that was partly made an error.
func TestAMadeChangeIsAWarning(t *testing.T) {
	var out warned
	out.warn("first")
	if err := out.made(&store.UnfinishedError{InUse: "New.pdf"}); err != nil || !strings.HasPrefix(out.Warning, "first. done, but") || !strings.Contains(out.Warning, "In use now: New.pdf") {
		t.Errorf("%v, warning %q", err, out.Warning)
	}
	for _, err := range []error{&store.UnfinishedError{InUse: "New.pdf", Next: "Attach it again"}, store.ErrNotDurable} {
		out = warned{}
		if got := out.made(err); got != err || out.Warning != "" {
			t.Errorf("%v became %v, warning %q", err, got, out.Warning)
		}
	}
}

// An attachment that was saved but not finished is not reported as if nothing was done.
func TestAnUnfinishedAttachmentNamesTheFileInUse(t *testing.T) {
	err := &store.UnfinishedError{InUse: "New.pdf", Next: "Attach it again", Cause: store.ErrAttachedChanged}
	for _, e := range []error{documentError("cv", err), deletedError("cv", err)} {
		if e.(*Error).Code != ExternalFailed || !strings.Contains(e.Error(), "In use now: New.pdf") {
			t.Errorf("%v", e)
		}
	}
}

// A change the disk did not confirm is not "cannot be accessed": the client is told that nothing
// was changed. One that could not be put back names both files.
func TestAnUnconfirmedChangeSaysWhatIsThere(t *testing.T) {
	err := &fs.PathError{Op: "write", Path: "cv/general.md", Err: fmt.Errorf("%w: input/output error", store.ErrNotDurable)}
	for _, e := range []error{toError(err), documentError("cv", err), deletedError("cv", err), buildError("cv", err)} {
		if got := toError(e); got.Code != ExternalFailed || got.Path != "cv/general.md" || !strings.Contains(got.Reason, "still in use") {
			t.Errorf("%+v", got)
		}
	}
	left := toError(&store.UnfinishedError{InUse: "general.md", Kept: "the list of deleted items", Next: "Save it again", Cause: err})
	if left.Code != ExternalFailed || !strings.Contains(left.Reason, "In use now: general.md. The one it replaces is in the list of deleted items") {
		t.Errorf("%+v", left)
	}
}
