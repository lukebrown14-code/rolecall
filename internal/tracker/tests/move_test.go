package tracker_test

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// moveFS is the OS with writes that can be made to fail: fail sees the path a file is
// published to, a folder renamed to or a folder flushed.
type moveFS struct {
	fail func(path string) error
	// lost, when it names a file, fails every folder flush once that file is deleted.
	lost *string
}

func (f moveFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (f moveFS) Rename(from, to string) error {
	if strings.Contains(to, ".rolecall-saving-") { // on its way: only a name in use counts
		return os.Rename(from, to)
	}
	return f.place(from, to, os.Rename)
}

func (f moveFS) RenameNew(from, to string) error { return f.place(from, to, store.OSFiles{}.RenameNew) }

func (f moveFS) Swap(from, to string) error { return f.place(from, to, store.OSFiles{}.Swap) }

// place gives a file a name that is in use.
func (f moveFS) place(from, to string, rename func(string, string) error) error {
	if err := f.fail(to); err != nil {
		return err
	}
	return rename(from, to)
}
func (f moveFS) Remove(p string) error {
	err := os.Remove(p)
	if err == nil && filepath.Base(p) == *f.lost {
		*f.lost = lostNow
	}
	return err
}
func (moveFS) MkdirAll(p string, mode os.FileMode) error { return os.MkdirAll(p, mode) }
func (moveFS) Mkdir(p string, mode os.FileMode) error    { return os.Mkdir(p, mode) }
func (moveFS) RemoveAll(p string) error                  { return os.RemoveAll(p) }
func (f moveFS) SyncDir(p string) error {
	if *f.lost == lostNow {
		return errDisk
	}
	return f.fail(p)
}

const lostNow = "/"

var errDisk = errors.New("disk full")

// diskFull reports a write that failed as the bench made it: in a file or in the database.
func diskFull(err error) bool {
	return errors.Is(err, errDisk) || (err != nil && strings.Contains(err.Error(), "disk full"))
}

// moveBench is a Session over a temp Workspace, with a clock set by hand and writes that
// fail on demand.
type moveBench struct {
	t     *testing.T
	root  string
	store *store.Store
	*tracker.Session
	now  time.Time
	fail func(path string) error // nil lets every write through
	lost string                  // as moveFS has it
}

func newMoveBench(t *testing.T) *moveBench {
	t.Helper()
	b := &moveBench{t: t, root: testenv.ImportedFixture(t, "../../../fixtures/workspace"), now: time.Date(2026, time.October, 1, 9, 0, 0, 0, time.UTC)}
	b.open()
	return b
}

// open imports the files under the root, if they are not imported yet, and starts a Session
// over them. The Workspace is opened a second time with a filesystem whose writes can fail.
func (b *moveBench) open() {
	b.t.Helper()
	imported, err := store.OpenWorkspace(b.root)
	if err != nil {
		b.t.Fatal(err)
	}
	if err := imported.Close(); err != nil {
		b.t.Fatal(err)
	}
	s, err := store.OpenWithFileSystem(b.root, moveFS{func(path string) error {
		if b.fail == nil {
			return nil
		}
		return b.fail(path)
	}, &b.lost})
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = s.Close() })
	b.store, b.Session = s, tracker.NewSession(s, func() time.Time { return b.now })
}

// settle writes the records the database holds back to meta.yml, for reimport.
func (b *moveBench) settle() {
	b.t.Helper()
	apps, err := b.store.Scan()
	if err != nil {
		b.t.Fatal(err)
	}
	for _, a := range apps {
		if _, err := os.Stat(a.Folder); err != nil {
			continue // its folder was taken away
		}
		text, err := b.store.ReadText(a.Folder, "meta.yml")
		if err != nil {
			b.t.Fatal(err)
		}
		b.write(filepath.Join(a.Folder, "meta.yml"), string(text))
	}
}

// reimport makes the records written under the root part of the Workspace: the import reads
// meta.yml once, so the database is made again. That starts a new Session, so a test adds its
// Applications before it moves them.
func (b *moveBench) reimport() {
	b.t.Helper()
	if err := b.store.Close(); err != nil {
		b.t.Fatal(err)
	}
	for _, name := range []string{"rolecall.sqlite", "rolecall.sqlite-wal", "rolecall.sqlite-shm", ".rolecall-original", ".versions"} {
		if err := os.RemoveAll(filepath.Join(b.root, name)); err != nil {
			b.t.Fatal(err)
		}
	}
	b.open()
}

