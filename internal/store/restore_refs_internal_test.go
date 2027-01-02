package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// application are the statements that record an Application in folder on track.
func application(track, folder string) []string {
	return []string{
		fmt.Sprintf("INSERT OR IGNORE INTO tracks(name,position) VALUES('%s',(SELECT count(*) FROM tracks))", track),
		fmt.Sprintf("INSERT INTO applications(folder,track_id,title,company) SELECT '%s',id,'Engineer','Acme' FROM tracks WHERE name='%s'", folder, track),
		fmt.Sprintf("INSERT INTO status_history SELECT id,1,'Lead','2026-01-01',0,NULL FROM applications WHERE folder='%s'", folder),
	}
}

func sentFile(folder, name, text string) string {
	return fmt.Sprintf("INSERT INTO application_sent_files SELECT id,'%s/%s',X'%x' FROM applications WHERE folder='%s'",
		folder, name, sha256.Sum256([]byte(text)), folder)
}

func renameList(t *testing.T, report RestoreReport) string {
	t.Helper()
	if report.RenamedList == "" || !strings.Contains(report.Note(), report.RenamedList) {
		t.Fatalf("the note %q names no list", report.Note())
	}
	b, err := os.ReadFile(report.RenamedList)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func restored(t *testing.T, backup string) (string, RestoreReport) {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "restored")
	report, err := RestoreBackupReport(backup, dest)
	if err != nil {
		t.Fatal(err)
	}
	return dest, report
}

func holds(t *testing.T, root string, want map[string]string) {
	t.Helper()
	for name, text := range want {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || string(got) != text {
			t.Errorf("%s = %q, %v; want %q", name, got, err, text)
		}
	}
}

func refused(t *testing.T, backup string) error {
	t.Helper()
	parent := t.TempDir()
	_, err := RestoreBackupReport(backup, filepath.Join(parent, "restored"))
	if !errors.Is(err, ErrRecordedName) {
		t.Errorf("err = %v, want ErrRecordedName", err)
	}
	if left, _ := os.ReadDir(parent); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	return err
}

// keepsBothCases asks the disk whether it holds two names that differ only in letter case.
// Linux does; a Mac or Windows disk usually does not.
func keepsBothCases(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := os.Lstat(filepath.Join(dir, "A"))
	return errors.Is(err, os.ErrNotExist)
}

func needsCaseSensitiveDisk(t *testing.T) {
	t.Helper()
	if !keepsBothCases(t) {
		t.Skip("this disk cannot hold two names that differ only in letter case")
	}
}

const acme = "jobs/SWE/acme-2026-01-01"

func TestRestoreKeepsTheFilesRolecallReads(t *testing.T) {
	needsCaseSensitiveDisk(t)
	asWindows(t)
	sum := sha256.Sum256([]byte("current"))
	backup := linuxBackup(t, map[string]string{
		acme + "/resume.md": "current", acme + "/Resume.md": "old",
		acme + "/Cover-Letter.md": "not read", acme + "/JD.md": "not read either",
		fmt.Sprintf(".versions/1/%x", sum): "current",
		"resume-sources/resume-1.pdf":      "imported", "resume-sources/Resume-1.pdf": "other",
	}, append(application("SWE", acme),
		fmt.Sprintf("INSERT INTO document_versions(application_id,name,digest,actor,reason,recorded,pending) VALUES(1,'resume.md',X'%x','Owner','x','2026-01-01',0)", sum),
		"INSERT INTO resume_sources(name,path) VALUES('CV.pdf','resume-1.pdf')")...)
	dest, _ := restored(t, backup)
	holds(t, dest, map[string]string{
		acme + "/resume.md": "current", acme + "/Resume-2.md": "old",
		acme + "/Cover-Letter-2.md": "not read", acme + "/JD-2.md": "not read either",
		"resume-sources/resume-1.pdf": "imported", "resume-sources/Resume-1-2.pdf": "other",
	})
	if _, err := os.Lstat(filepath.Join(dest, acme, "cover-letter.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a cover letter appeared: %v", err)
	}
}

