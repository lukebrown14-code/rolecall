package store

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// looked are names Rolecall looks up, written out apart from the code's lists so that a
// name dropped from those fails here. A name ending in / is a folder.
func looked() []string {
	names := []string{
		"workspace.json", "brand.typ", ".gitignore", "rolecall-backup.sha256",
		"rolecall.sqlite-journal", "rolecall.sqlite-wal", "rolecall.sqlite-shm",
		".rolecall-activity.log", ".rolecall-activity.log.1", ".rolecall-feedback.md", ".rolecall-last-client.json",
		".rolecall-lock", ".rolecall-update-use", ".rolecall-update-id",
		"cv/attached/", "cv/out/", "cv/.previous/",
		"jobs/_archive/", "jobs/manual-sweeps/", "jobs/roles.json", "jobs/sweep-candidates.md",
		"jobs/TRACKER.md", "jobs/SHORTLIST.md", "jobs/DISMISSED.md", "jobs/INBOX.md",
		"profile/master-profile.md", "profile/projects.md", "profile/writing-preferences.md",
		"profile/phrasing-bank.md", "profile/form-answers.yml",
		"templates/brand.typ", "templates/resume.typ", "templates/cover-letter.typ",
	}
	documents := []string{"jd.md", "fit.md", "gaps.md", "resume.md", "cover-letter.md", "follow-up.md", "prep.md", "answers.md"}
	in := []string{"notes.md", "meta.yml", "out/Resume.pdf", "out/Cover Letter.pdf", "attached/resume/", "attached/cover-letter/"}
	in = append(in, documents...)
	for _, name := range documents {
		in = append(in, ".previous/"+name)
	}
	sent := []string{
		"manifest.yml", "resume.md", "cover-letter.md", "jd.md", "fit.md", "gaps.md", "answers.md",
		"out/Resume.pdf", "out/Cover Letter.pdf", "attached/resume/", "attached/cover-letter/",
	}
	for _, name := range sent {
		in = append(in, "sent/"+name, ".submission-abc/"+name)
	}
	for _, name := range in {
		names = append(names, acme+"/"+name)
	}
	return names
}

// spelledOtherwise is name with the case of its last letter changed.
func spelledOtherwise(name string) string {
	runes := []rune(name)
	for i := len(runes) - 1; i >= 0; i-- {
		if unicode.IsLower(runes[i]) {
			runes[i] = unicode.ToUpper(runes[i])
			break
		}
		if unicode.IsUpper(runes[i]) {
			runes[i] = unicode.ToLower(runes[i])
			break
		}
	}
	return string(runes)
}