// add saves an Application at status (the meta.yml lines in extra included) with the files
// given, and returns it.
func (b *moveBench) add(name, status, extra string, files ...string) store.Application {
	b.t.Helper()
	dir := filepath.Join(b.root, "jobs", "SWE", name)
	meta := "schema: 1\ntitle: " + name + "\ncompany: Fictional Labs\ntrack: SWE\n" + extra +
		"status_log:\n  - {status: " + status + ", at: 2026-09-20T01:00:00Z}\n"
	b.settle()
	b.write(filepath.Join(dir, "meta.yml"), meta)
	for _, path := range files {
		b.write(filepath.Join(dir, path), "text of "+path)
	}
	b.reimport()
	return b.read(name)
}

// ready is the files that make an Application's Documents Ready.
var ready = []string{"resume.md", "cover-letter.md", "out/Owner Resume Role.pdf", "out/Owner Role Cover Letter.pdf"}

func (b *moveBench) write(path, text string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

// read is the Application as it is on disk now.
func (b *moveBench) read(name string) store.Application {
	b.t.Helper()
	a, err := b.store.Rescan(filepath.Join(b.root, "jobs", "SWE", name))
	if err != nil || a == nil {
		b.t.Fatalf("%s: %v %v", name, a, err)
	}
	return *a
}

// meta is the Application's record as meta.yml text.
func (b *moveBench) meta(name string) string {
	b.t.Helper()
	text, err := b.store.ReadText(filepath.Join(b.root, "jobs", "SWE", name), "meta.yml")
	if err != nil {
		b.t.Fatal(err)
	}
	return string(text)
}

// tree is every file in the Workspace and every row of the records, to show that a
// refusal wrote nothing.
func (b *moveBench) tree() string {
	b.t.Helper()
	return b.files() + b.dump("applications", "folder") + b.dump("status_history", "application_id, seq")
}

// files is every file in the Workspace, to show that a change touched no other. The lock,
// which holds nothing, and the database's own files, which the records live in, are left out.
func (b *moveBench) files() string {
	b.t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(b.root, func(path string, d fs.DirEntry, err error) error {
		name := d.Name()
		if err == nil && (name == ".rolecall-lock" || strings.HasPrefix(name, "rolecall.sqlite")) {
			return nil
		}
		if err != nil || d.IsDir() {
			fmt.Fprintln(&out, path)
			return err
		}
		text, err := os.ReadFile(path)
		fmt.Fprintf(&out, "%s %q\n", path, text)
		return err
	})
	if err != nil {
		b.t.Fatal(err)
	}
	return out.String()
}

func (b *moveBench) exists(name, path string) bool {
	_, err := os.Stat(filepath.Join(b.root, "jobs", "SWE", name, path))
	return err == nil
}

// move makes a move that must write.
func (b *moveBench) move(a store.Application, status string) store.MoveResult {
	b.t.Helper()
	r, err := b.Move(a, status, tracker.MoveOptions{})
	if err != nil || !r.Wrote {
		b.t.Fatalf("%s to %s: %+v %v", a.Title, status, r, err)
	}
	return r
}

func (b *moveBench) wantStatus(name, status string) {
	b.t.Helper()
	if got := b.read(name).Status; got != status {
		b.t.Fatalf("%s is %s, want %s:\n%s", name, got, status, b.meta(name))
	}
}

// dump is every row of a table of records, in order, one to a line.
func (b *moveBench) dump(table, order string) string {
	b.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(b.root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query("SELECT * FROM " + table + " ORDER BY " + order)
	if err != nil {
		b.t.Fatal(err)
	}
	columns, err := rows.Columns()
	if err != nil {
		b.t.Fatal(err)
	}
	var out strings.Builder
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			b.t.Fatal(err)
		}
		fmt.Fprintf(&out, "%s %q\n", table, values)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		b.t.Fatal(err)
	}
	return out.String()
}

// failRecord lets n writes to the record of name through, then fails the rest, as a full disk
// would fail meta.yml before the Workspace kept records in SQLite. A second connection puts a
// trigger on the table, which counts the updates to that one row.
func (b *moveBench) failRecord(name string, n int) {
	b.t.Helper()
	b.sql(`CREATE TABLE IF NOT EXISTS fault(folder TEXT PRIMARY KEY, left INTEGER)`,
		`CREATE TRIGGER IF NOT EXISTS fault_update BEFORE UPDATE ON applications
			WHEN EXISTS(SELECT 1 FROM fault WHERE folder=OLD.folder)
			BEGIN
				SELECT RAISE(ABORT,'disk full') WHERE (SELECT left FROM fault WHERE folder=OLD.folder) <= 0;
				UPDATE fault SET left=left-1 WHERE folder=OLD.folder;
			END`,
		fmt.Sprintf(`INSERT OR REPLACE INTO fault VALUES('jobs/SWE/%s',%d)`, name, n))
}