func TestRestorePublishesNothingWhenARecordWouldLeadElsewhere(t *testing.T) {
	asWindows(t)
	manifest := "schema: 1\nfiles:\n  - {path: \"a:b.md\", bytes: 1}\n"
	refused(t, linuxBackup(t, map[string]string{
		acme + "/sent/manifest.yml": manifest, acme + "/sent/a:b.md": "x",
	}, application("SWE", acme)...))
	refused(t, linuxBackup(t, map[string]string{acme + "/sent/a?.md": "x"},
		append(application("SWE", acme), sentFile(acme, "sent/a?.md", "x"))...))
	if !keepsBothCases(t) {
		return
	}
	refused(t, linuxBackup(t, map[string]string{acme + "/sent/A.md": "upper", acme + "/sent/a.md": "lower"},
		append(application("SWE", acme), sentFile(acme, "sent/A.md", "upper"), sentFile(acme, "sent/a.md", "lower"))...))
}

func TestRestoreGivesATrackASafeFolder(t *testing.T) {
	asWindows(t)
	const folder = "jobs/Go: Backend/acme-2026-01-01"
	backup := linuxBackup(t, map[string]string{
		folder + "/jd.md": "ad", folder + "/sent/resume.md": "sent",
	}, append(application("Go: Backend", folder), sentFile(folder, "sent/resume.md", "sent"),
		"INSERT INTO tracks(name,position) VALUES('Sr.',8),('con',9)")...)
	dest, report := restored(t, backup)
	safe := "jobs/" + TrackFolder("Go: Backend")
	holds(t, dest, map[string]string{safe + "/acme-2026-01-01/jd.md": "ad"})
	if !strings.Contains(renameList(t, report), `"jobs/Go: Backend" as "`+safe+`"`) {
		t.Errorf("the list does not name the Track's folder")
	}
	s, err := OpenWorkspace(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	apps, err := s.Scan()
	if err != nil || len(apps) != 1 || apps[0].Malformed != nil || apps[0].Track != "Go: Backend" {
		t.Fatalf("Applications = %+v, %v", apps, err)
	}
	f, _, err := s.OpenKept(apps[0].Folder, "sent/resume.md")
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	for _, track := range []string{"Go: Backend", "Sr.", "con"} {
		made, err := s.ImportApplication(CreateFields{Title: "Tester", Company: "Fern", Track: track}, "Lead", time.Time{}, "", time.Now())
		if err != nil {
			t.Fatalf("%s: %v", track, err)
		}
		if got, want := filepath.Base(filepath.Dir(made)), TrackFolder(track); got != want {
			t.Errorf("%s: a new Application is in %s, want %s", track, got, want)
		}
	}
}

// Folders that a change of letter case left in WSL are one folder on Windows.
func TestRestoreKeepsTrackFoldersThatDifferOnlyByCase(t *testing.T) {
	needsCaseSensitiveDisk(t)
	asWindows(t)
	const upper, lower = "jobs/Go/a-2026-01-01", "jobs/go/a-2026-01-01"
	backup := linuxBackup(t, map[string]string{upper + "/jd.md": "upper", lower + "/jd.md": "lower"},
		append(application("Go", upper), application("Go", lower)...)...)
	dest, _ := restored(t, backup)
	holds(t, dest, map[string]string{upper + "/jd.md": "upper", "jobs/go-2/a-2026-01-01/jd.md": "lower"})
	s, err := OpenWorkspace(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	apps, err := s.Scan()
	if err != nil || len(apps) != 2 || apps[0].Malformed != nil || apps[1].Malformed != nil {
		t.Fatalf("Applications = %+v, %v", apps, err)
	}
}

func TestTrackFolder(t *testing.T) {
	asWindows(t)
	for _, safe := range []string{"SWE", "Data & AI", "Go_ Backend", "R.NET"} {
		if got := TrackFolder(safe); got != safe {
			t.Errorf("TrackFolder(%q) = %q", safe, got)
		}
	}
	a, b := TrackFolder("a:b"), TrackFolder("a?b")
	if a == b || !windowsHolds(a) || !windowsHolds(b) || !windowsHolds(TrackFolder("CON")) {
		t.Errorf("%q, %q", a, b)
	}
	windowsNames = false
	if got := TrackFolder("a:b"); got != "a:b" {
		t.Errorf("elsewhere TrackFolder = %q", got)
	}
}

func TestRestoreDecidesEachNameOfABackupWithoutAList(t *testing.T) {
	asWindows(t)
	backup := linuxBackup(t, map[string]string{
		`profile/a\b.md`: "backslash", "profile/c:d.md": "colon", "profile/e\uf03af.md": "literal",
	})
	dest, report := restored(t, backup)
	holds(t, dest, map[string]string{"profile/a_b.md": "backslash", "profile/c_d.md": "colon", "profile/e\uf03af.md": "literal"})
	if len(report.Renamed) != 2 {
		t.Errorf("renamed %v", report.Renamed)
	}
}

func TestEveryRenameCanBeSeen(t *testing.T) {
	asWindows(t)
	odd := map[string]string{"profile/bell\a.md": "bell"}
	for i := range 30 {
		odd[fmt.Sprintf("profile/n:%02d.md", i)] = "x"
	}
	backup := linuxBackup(t, odd)
	dest := filepath.Join(t.TempDir(), "restored")
	// A file already there is not written over.
	if err := os.WriteFile(dest+"-renamed-files.txt", []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := RestoreBackupReport(backup, dest)
	if err != nil {
		t.Fatal(err)
	}
	listed := renameList(t, report)
	for name := range odd {
		if !strings.Contains(listed, fmt.Sprintf("%q as ", name)) {
			t.Errorf("%q is not listed", name)
		}
	}
	if !strings.Contains(report.Note(), "31 ") || len(report.Note()) > 600 {
		t.Errorf("note = %q", report.Note())
	}
	if filepath.Dir(report.RenamedList) != filepath.Dir(dest) {
		t.Errorf("the list is at %s", report.RenamedList)
	}
	holds(t, filepath.Dir(dest), map[string]string{"restored-renamed-files.txt": "mine"})
}

// newFileKeeper stands in for Windows's access lists on a disk that cannot limit who reads it.
type newFileKeeper struct{ private.Keeper }

func (newFileKeeper) NewFile(path string) (*os.File, error, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	return f, private.ErrNoPermissions, err
}

// The list is beside the Workspace, so it is made private itself and says when it could not be.
//
// It does not run in parallel: private.Windows is a value every test reads.
func TestTheListOfRenamesIsMadePrivate(t *testing.T) {
	defer func(was private.Keeper) { private.Windows = was }(private.Windows)
	private.Windows = newFileKeeper{}
	at, exposed, err := writeRenamedList(filepath.Join(t.TempDir(), "restored"), []Renamed{{Path: "a:b", As: "a-b"}})
	if err != nil || !errors.Is(exposed, private.ErrNoPermissions) {
		t.Fatalf("exposed = %v, %v", exposed, err)
	}
	if data, err := os.ReadFile(at); err != nil || !strings.Contains(string(data), `"a:b" as "a-b"`) {
		t.Fatalf("list = %q, %v", data, err)
	}
}

// firstBackup is the backup with a list that the first open of a folder saves, after add.
func firstBackup(t *testing.T, add func(root string)) string {
	t.Helper()
	_, backup := firstOpened(t, add)
	return backup
}

// firstOpened is a folder after its first open, and the backup that saved of it before.
func firstOpened(t *testing.T, add func(root string)) (string, string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("made with names and links as Linux has them")
	}
	root := filepath.Join(t.TempDir(), "ws")
	write := func(name, text string) {
		at := filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o700), os.WriteFile(at, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	write("workspace.json", `{"tracks":["SWE"]}`)
	write(acme+"/meta.yml", "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-01-01}\n")
	add(root)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	backup := s.FirstOpenBackup().Backup
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return root, backup
}

func TestRestoreReadsOnlyInsideTheBackup(t *testing.T) {
	t.Parallel()
	for _, held := range []string{"held", "empty"} {
		backup := firstBackup(t, func(root string) {
			at := filepath.Join(root, "profile", "sub")
			if err := os.MkdirAll(at, 0o700); err != nil {
				t.Fatal(err)
			}
			if held == "held" {
				if err := os.WriteFile(filepath.Join(at, "a.md"), []byte("inside"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		})
		outside := filepath.Join(t.TempDir(), "outside")
		sub := filepath.Join(backup, "profile", "sub")
		if err := errors.Join(os.Rename(sub, outside), os.Symlink(outside, sub)); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(t.TempDir(), "restored")
		if _, err := RestoreBackupReport(backup, dest); err == nil || !strings.Contains(err.Error(), "profile/sub") {
			t.Errorf("%s: %v", held, err)
		}
		if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: published", held)
		}
	}
}

func TestRestoreLeadsLinksToWhatWasRenamed(t *testing.T) {
	backup := firstBackup(t, func(root string) {
		notes := filepath.Join(root, "notes") // the Owner's own folder
		if err := errors.Join(
			os.MkdirAll(filepath.Join(notes, "x:y"), 0o700),
			os.WriteFile(filepath.Join(notes, "a:b"), []byte("colon"), 0o600),
			os.WriteFile(filepath.Join(notes, "x:y", "c.md"), []byte("inner"), 0o600),
			os.Symlink("a:b", filepath.Join(notes, "link")),
			os.Symlink("x:y", filepath.Join(notes, "dir")),
			os.Symlink("dir/c.md", filepath.Join(notes, "chain")),
			os.Symlink("../notes/x:y/c.md", filepath.Join(notes, "deep")),
		); err != nil {
			t.Fatal(err)
		}
	})
	// As WSL writes these names on a Windows disk.
	for _, name := range []string{"a:b", "x:y"} {
		moved := strings.ReplaceAll(name, ":", "\uf03a")
		if err := os.Rename(filepath.Join(backup, "notes", name), filepath.Join(backup, "notes", moved)); err != nil {
			t.Fatal(err)
		}
	}
	asWindows(t)
	dest, report := restored(t, backup)
	holds(t, dest, map[string]string{"notes/link": "colon", "notes/deep": "inner", "notes/chain": "inner"})
	if !strings.Contains(renameList(t, report), `"notes/a:b" as "notes/a_b"`) {
		t.Error("the rename is not listed")
	}
}

// A Mac disk keeps every name Linux does but one of two that differ only in letter case.
func TestRestoreToADiskThatFoldsCase(t *testing.T) {
	needsCaseSensitiveDisk(t)
	was := diskFoldsCase
	t.Cleanup(func() { diskFoldsCase = was })
	diskFoldsCase = func(string) (bool, error) { return true, nil }
	backup := linuxBackup(t, map[string]string{
		"profile/Case.md": "upper", "profile/case.md": "lower", "profile/a:b.md": "colon", "profile/CON": "device",
	})
	dest, report := restored(t, backup)
	holds(t, dest, map[string]string{"profile/Case.md": "upper", "profile/case-2.md": "lower", "profile/a:b.md": "colon", "profile/CON": "device"})
	if listed := renameList(t, report); len(report.Renamed) != 1 || !strings.Contains(listed, `"profile/case.md" as "profile/case-2.md"`) {
		t.Errorf("renamed %v", report.Renamed)
	}
}

func TestRestoreNamesAFileLostInCopying(t *testing.T) {
	t.Parallel()
	needsCaseSensitiveDisk(t)
	root := filepath.Join(t.TempDir(), "ws")
	if err := InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"Case.md": "upper", "case.md": "lower"} {
		if err := os.WriteFile(filepath.Join(root, "profile", name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(t.TempDir(), "backup")
	if err := errors.Join(s.Backup(saved), s.Close()); err != nil {
		t.Fatal(err)
	}
	first := firstBackup(t, func(root string) {
		for _, name := range []string{"Case.md", "case.md"} {
			at := filepath.Join(root, "profile", name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o700), os.WriteFile(at, []byte(name), 0o600)); err != nil {
				t.Fatal(err)
			}
		}
	})
	for kind, backup := range map[string]string{"Save backup": saved, "first open": first} {
		if err := os.Remove(filepath.Join(backup, "profile", "case.md")); err != nil {
			t.Fatal(err)
		}
		_, err := RestoreBackupReport(backup, filepath.Join(t.TempDir(), "restored"))
		for _, part := range []string{"damaged or incomplete", "profile/case.md", "profile/Case.md", "letter case"} {
			if err == nil || !strings.Contains(err.Error(), part) {
				t.Errorf("%s: %v does not say %q", kind, err, part)
			}
		}
	}
}

// onWindowsAndMac runs test with each system's naming.
func onWindowsAndMac(t *testing.T, test func(t *testing.T)) {
	t.Helper()
	needsCaseSensitiveDisk(t)
	t.Run("Windows", func(t *testing.T) {
		asWindows(t)
		test(t)
	})
	t.Run("Mac", func(t *testing.T) {
		was := diskFoldsCase
		t.Cleanup(func() { diskFoldsCase = was })
		diskFoldsCase = func(string) (bool, error) { return true, nil }
		test(t)
	})
}

// refusedNaming is refused, and checks that the Owner is told which files and what to do.
func refusedNaming(t *testing.T, backup string, names ...string) {
	t.Helper()
	err := refused(t, backup)
	for _, want := range append(names, "original Workspace", "save another backup") {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v does not say %q", err, want)
		}
	}
}

// A CV must keep the PDF it had.
func TestRestoreNeverRenamesACV(t *testing.T) {
	onWindowsAndMac(t, func(t *testing.T) {
		refusedNaming(t, linuxBackup(t, map[string]string{
			"cv/Go.md": "upper", "cv/go.md": "lower", "cv/out/go/new.pdf": "new", "cv/out/go-2/old.pdf": "old",
		}), "cv/Go.md", "cv/go.md")
	})
}

func TestRestoreRefusesTwoUsedFilesThatCollide(t *testing.T) {
	onWindowsAndMac(t, func(t *testing.T) {
		for _, pair := range [][2]string{
			{acme + "/out/Resume.pdf", acme + "/out/resume.pdf"},
			{acme + "/attached/resume/Mine.pdf", acme + "/attached/resume/mine.pdf"},
			{"cv/attached/Mine.pdf", "cv/attached/mine.pdf"},
			{"jobs/manual-sweeps/A.json", "jobs/manual-sweeps/a.json"},
		} {
			refusedNaming(t, linuxBackup(t, map[string]string{pair[0]: "one", pair[1]: "two"},
				application("SWE", acme)...), pair[0], pair[1])
		}
	})
}

// A name Windows cannot hold is not changed when Rolecall reads it, nor is a file Rolecall
// does not read renamed into one it would.
func TestRestoreNeverChangesWhatIsRead(t *testing.T) {
	asWindows(t)
	refusedNaming(t, linuxBackup(t, map[string]string{"cv/a:b.md": "cv"}), "cv/a:b.md")
	refusedNaming(t, linuxBackup(t, map[string]string{"jobs/manual-sweeps/a:b.json": "{}"}), "jobs/manual-sweeps/a:b.json")
	refusedNaming(t, linuxBackup(t, map[string]string{"cv/attached/a:b.pdf": "not attached"}), "cv/attached/a:b.pdf")
}

// The one walk over every kind of path Rolecall uses, each beside a copy it does not use.
func TestRestoreKeepsEveryUsedPathBesideAnUnusedCopy(t *testing.T) {
	// A snapshot is named for what it holds.
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("snapshot")))
	snapshot := ".versions/1/" + digest
	pairs := map[string]string{ // used: unused
		acme + "/jd.md": acme + "/JD.md", acme + "/fit.md": acme + "/Fit.md", acme + "/gaps.md": acme + "/Gaps.md",
		acme + "/resume.md": acme + "/Resume.md", acme + "/cover-letter.md": acme + "/Cover-Letter.md",
		acme + "/follow-up.md": acme + "/Follow-Up.md", acme + "/prep.md": acme + "/Prep.md",
		acme + "/answers.md": acme + "/Answers.md", acme + "/notes.md": acme + "/Notes.md", acme + "/meta.yml": acme + "/Meta.yml",
		acme + "/out/Resume.pdf": acme + "/out/Resume.PDF", acme + "/out/Cover Letter.pdf": acme + "/out/Cover Letter.PDF",
		acme + "/out/other.pdf": acme + "/Out/other.pdf", acme + "/.previous/resume.md": acme + "/.previous/Resume.md",
		acme + "/sent/manifest.yml": acme + "/sent/Manifest.yml", acme + "/sent/resume.md": acme + "/Sent/resume.md",
		acme + "/sent/out/Resume.pdf": acme + "/sent/Out/Resume.pdf", acme + "/attached/resume/a.pdf": acme + "/Attached/resume/a.pdf",
		acme + "/sent/attached/resume/a.pdf": acme + "/sent/Attached/resume/a.pdf",
		"cv/go.md":                           "cv/go.MD", "cv/out/go/built.pdf": "cv/out/GO/built.pdf", "cv/attached/a.pdf": "cv/Attached/a.pdf",
		"profile/master-profile.md": "profile/Master-Profile.md", "profile/projects.md": "profile/Projects.md",
		"profile/writing-preferences.md": "profile/Writing-Preferences.md", "profile/phrasing-bank.md": "profile/Phrasing-Bank.md",
		"profile/form-answers.yml": "profile/Form-Answers.yml",
		// brand.typ at the root has no copy: a backup holds no Brand.typ there.
		"templates/brand.typ": "templates/Brand.typ", "templates/resume.typ": "templates/Resume.typ",
		"templates/cover-letter.typ":  "templates/Cover-Letter.typ",
		snapshot:                      ".versions/1/" + strings.ToUpper(digest),
		"resume-sources/resume-1.pdf": "resume-sources/Resume-1.pdf",
		"jobs/roles.json":             "jobs/Roles.json", "jobs/sweep-candidates.md": "jobs/Sweep-Candidates.md",
		"jobs/manual-sweeps/a.json": "jobs/manual-sweeps/a.JSON",
	}
	onWindowsAndMac(t, func(t *testing.T) {
		odd, want := map[string]string{}, map[string]string{}
		for used, unused := range pairs {
			want[used] = "used " + used
			if used == snapshot {
				want[used] = "snapshot"
			}
			odd[used], odd[unused] = want[used], "unused "+used
		}
		dest, report := restored(t, linuxBackup(t, odd, append(application("SWE", acme),
			"INSERT INTO resume_sources(name,path) VALUES('CV.pdf','resume-1.pdf')")...))
		holds(t, dest, want)
		kept := 0
		for _, r := range report.Renamed {
			if _, ok := pairs[r.Path]; ok {
				t.Errorf("%s, which is used, was renamed to %s", r.Path, r.As)
			}
			kept++
		}
		if kept == 0 {
			t.Error("nothing was renamed")
		}
		if listed := renameList(t, report); !strings.Contains(listed, `uses the name "resume.md" for the active Document`) {
			t.Errorf("the list does not say why Resume.md was renamed:\n%s", listed)
		}
	})
}

// A snapshot keeps its name, so its history can still be read and saved.
func TestRestoreKeepsDocumentHistory(t *testing.T) {
	onWindowsAndMac(t, func(t *testing.T) {
		sum := sha256.Sum256([]byte("current"))
		name := fmt.Sprintf(".versions/1/%x", sum)
		dest, _ := restored(t, linuxBackup(t, map[string]string{
			acme + "/resume.md": "current", acme + "/meta.yml": "schema: 1\n",
			name: "current", fmt.Sprintf(".versions/1/%X", sum): "obsolete",
		}, append(application("SWE", acme),
			fmt.Sprintf("INSERT INTO document_versions(application_id,name,digest,actor,reason,recorded,pending) VALUES(1,'resume.md',X'%x','Owner','x','2026-01-01',0)", sum))...))
		holds(t, dest, map[string]string{name: "current"})
		s, err := OpenWorkspace(dest)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		if _, err := s.VersionCopy(filepath.Join(dest, filepath.FromSlash(acme)), "resume.md", 1); err != nil {
			t.Errorf("reading the version: %v", err)
		}
		if err := s.Backup(filepath.Join(t.TempDir(), "again")); err != nil {
			t.Errorf("saving a backup: %v", err)
		}
	})
}

// A folder of a backup that was swapped for a link is refused before anything is read
// through it.
func TestRestoreChecksFoldersBeforeReading(t *testing.T) {
	backup := firstBackup(t, func(root string) {
		at := filepath.Join(root, acme, "sent")
		if err := errors.Join(os.MkdirAll(at, 0o700),
			os.WriteFile(filepath.Join(at, "manifest.yml"), []byte("schema: 1\nfiles:\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
	})
	sent := filepath.Join(backup, acme, "sent")
	outside := filepath.Join(t.TempDir(), "outside")
	if err := errors.Join(os.Rename(sent, outside), os.Symlink(outside, sent)); err != nil {
		t.Fatal(err)
	}
	asWindows(t)
	inside, err := filepath.EvalSymlinks(backup)
	if err != nil {
		t.Fatal(err)
	}
	was := readStored
	t.Cleanup(func() { readStored = was })
	readStored = func(at string) ([]byte, error) {
		if real, err := filepath.EvalSymlinks(at); err == nil && !strings.HasPrefix(real, inside+string(filepath.Separator)) {
			t.Errorf("read %s, outside the backup", real)
		}
		return was(at)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if _, err := RestoreBackupReport(backup, dest); err == nil || !strings.Contains(err.Error(), "sent is not a folder") {
		t.Errorf("err = %v", err)
	}
}

// A Mac takes two forms of one accented letter for one name. A link stands for that on other disks.
func TestRestoreNamesBothFilesADiskTakesForOne(t *testing.T) {
	t.Parallel()
	stage := t.TempDir()
	composed, apart := "profile-café.md", "profile-café.md"
	if err := os.WriteFile(filepath.Join(stage, composed), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(stage, composed), filepath.Join(stage, apart)); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	err := collided(&os.PathError{Op: "open", Path: apart, Err: os.ErrExist}, stage, []string{composed, apart},
		func(name string) string { return name })
	if !errors.Is(err, ErrRecordedName) || !strings.Contains(err.Error(), composed) || !strings.Contains(err.Error(), apart) ||
		!strings.Contains(err.Error(), "save another backup") {
		t.Errorf("err = %v", err)
	}
}
