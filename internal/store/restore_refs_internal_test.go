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
)

// application are the statements that record an Application in folder on track.
func application(track, folder string) []string {
	return []string{
		fmt.Sprintf("INSERT OR IGNORE INTO tracks(name,position) VALUES('%s',(SELECT count(*) FROM tracks))", track),
		fmt.Sprintf("INSERT INTO applications(folder,track_id,title,company) SELECT '%s',id,'Engineer','Acme' FROM tracks WHERE name='%s'", folder, track),
		fmt.Sprintf("INSERT INTO status_history SELECT id,1,'Lead','2026-01-01',0 FROM applications WHERE folder='%s'", folder),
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

// firstBackup is the backup with a list that the first open of a folder saves, after add.
func firstBackup(t *testing.T, add func(root string)) string {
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
	return backup
}

func TestRestoreReadsOnlyInsideTheBackup(t *testing.T) {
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