// breakRecord gives the Application a Fit that is no rating, so it reads as malformed.
func (b *moveBench) breakRecord(name string) {
	b.t.Helper()
	b.sql(fmt.Sprintf(`UPDATE applications SET fit='not a rating' WHERE folder='jobs/SWE/%s'`, name))
}

// heal lets every write through again.
func (b *moveBench) heal() {
	b.t.Helper()
	b.fail = nil
	b.sql(`DROP TRIGGER IF EXISTS fault_update`, `DROP TABLE IF EXISTS fault`)
}

// sql runs statements on the database through a connection of its own.
func (b *moveBench) sql(statements ...string) {
	b.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(b.root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			b.t.Fatal(err)
		}
	}
}

// failOn makes every write to name's path fail.
func (b *moveBench) failOn(name, path string) {
	if path == "meta.yml" {
		b.failRecord(name, 0)
		return
	}
	want := filepath.Join(b.root, "jobs", "SWE", name, path)
	b.fail = func(p string) error {
		if p == want {
			return errDisk
		}
		return nil
	}
}

func TestMoveTargets(t *testing.T) {
	t.Parallel()
	log := func(statuses ...string) (out []store.StatusEntry) {
		for _, s := range statuses {
			out = append(out, store.StatusEntry{Status: s})
		}
		return out
	}
	for _, tc := range []struct {
		from string
		log  []store.StatusEntry
		// likely is the first group whole, so its end is checked too; then is what follows it.
		likely, then string
	}{
		{"Lead", nil, "Shortlisted Draft Applied", "Dismissed"}, {"Draft", nil, "Applied", "Shortlisted Lead Dismissed"},
		{"Applied", nil, "Interviewing Offer Rejected Withdrawn", "Lead"}, {"Interviewing", nil, "Offer Rejected Withdrawn", ""},
		{"Offer", nil, "Accepted Withdrawn Rejected", "Interviewing"}, {"Rejected", nil, "Interviewing Applied", ""}, {"Withdrawn", nil, "Applied Interviewing", "Lead"},
		// A Dismissed one leads with the Status it goes back to, past repeated Dismissed entries.
		{"Dismissed", log("Lead", "Draft", "Dismissed"), "Draft", "Lead"},
		{"Dismissed", log("Applied", "Dismissed", "Dismissed"), "Applied", "Lead"},
		{"Dismissed", log("Dismissed"), "Lead", "Shortlisted"},
	} {
		got, likely := tracker.MoveTargets(store.Application{Status: tc.from, StatusLog: tc.log})
		if strings.Join(got[:likely], " ") != tc.likely || !strings.HasPrefix(strings.Join(got[likely:], " "), tc.then) {
			t.Errorf("%s: %v, the first %d likely", tc.from, got, likely)
		}
		all := append([]string{tc.from}, got...)
		slices.Sort(all)
		want := slices.Sorted(slices.Values(store.Statuses))
		if !slices.Equal(all, want) {
			t.Errorf("%s: %v is not every other Status once", tc.from, got)
		}
	}
}

func TestBulkTargets(t *testing.T) {
	t.Parallel()
	draft := store.Application{Status: store.StatusDraft}
	want, _ := tracker.MoveTargets(draft)
	if got := tracker.BulkTargets([]store.Application{draft, draft}); !slices.Equal(got, want) {
		t.Errorf("all Drafts: %v, want %v", got, want)
	}
	if got := tracker.BulkTargets([]store.Application{draft, {Status: store.StatusLead}}); !slices.Equal(got, store.Statuses) {
		t.Errorf("mixed: %v, want every Status in order", got)
	}
}