// answers are what a disk that ignores letter case finds at name under root.
func answers(t *testing.T, root, name string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(at string, _ fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(root, at)
		if err == nil && relErr == nil && strings.EqualFold(filepath.ToSlash(rel), name) {
			found = append(found, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// readings is what the readers give of the Workspace at root.
func readings(t *testing.T, root string) string {
	t.Helper()
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var out strings.Builder
	apps, err := s.Scan()
	for _, a := range apps {
		rel, _ := filepath.Rel(s.Root(), a.Folder)
		fmt.Fprintln(&out, "application", rel, a.Title, a.Status, a.HasJD, a.HasResume, a.HasCoverLetter,
			a.HasNotes, a.HasFit, a.HasGaps, a.HasSent, a.PDFs, a.Documents, a.Malformed != nil)
	}
	fmt.Fprintln(&out, "scan", err)
	cvs, err := s.CVs()
	for _, cv := range cvs {
		fmt.Fprintln(&out, "cv", cv.Path, cv.Body, cv.PDF)
	}
	fmt.Fprintln(&out, "cvs", err)
	files, err := s.ProfileFiles()
	fmt.Fprintln(&out, "profile", files, err)
	form, err := s.FormAnswers()
	fmt.Fprintln(&out, "form", form, err)
	attached, err := s.Attached(CVSlot())
	if attached != nil {
		fmt.Fprintln(&out, "attached", attached.Name, attached.Size)
	}
	fmt.Fprintln(&out, "attached", err, "legacy", s.LegacyFiles(), "sweeps", len(s.ManualSweeps()))
	return strings.ReplaceAll(out.String(), s.Root(), "<root>")
}

// Every name is planned for, alone and beside its own file.
func TestEveryLookedUpNameIsKeptFree(t *testing.T) {
	t.Parallel()
	for _, name := range looked() {
		file := ""
		if strings.HasSuffix(name, "/") {
			name, file = strings.TrimSuffix(name, "/"), "/a.pdf"
		}
		other := spelledOtherwise(name)
		// The folders on the way, and the Application's record of itself.
		var names []string
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			names = append(names, dir)
		}
		if strings.HasPrefix(name, acme+"/") {
			names = append(names, acme+"/kept.txt")
		}
		alone := slices.Concat(names, []string{other + file})
		both := slices.Concat(names, []string{name + file, other + file})
		if file != "" {
			alone = append(alone, other)
			both = append(both, name, other)
		}
		for _, held := range [][]string{alone, both} {
			slices.Sort(held)
			held = slices.Compact(held)
			to := planRestore(t.TempDir(), held, true, func(string) ([]byte, error) { return nil, nil }).to
			for was, as := range to {
				if strings.EqualFold(as, name) && was != name {
					t.Errorf("%s answers to %s", was, name)
				}
			}
			if slices.Contains(held, name) && to[name] != name {
				t.Errorf("%s was renamed to %s", name, to[name])
			}
		}
	}
}

// Looking a name up on a disk that ignores case gives what had exactly that name in the
// backup, and nothing where it had nothing. Names at the root are planned for above; a
// first open refuses many of them spelled otherwise, but not all, as brand.typ shows below.
func TestRestoreLeavesEveryLookedUpNameToItsOwnFile(t *testing.T) {
	inFolders := slices.DeleteFunc(looked(), func(name string) bool { return !strings.Contains(strings.TrimSuffix(name, "/"), "/") })
	for _, exact := range []bool{false, true} {
		t.Run(map[bool]string{false: "only the other spelling", true: "both"}[exact], func(t *testing.T) {
			needsCaseSensitiveDisk(t)
			root, backup := firstOpened(t, func(root string) {
				write := func(name string) {
					at := filepath.Join(root, filepath.FromSlash(name))
					if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
						t.Fatal(err)
					}
					text := name
					if path.Base(name) == metaFile {
						text = "schema: 1\ntitle: Tester\ncompany: Fern\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-01-01}\n"
					}
					if name == "jobs/roles.json" {
						text = `{"version":1,"roles":[{"id":"engineer","track":"SWE","titles":["Engineer"]}]}`
					}
					if err := os.WriteFile(at, []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				for _, name := range inFolders {
					file := ""
					if strings.HasSuffix(name, "/") {
						name, file = strings.TrimSuffix(name, "/"), "/a.pdf"
					}
					// A folder is no Application without its meta.yml, so that one stays.
					if name == acme+"/meta.yml" && !exact {
						continue
					}
					other := spelledOtherwise(name)
					write(other + file)
					// The exact files that the first open reads keep what it can read.
					switch {
					case !exact:
					case name == "profile/form-answers.yml", strings.HasSuffix(name, "manifest.yml"):
					default:
						write(name + file)
					}
				}
			})
			want := readings(t, root)
			onWindowsAndMac(t, func(t *testing.T) {
				dest, _ := restored(t, backup)
				for _, name := range inFolders {
					name = strings.TrimSuffix(name, "/")
					var expect []string
					if _, err := os.Lstat(filepath.Join(backup, filepath.FromSlash(name))); err == nil {
						expect = []string{name}
					}
					if got := answers(t, dest, name); !slices.Equal(got, expect) {
						t.Errorf("looking up %s finds %q, want %q", name, got, expect)
					}
				}
				if got := readings(t, dest); got != want {
					t.Errorf("the restored Workspace reads\n%s\nwant\n%s", got, want)
				}
			})
		})
	}
}

// The message names files the Owner has, not the folders Rolecall would look in.
func TestRestoreNamesTheCVsThatClash(t *testing.T) {
	onWindowsAndMac(t, func(t *testing.T) {
		err := refused(t, linuxBackup(t, map[string]string{
			"cv/webDev.md": "upper", "cv/webdev.md": "lower", "cv/out/webdev/active.pdf": "pdf",
		}))
		for _, part := range []string{"cv/webDev.md", "cv/webdev.md", "folder in cv/out"} {
			if err == nil || !strings.Contains(err.Error(), part) {
				t.Errorf("%v does not say %q", err, part)
			}
		}
		if err != nil && strings.Contains(err.Error(), "cv/out/webDev") {
			t.Errorf("it names a folder that is not there: %v", err)
		}
	})
}

// A CV's Word file is read as its PDF is.
func TestRestoreNeverRenamesACVsWordFile(t *testing.T) {
	onWindowsAndMac(t, func(t *testing.T) {
		refusedNaming(t, linuxBackup(t, map[string]string{
			"cv/go.md": "cv", "cv/out/go/CV.docx": "one", "cv/out/go/cv.docx": "two",
		}), "cv/out/go/CV.docx", "cv/out/go/cv.docx")
	})
}

// Names made from another file's: a CV's kept copy, and an ending spelled otherwise.
func TestRestoreKeepsDerivedNamesFree(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("ab", 32)
	for name, held := range map[string][]string{
		"cv/.previous/web.md":              {"cv", "cv/web.md", "cv/.previous", "cv/.previous/Web.md"},
		"cv/.previous/Web.md":              {"cv", "cv/Web.md", "cv/.previous", "cv/.previous/web.md"},
		"cv/go.md":                         {"cv", "cv/go.MD"},
		".versions/1/" + digest:            {".versions", ".versions/1", ".versions/1/" + strings.ToUpper(digest)},
		"cv/out/web/Jane Resume Web.pdf":   {"cv", "cv/out", "cv/out/web", "cv/out/web/Jane Resume Web.PDF"},
		acme + "/out/Jane Acme Resume.pdf": {"jobs", "jobs/SWE", acme, acme + "/out", acme + "/out/Jane Acme Resume.PDF"},
	} {
		slices.Sort(held)
		to := planRestore(t.TempDir(), held, true, func(string) ([]byte, error) { return nil, nil }).to
		for was, as := range to {
			if strings.EqualFold(as, name) && was != name {
				t.Errorf("%s answers to %s", was, name)
			}
		}
	}
}

// A first open takes a brand.typ spelled otherwise, which a disk that ignores case would
// then read.
func TestRestoreRenamesBrandSpelledOtherwise(t *testing.T) {
	needsCaseSensitiveDisk(t)
	backup := firstBackup(t, func(root string) {
		if err := os.WriteFile(filepath.Join(root, "Brand.typ"), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	onWindowsAndMac(t, func(t *testing.T) {
		dest, _ := restored(t, backup)
		holds(t, dest, map[string]string{"Brand-2.typ": "old"})
		if got := answers(t, dest, brandFile); len(got) != 0 {
			t.Errorf("brand.typ finds %q", got)
		}
	})
}