// Without Force a move to Applied is refused until the Documents are Ready, and writes
// nothing; with it, or once they are, it goes through. Other moves never ask.
func TestMoveToAppliedWantsReadyDocumentsOrForce(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	for _, tc := range []struct {
		name, extra, missing string
		files                []string
	}{
		{"none", "", "Resume PDF and Cover Letter PDF not built", nil},
		{"letter", "", "Cover Letter PDF not built", []string{"out/Owner Resume Role.pdf"}},
		{"resume", "resume_only: true\n", "Resume PDF not built", nil},
	} {
		a := b.add(tc.name, store.StatusDraft, tc.extra, tc.files...)
		before := b.tree()
		_, err := b.Move(a, store.StatusApplied, tracker.MoveOptions{})
		var nr *tracker.NotReadyError
		if !errors.As(err, &nr) || nr.Missing != tc.missing {
			t.Errorf("%s: %v, want NotReadyError for %q", tc.name, err, tc.missing)
		}
		if b.tree() != before || b.UndoCount() != 0 {
			t.Errorf("%s: a refused move wrote or can be undone", tc.name)
		}
		if !tracker.NeedsForce(a, store.StatusApplied) || tracker.NeedsForce(a, store.StatusInterviewing) {
			t.Errorf("%s: only a move to Applied asks first", tc.name)
		}
	}
	if r, err := b.Move(b.read("none"), store.StatusApplied, tracker.MoveOptions{Force: true}); err != nil || !r.MadeSent {
		t.Fatalf("forced: %+v %v", r, err)
	}
	b.wantStatus("none", store.StatusApplied)
	b.move(b.add("ready", store.StatusDraft, "", ready...), store.StatusApplied)
	b.move(b.add("resume-only", store.StatusDraft, "resume_only: true\n", "out/Owner Resume Role.pdf"), store.StatusApplied)
	b.move(b.read("letter"), store.StatusInterviewing)
}

// Applied freezes sent/, with the employer's reference when given; undoing it sets that
// sent/ aside, so the next Applied freezes a fresh one.
func TestAppliedFreezesSentAndUndoSetsItAside(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	a := b.add("role", store.StatusDraft, "", ready...)
	r, err := b.Move(a, store.StatusApplied, tracker.MoveOptions{ApplicationID: "ACME-4821"})
	if err != nil || !r.Wrote || !r.MadeSent || r.KeptSent {
		t.Fatalf("%+v %v", r, err)
	}
	manifest, _ := os.ReadFile(filepath.Join(a.Folder, "sent", "manifest.yml"))
	if !b.exists("role", "sent/out/Owner Resume Role.pdf") || !strings.Contains(string(manifest), `application_id: "ACME-4821"`) ||
		!strings.Contains(string(manifest), "at: 2026-10-01T09:00:00Z") {
		t.Fatalf("sent/ is not what was sent:\n%s", manifest)
	}
	res, err := b.Undo()
	want := tracker.Undone{Folder: a.Folder, Status: store.StatusDraft, Wrote: true, SentSetAside: true}
	if err != nil || res.Bulk != 0 || !slices.Equal(res.Items, []tracker.Undone{want}) {
		t.Fatalf("undo: %+v %v", res, err)
	}
	b.wantStatus("role", store.StatusDraft)
	if b.exists("role", "sent") || !b.exists("role", "sent.undone-2026-10-01/resume.md") {
		t.Fatal("the undone sent/ was not set aside")
	}
	// The rewritten text makes the PDFs out of date, which Force moves past.
	b.write(filepath.Join(a.Folder, "resume.md"), "rewritten")
	if r, err := b.Move(b.read("role"), store.StatusApplied, tracker.MoveOptions{Force: true}); err != nil || !r.Wrote || !r.MadeSent {
		t.Fatalf("%+v %v", r, err)
	}
	if text, _ := os.ReadFile(filepath.Join(a.Folder, "sent", "resume.md")); string(text) != "rewritten" {
		t.Fatalf("the next Applied kept %q", text)
	}
}

// A sent/ from before the move that has other documents is set aside whole, and the undo puts it
// back.
func TestAnEarlierSentIsSetAsideAndComesBack(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	a := b.add("role", store.StatusRejected, "", append([]string{"sent/resume.md"}, ready...)...)
	const aside = "sent.earlier-2026-10-01"
	if r := b.move(a, store.StatusApplied); r.KeptSent || !r.MadeSent || r.SetAside != aside {
		t.Fatalf("%+v", r)
	}
	if !b.exists("role", "sent/manifest.yml") || !b.exists("role", aside+"/resume.md") || b.exists("role", aside+"/manifest.yml") {
		t.Fatal("the earlier sent/ was not set aside whole")
	}
	if res, err := b.Undo(); err != nil || !res.Items[0].SentSetAside || b.exists("role", aside) ||
		!b.exists("role", "sent/resume.md") || b.exists("role", "sent/manifest.yml") || !b.exists("role", "sent.undone-2026-10-01/manifest.yml") {
		t.Fatalf("undo did not put the earlier sent/ back: %+v %v", res, err)
	}
}

// A sent/ that cannot be made moves nothing.
func TestAFailedFreezeMovesNothing(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	a := b.add("role", store.StatusDraft, "", ready...)
	before := b.tree()
	b.failOn("role", "sent")
	if _, err := b.Move(a, store.StatusApplied, tracker.MoveOptions{}); !diskFull(err) || b.tree() != before || b.UndoCount() != 0 {
		t.Fatalf("a failed freeze moved or can be undone: %v", err)
	}
}

func TestDismissTakesOnlyUnsentStages(t *testing.T) {
	t.Parallel()
	for _, status := range store.Statuses {
		b := newMoveBench(t)
		a := b.add("role", status, "")
		before := b.tree()
		r, err := b.Dismiss(a)
		if status == store.StatusLead || status == store.StatusShortlisted || status == store.StatusDraft {
			if err != nil || !r.Wrote {
				t.Errorf("%s: %+v %v", status, r, err)
			}
			b.wantStatus("role", store.StatusDismissed)
			continue
		}
		if !errors.Is(err, tracker.ErrNotDismissable) || b.tree() != before || b.UndoCount() != 0 {
			t.Errorf("%s was dismissed: %v", status, err)
		}
	}
}

// A move to where the Application already is writes nothing and leaves nothing to undo; a
// malformed file is refused as the store refuses it.
func TestMovesThatWriteNothing(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	a := b.add("role", store.StatusLead, "")
	malformed := b.add("malformed", store.StatusLead, "")
	b.breakRecord("malformed")
	before := b.tree()
	if r, err := b.Move(a, store.StatusLead, tracker.MoveOptions{}); err != nil || r.Wrote {
		t.Fatalf("%+v %v", r, err)
	}
	var pe *store.ParseError
	if _, err := b.Move(malformed, store.StatusApplied, tracker.MoveOptions{}); !errors.As(err, &pe) {
		t.Fatalf("malformed: %v", err)
	}
	if b.tree() != before || b.UndoCount() != 0 {
		t.Fatal("a move that wrote nothing changed a file or can be undone")
	}
	if _, err := b.Undo(); !errors.Is(err, tracker.ErrNothingToUndo) {
		t.Fatalf("empty undo: %v", err)
	}
}

// A close reason is recorded for each Application a move closed, stopping at a failure;
// undoing the move takes it away.
func TestCloseReasonFollowsTheMove(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	one, two := b.add("one", store.StatusApplied, ""), b.add("two", store.StatusApplied, "")
	apps := []store.Application{one, two}
	if _, err := b.MoveBulk(apps, store.StatusRejected, false); err != nil {
		t.Fatal(err)
	}
	b.failOn("two", "meta.yml")
	if written, err := b.SetCloseReason(apps, "salary"); !diskFull(err) || !slices.Equal(written, []string{one.Folder}) {
		t.Fatalf("partial: %v %v", written, err)
	}
	b.heal()
	if written, err := b.SetCloseReason(apps, "role-closed"); err != nil || len(written) != 2 {
		t.Fatalf("%v %v", written, err)
	}
	if b.read("one").CloseReason != "role-closed" || b.read("two").CloseReason != "role-closed" || b.UndoCount() != 1 {
		t.Fatal("the reason was not recorded, or is an undo of its own")
	}
	if _, err := b.Undo(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.meta("one")+b.meta("two"), "close_reason") {
		t.Fatal("the undone move left its close reason")
	}
}

// What leaving a Status removes, the undo puts back: a reopen's close reason, and the
// Search rule a restore overruled.
func TestUndoPutsBackWhatTheMoveRemoved(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.move(b.add("ended", store.StatusWithdrawn, "close_reason: salary\n"), store.StatusInterviewing)
	if a := b.read("ended"); a.CloseReason != "" {
		t.Fatalf("a reopened Application kept %q", a.CloseReason)
	}
	res, err := b.Undo()
	if err != nil || !res.Items[0].CloseReasonRestored || b.read("ended").CloseReason != "salary" {
		t.Fatalf("%+v %v\n%s", res, err, b.meta("ended"))
	}

	b.move(b.read("filtered-expired"), store.StatusLead)
	if a := b.read("filtered-expired"); !a.FilterOverruled {
		t.Fatal("the restore did not overrule the rule")
	}
	res, err = b.Undo()
	a := b.read("filtered-expired")
	if err != nil || !res.Items[0].FilterRestored || !a.Filtered() || a.FilterReason != "expired" || !strings.HasPrefix(a.FilterNote, "posted 2026-08-01") {
		t.Fatalf("%+v %v\n%s", res, err, b.meta("filtered-expired"))
	}
}

func TestRecordFollowUp(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	// Late on the 1st in UTC is the 2nd for this Owner, and the Owner's day is what counts.
	b.now = time.Date(2026, time.October, 1, 22, 0, 0, 0, time.UTC).In(time.FixedZone("AEST", 10*60*60))
	for _, status := range store.Statuses {
		a := b.add("role", status, "followed_up: 2026-09-25\n")
		recorded, err := b.RecordFollowUp(a)
		if status != store.StatusApplied && status != store.StatusInterviewing {
			if recorded || !errors.Is(err, tracker.ErrNoFollowUp) || b.read("role").FollowedUp != "2026-09-25" {
				t.Errorf("%s took a follow-up: %v", status, err)
			}
			continue
		}
		if err != nil || !recorded || b.read("role").FollowedUp != "2026-10-02" || b.read("role").Status != status {
			t.Fatalf("%s: %v %v\n%s", status, recorded, err, b.meta("role"))
		}
		count := b.UndoCount()
		if again, err := b.RecordFollowUp(b.read("role")); again || err != nil || b.UndoCount() != count {
			t.Fatalf("a second the same day: %v %v", again, err)
		}
		res, err := b.Undo()
		if err != nil || !res.Items[0].FollowUp || b.read("role").FollowedUp != "2026-09-25" {
			t.Fatalf("undo: %+v %v\n%s", res, err, b.meta("role"))
		}
	}
	first := b.add("first", store.StatusApplied, "")
	before := b.meta("first")
	if _, err := b.RecordFollowUp(first); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Undo(); err != nil || b.meta("first") != before {
		t.Fatalf("undoing the first follow-up left the key: %v\n%s", err, b.meta("first"))
	}
}

// Undo takes the newest first, and one whose file another writer moved on is dropped
// without a write, so the next undo reaches the one before it.
func TestUndoAfterTheFileChangedOnDisk(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	one, two := b.add("one", store.StatusLead, ""), b.add("two", store.StatusLead, "")
	b.move(one, store.StatusDraft)
	b.move(two, store.StatusDraft)
	if _, err := b.store.AppendStatus(b.read("two").Folder, store.StatusInterviewing, b.now); err != nil {
		t.Fatal(err)
	}
	before := b.tree()
	res, err := b.Undo()
	if err != nil || !res.Items[0].Changed || res.Items[0].Wrote || b.tree() != before {
		t.Fatalf("undo overwrote another writer: %+v %v\n%s", res, err, b.meta("two"))
	}
	if res, err := b.Undo(); err != nil || !res.Items[0].Wrote {
		t.Fatalf("%+v %v", res, err)
	}
	b.wantStatus("one", store.StatusLead)
	// Another key changing is no move: the undo goes through and keeps it.
	b.move(b.read("one"), store.StatusDraft)
	if err := b.store.Patch(b.read("one").Folder, map[string]string{"fit": store.FitGood}); err != nil {
		t.Fatal(err)
	}
	if res, err := b.Undo(); err != nil || !res.Items[0].Wrote || b.read("one").Fit != store.FitGood {
		t.Fatalf("%+v %v\n%s", res, err, b.meta("one"))
	}
	b.wantStatus("one", store.StatusLead)
}

// An undo that cannot write keeps its entry, so it can be tried again.
func TestUndoThatFails(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.move(b.add("role", store.StatusDraft, "", ready...), store.StatusApplied)
	b.failOn("role", "meta.yml")
	if res, err := b.Undo(); !diskFull(err) || res.Items[0].Wrote || b.UndoCount() != 1 {
		t.Fatalf("%+v %v, %d left", res, err, b.UndoCount())
	}
	b.wantStatus("role", store.StatusApplied)
}

// An undo works either side of the 15-minute window. Up to it the move and its undo cancel
// out, so the Application reads as never moved; past it they are two changes.
func TestUndoEitherSideOfTheWindow(t *testing.T) {
	t.Parallel()
	if reporting.UndoWindow != 15*time.Minute {
		t.Fatalf("UndoWindow is %v; SCHEMA.md says 15 minutes", reporting.UndoWindow)
	}
	for _, tc := range []struct {
		after   time.Duration
		changed string
	}{
		{0, "2026-09-20T01:00:00Z"},
		{15 * time.Minute, "2026-09-20T01:00:00Z"},
		{15*time.Minute + time.Second, "2026-10-01T09:15:01Z"},
	} {
		b := newMoveBench(t)
		b.move(b.add("role", store.StatusApplied, ""), store.StatusInterviewing)
		b.now = b.now.Add(tc.after)
		if res, err := b.Undo(); err != nil || !res.Items[0].Wrote {
			t.Fatalf("after %v: %+v %v", tc.after, res, err)
		}
		a := b.read("role")
		if a.Status != store.StatusApplied || len(a.StatusLog) != 3 {
			t.Fatalf("after %v: the undo is not appended:\n%s", tc.after, b.meta("role"))
		}
		if got := schedule.LastChange(a); got == nil || got.At != tc.changed {
			t.Errorf("after %v: last change %+v, want %s", tc.after, got, tc.changed)
		}
	}
}

func TestPlanBulk(t *testing.T) {
	t.Parallel()
	a := func(status, docs string) store.Application {
		return store.Application{Status: status, Documents: docs}
	}
	marked := []store.Application{a("Lead", ""), a("Draft", store.DocsReady), a("Applied", store.DocsReady), a("Offer", ""),
		{Status: "Lead", Malformed: errDisk}}
	for _, tc := range []struct {
		status                  string
		apps, skipped, notReady int
	}{
		{store.StatusDismissed, 2, 3, 0}, // only the Lead and the Draft
		{store.StatusApplied, 3, 2, 2},
		{store.StatusRejected, 2, 3, 0},
		{store.StatusLead, 3, 2, 0},
	} {
		p := tracker.PlanBulk(marked, tc.status)
		if len(p.Apps) != tc.apps || p.Skipped != tc.skipped || p.NotReady != tc.notReady {
			t.Errorf("%s: %d move, %d skipped, %d not Ready; want %+v", tc.status, len(p.Apps), p.Skipped, p.NotReady, tc)
		}
	}
}

// A bulk move applies the plan itself, so a caller cannot skip its rules, and is one undo.
func TestMoveBulkKeepsTheRulesAndIsOneUndo(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	apps := []store.Application{b.add("lead", store.StatusLead, ""), b.add("sent", store.StatusApplied, ""), b.add("draft", store.StatusDraft, "", ready...)}
	before := b.tree()
	var nr *tracker.NotReadyError
	if moved, err := b.MoveBulk(apps, store.StatusApplied, false); !errors.As(err, &nr) || len(moved) != 0 || b.tree() != before || b.UndoCount() != 0 {
		t.Fatalf("not Ready ones moved unasked: %v %v", moved, err)
	}
	moved, err := b.MoveBulk(apps, store.StatusDismissed, false)
	if err != nil || len(moved) != 2 || moved[0].App.Title != "lead" || !moved[1].Wrote || b.UndoCount() != 1 {
		t.Fatalf("%+v %v, %d undos", moved, err, b.UndoCount())
	}
	b.wantStatus("sent", store.StatusApplied)
	res, err := b.Undo()
	if err != nil || res.Bulk != 2 || len(res.Items) != 2 || res.Items[0].Folder != apps[2].Folder || b.UndoCount() != 0 {
		t.Fatalf("%+v %v, %d undos", res, err, b.UndoCount())
	}
	b.wantStatus("lead", store.StatusLead)
	b.wantStatus("draft", store.StatusDraft)

	if moved, err := b.MoveBulk(apps, store.StatusApplied, true); err != nil || len(moved) != 2 || !moved[0].MadeSent || !b.exists("lead", "sent") {
		t.Fatalf("forced: %+v %v", moved, err)
	}
}

// A bulk move stops at the first failure. What moved stays moved, as one undo, and one
// another writer already moved is reached but is not part of it.
func TestMoveBulkStopsAtTheFirstFailure(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	var apps []store.Application
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		apps = append(apps, b.add(name, store.StatusLead, ""))
	}
	if _, err := b.store.AppendStatus(apps[1].Folder, store.StatusDraft, b.now); err != nil {
		t.Fatal(err)
	}
	b.failOn("d", "meta.yml")
	moved, err := b.MoveBulk(apps, store.StatusDraft, false)
	if !diskFull(err) || len(moved) != 3 || !moved[1].Changed || moved[1].Wrote || !moved[2].Wrote || b.UndoCount() != 1 {
		t.Fatalf("%+v %v, %d undos", moved, err, b.UndoCount())
	}
	b.wantStatus("d", store.StatusLead)
	b.wantStatus("e", store.StatusLead)
	b.heal()
	if res, err := b.Undo(); err != nil || res.Bulk != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	for name, status := range map[string]string{"a": store.StatusLead, "b": store.StatusDraft, "c": store.StatusLead} {
		b.wantStatus(name, status)
	}
}

// Undoing a bulk move passes over one that changed since. It stops at a failure, and what
// is left can be undone one at a time.
func TestUndoOfABulkMoveInPart(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	var apps []store.Application
	for _, name := range []string{"a", "b", "c", "d"} {
		apps = append(apps, b.add(name, store.StatusLead, ""))
	}
	if _, err := b.MoveBulk(apps, store.StatusDraft, false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.AppendStatus(apps[3].Folder, store.StatusInterviewing, b.now); err != nil {
		t.Fatal(err)
	}
	b.failOn("b", "meta.yml")
	res, err := b.Undo()
	if !diskFull(err) || res.Bulk != 4 || len(res.Items) != 3 || !res.Items[0].Changed || !res.Items[1].Wrote || res.Items[2].Wrote || b.UndoCount() != 2 {
		t.Fatalf("%+v %v, %d left", res, err, b.UndoCount())
	}
	for name, status := range map[string]string{"a": store.StatusDraft, "b": store.StatusDraft, "c": store.StatusLead, "d": store.StatusInterviewing} {
		b.wantStatus(name, status)
	}
	b.heal()
	for _, name := range []string{"b", "a"} {
		if res, err := b.Undo(); err != nil || res.Bulk != 0 || !res.Items[0].Wrote {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
		b.wantStatus(name, store.StatusLead)
	}
}

// Many requests at once, as the Desktop app makes them: every move is written once, and the
// undos, as concurrent, put every Application back where it was. Run it with -race.
func TestSessionIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	const each = 8
	var leads, sent []store.Application
	for i := range each {
		leads = append(leads, b.add(fmt.Sprintf("lead-%d", i), store.StatusLead, ""))
		sent = append(sent, b.add(fmt.Sprintf("sent-%d", i), store.StatusApplied, ""))
	}
	together := func(n int, f func(i int) error) {
		t.Helper()
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Go(func() { errs[i] = f(i) })
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
	}
	// refused counts, for each Application, the requests turned away as made from a stale read.
	var mu sync.Mutex
	refused := map[string]int{}
	together(4*each, func(i int) (err error) {
		var a store.Application
		switch i % 4 {
		case 0, 1: // each Lead twice, as a double click does
			a = leads[i/4]
			_, err = b.Move(a, store.StatusDraft, tracker.MoveOptions{})
		case 2:
			a = sent[i/4]
			_, err = b.RecordFollowUp(a)
		case 3:
			if i/4 == 0 {
				_, err = b.MoveBulk(sent, store.StatusInterviewing, false)
			}
			b.UndoCount()
		}
		var changed *tracker.ChangedError
		if errors.As(err, &changed) {
			mu.Lock()
			defer mu.Unlock()
			refused[a.Title]++
			return nil
		}
		return err
	})
	for _, a := range leads {
		if now := b.read(a.Title); now.Status != store.StatusDraft || len(now.StatusLog) != 2 || refused[a.Title] != 1 {
			t.Fatalf("a double move was written twice or lost:\n%s", b.meta(a.Title))
		}
	}
	undos := each + 1 // the Leads and the bulk move, then each follow-up made before that move
	for _, a := range sent {
		undos += 1 - refused[a.Title]
	}
	if got := b.UndoCount(); got != undos {
		t.Fatalf("%d undos, want %d", got, undos)
	}
	together(undos, func(int) error { _, err := b.Undo(); return err })
	for _, a := range leads {
		b.wantStatus(a.Title, store.StatusLead)
	}
	for _, a := range sent {
		if now := b.read(a.Title); now.Status != store.StatusApplied || now.FollowedUp != "" || len(now.StatusLog) != 3 {
			t.Fatalf("not undone once:\n%s", b.meta(a.Title))
		}
	}
	if b.UndoCount() != 0 {
		t.Fatal("undos left")
	}
}
