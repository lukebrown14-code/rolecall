package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"
)

var lockDay = time.Date(2026, 10, 3, 9, 0, 0, 0, time.UTC)

func writeLegacyBench(root string) error {
	for name, text := range map[string]string{
		"workspace.json":            `{"tracks":["SWE","Data"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["exampleco"]}]}`,
		"jobs/SWE/acme/meta.yml":    "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-09-01T09:00:00Z}\n",
		"jobs/SWE/acme/jd.md":       "# Engineer\n",
		"jobs/SWE/acme/resume.md":   "# Alex Quinn\n",
		"jobs/SWE/sent/meta.yml":    "schema: 1\ntitle: Developer\ncompany: Fern\ntrack: SWE\nstatus_log:\n  - {status: Applied, at: 2026-09-01T09:00:00Z}\n",
		"jobs/SWE/sent/resume.md":   "# Alex Quinn\n",
		"jobs/SWE/sent/jd.md":       "# Developer\n",
		"jobs/SWE/sent/out/Old.pdf": "PDF",
		"cv/general.md":             "# Alex Quinn\n",
		"profile/master-profile.md": "# Alex Quinn\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Alex Quinn |\n| Email | old@example.test |\n\n## Summary\n\nA developer.\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), privateDirMode); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(text), privateFileMode); err != nil {
			return err
		}
	}
	return nil
}

// legacyBench is a Workspace not imported yet, on which every writer below would have
// something to change.
func legacyBench(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	if err := writeLegacyBench(root); err != nil {
		t.Fatal(err)
	}
	return root
}

// importedBench is legacyBench imported, as a tree of files that lockBench copies: an import
// for each test takes far longer.
var importedBench struct {
	sync.Mutex
	files fstest.MapFS
}

// lockBench is legacyBench imported, as every writer opens it.
func lockBench(t *testing.T) (s *Store, folder string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, importBench(t)); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	// Opening took the lock and left its file; each test starts with neither.
	if err := os.Remove(s.lock.path); err != nil {
		t.Fatal(err)
	}
	return s, filepath.Join(root, "jobs", "SWE", "acme")
}

func importBench(t *testing.T) fstest.MapFS {
	t.Helper()
	importedBench.Lock()
	defer importedBench.Unlock()
	if importedBench.files != nil {
		return importedBench.files
	}
	root := legacyBench(t)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		file := &fstest.MapFile{Mode: info.Mode(), ModTime: info.ModTime()}
		if !entry.IsDir() {
			if file.Data, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		files[filepath.ToSlash(rel)] = file
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	importedBench.files = files
	return files
}

// hold takes the Workspace lock as another program would, until the test ends or release is called.
func hold(t *testing.T, root string) (release func()) {
	t.Helper()
	other, err := openFolder(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	release, err = other.lock.take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return release
}

// workspaceTree is every path under root but the lock, with what it holds.
func workspaceTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() == lockFile {
			return err
		}
		out[path] = d.Type().String()
		if d.Type().IsRegular() {
			b, err := os.ReadFile(path)
			out[path] = string(b)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// only drops a writer's result.
func only[T any](_ T, err error) error { return err }

// writers call each exported method that writes in the Workspace, with a change to make.
var writers = map[string]func(s *Store, folder string) error{
	"DismissFirstOpenBackup": func(s *Store, _ string) error {
		return s.DismissFirstOpenBackup()
	},
	"DismissOldRecords": func(s *Store, _ string) error {
		var keys []string
		for _, record := range s.ChangedOldRecords() {
			keys = append(keys, record.Key)
		}
		return s.DismissOldRecords(keys)
	},
	"DismissPrivacyNotes": func(s *Store, _ string) error {
		return s.DismissPrivacyNotes()
	},
	"RecordClientConnection": func(s *Store, _ string) error {
		return s.RecordClientConnection(context.Background(), "test")
	},
	"DiscoverySkip": func(s *Store, _ string) error {
		return only(s.DiscoverySkip(SkippedAd{Track: "SWE", Company: "Birch", Title: "Tester", Reason: "Minimum Fit is Medium"}, "# Tester"))
	},
	"SaveSkippedAd": func(s *Store, _ string) error {
		return s.SaveSkippedAd("SWE", skipKey("", "Birch", "Tester", "# Tester"), lockDay)
	},
	"Create": func(s *Store, _ string) error {
		return only(s.Create(CreateFields{Title: "Tester", Company: "Birch", Track: "SWE"}, lockDay))
	},
	"ImportApplication": func(s *Store, _ string) error {
		return only(s.ImportApplication(CreateFields{Title: "Tester", Company: "Birch", Track: "SWE"}, "Applied", lockDay, "Owner's note", lockDay))
	},
	"CaptureAssessed": func(s *Store, _ string) error {
		return only(s.CaptureAssessed(map[string]string{"title": "Tester", "company": "Birch", "track": "SWE"}, "# Tester", lockDay, RoleAssessment{Fit: RatingMedium, FitEvidence: "Testing experience"}))
	},
	"BrowserSubmission": func(s *Store, folder string) error {
		return only(s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"}))
	},
	"Capture": func(s *Store, _ string) error {
		return only(s.Capture(map[string]string{"title": "Tester", "company": "Birch", "track": "SWE"}, "# Tester\n", lockDay))
	},
	"Patch":        func(s *Store, f string) error { return s.Patch(f, map[string]string{"closes": "2026-12-01"}) },
	"AppendStatus": func(s *Store, f string) error { return only(s.AppendStatus(f, "Draft", lockDay)) },
	"AppendDraft":  func(s *Store, f string) error { return only(s.AppendDraft(f, lockDay)) },
	"SetFilter":    func(s *Store, f string) error { return s.SetFilter(f, FilterReasons[0], "a note") },
	"DismissByRule": func(s *Store, f string) error {
		return only(s.DismissByRule(f, FilterReasons[0], "a note", lockDay))
	},
	"RecordListing":  func(s *Store, f string) error { return only(s.RecordListing(f, "", "gone", lockDay)) },
	"SetNextStep":    func(s *Store, f string) error { return s.SetNextStep(f, &NextStep{At: "2026-12-01", What: "Call"}) },
	"SetCloseReason": func(s *Store, f string) error { return s.SetCloseReason(sibling(f, "sent"), "withdrew") },
	"SetFollowedUp":  func(s *Store, f string) error { return s.SetFollowedUp(sibling(f, "sent"), "2026-10-01") },
	"SetContacts":    func(s *Store, f string) error { return s.SetContacts(f, []Contact{{Name: "Robin Vale"}}) },
	"Move":           func(s *Store, f string) error { return only(s.Move(f, "Draft", lockDay)) },
	"MoveWith": func(s *Store, f string) error {
		return only(s.MoveWith(f, "Applied", lockDay, MoveDetails{ApplicationID: "REQ-1"}))
	},
	"RecordSent": func(s *Store, f string) error { return s.RecordSent(sibling(f, "sent")) },
	"CorrectStatus": func(s *Store, f string) error {
		wrote, _, err := s.CorrectStatus(f, "Draft", "Lead", lockDay, false)
		return only(wrote, err)
	},
	"UndoMove": func(s *Store, f string) error {
		return only(s.UndoMove(f, "Draft", lockDay, SentUndo{}))
	},
	"WriteDocument": func(s *Store, f string) error { return s.WriteDocument(f, "resume.md", []byte("New.\n")) },
	"SaveFetchedAd": func(s *Store, _ string) error { return only(s.SaveFetchedAd([]byte("{}"))) },
	"ReplaceJD":     func(s *Store, f string) error { return s.ReplaceJD(f, "# New\n", "full") },
	"ReplaceFit":    func(s *Store, f string) error { return s.ReplaceFit(f, []byte("Fits.\n"), "Good") },
	"EnsureNotes":   func(s *Store, f string) error { return s.EnsureNotes(f) },
	"EditApplication": func(s *Store, f string) error {
		return only(s.EditApplication(f, ApplicationEdit{Fields: map[string]string{"closes": "2026-12-01"}}, "test"))
	},
	"EditNotes": func(s *Store, f string) error {
		_, _, err := s.EditNotes(f, []byte("A note.\n"), "", "test")
		return err
	},
	"AddNote": func(s *Store, f string) error {
		_, _, err := s.AddNote(f, "3 Oct 2026", "A note", "")
		return err
	},
	"PutNotesBack": func(s *Store, f string) error { return s.PutNotesBack(f, Notes{data: []byte("One.\n"), has: true}, "") },
	"PutEditBack": func(s *Store, f string) error {
		after, err := s.ReadEditFiles(f, true)
		if err != nil {
			return err
		}
		before := after
		before.Meta = FileBytes{data: append(slices.Clone(after.Meta.data), "# was\n"...), has: true}
		before.JD = FileBytes{}
		return s.PutEditBack(f, before, after)
	},
	"WriteCV":    func(s *Store, _ string) error { return only(s.WriteCV("general", []byte("New.\n"), true)) },
	"PublishPDF": func(s *Store, f string) error { return only(s.PublishPDF(f, "Alex Quinn Resume.pdf", []byte("PDF"))) },
	"PublishCVPDF": func(s *Store, _ string) error {
		return only(s.PublishCVPDF("general", "Alex Quinn Resume.pdf", []byte("PDF")))
	},
	"Attach":         attachOne,
	"RemoveAttached": removeOne,
	"SetContact":     func(s *Store, _ string) error { return s.SetContact(map[string]string{"name": "Alex Quinn"}) },
	"UpdateOnboarding": func(s *Store, _ string) error {
		return s.UpdateOnboarding(OnboardingChange{Action: "import", Name: "resume.txt", Original: []byte("Built bridges")}, "Owner")
	},
	"SetProfileSection": func(s *Store, _ string) error {
		p, err := s.ReadMasterProfile()
		if err != nil {
			return err
		}
		_, _, err = s.SetProfileSection(1, "A new summary.", p.Revision())
		return err
	},
	"SetProfileContact": func(s *Store, _ string) error {
		p, err := s.ReadMasterProfile()
		if err != nil {
			return err
		}
		_, _, err = s.SetProfileContact(map[string]string{"Email": "alex@example.test"}, p.Revision())
		return err
	},
	"StartMasterProfile": func(s *Store, _ string) error {
		return s.StartMasterProfile(map[string]string{"Name": "Alex Quinn", "Email": "alex@example.test"})
	},
	"PutMasterProfileBack": func(s *Store, _ string) error {
		p, err := s.ReadMasterProfile()
		if err != nil {
			return err
		}
		return s.PutMasterProfileBack([]byte("# Restored\n"), p.Revision())
	},
	"WriteProfileFile": func(s *Store, _ string) error {
		return only(s.WriteProfileFile("projects.md", "# Projects\n", ""))
	},
	"PutProfileFileBack": func(s *Store, _ string) error {
		return s.PutProfileFileBack("projects.md", ProfileFileEdit{before: []byte("was\n"), existed: true, wrote: profileRevision([]byte("now\n")), changed: true})
	},
	"IgnoreLockAndKept": func(s *Store, _ string) error { return only(s.IgnoreLockAndKept()) },
	"SetTemplatePreset": func(s *Store, _ string) error { return s.SetTemplatePreset(TemplateDefault) },
	"SetGate":           func(s *Store, _ string) error { return s.SetGate(GateLetterCap, "300") },
	"SetVisa":           func(s *Store, _ string) error { return s.SetVisa("needs_sponsorship", "true") },
	"SetSearchArea":     func(s *Store, _ string) error { return s.SetSearchArea([]string{"Sydney"}, "anywhere") },
	"SetSearchRule":     func(s *Store, _ string) error { return s.SetSearchRule(RuleMaxApplicants, "linkedin 50") },
	"SetSourceEnabled":  func(s *Store, _ string) error { return s.SetSourceEnabled("lever", false) },
	"AddSource": func(s *Store, _ string) error {
		return s.AddSource(Source{Name: "ashby", Type: "api", Platform: "ashby", Targets: []string{"exampleco"}})
	},
	"UpdateSource": func(s *Store, _ string) error {
		return s.UpdateSource("lever", Source{Name: "lever", Type: "api", Platform: "lever", Targets: []string{"another"}})
	},
	"RemoveSource":  func(s *Store, _ string) error { return s.RemoveSource("lever") },
	"SetSourcesRaw": func(s *Store, _ string) error { return s.SetSourcesRaw(json.RawMessage(`[]`)) },
	"SetTracks":     func(s *Store, _ string) error { return s.SetTracks([]string{"SWE"}) },
	"AddTrack":      func(s *Store, _ string) error { return s.AddTrack("Design") },
	"ChangeFormAnswer": func(s *Store, _ string) error {
		value := "Available now"
		return only(s.ChangeFormAnswer("work_rights.notice", &value, ""))
	},
	"DeleteDocument": func(s *Store, f string) error {
		// Queried, not listed: DocumentHistory would take the lock itself.
		var version int64
		if s.db != nil {
			if err := s.db.QueryRow(`SELECT max(v.id) FROM document_versions v JOIN applications a ON a.id=v.application_id
 WHERE a.folder=? AND v.name=?`, s.relativePath(f), resumeFile).Scan(&version); err != nil {
				return err
			}
		}
		return s.DeleteDocument(f, resumeFile, version)
	},
	"DeleteTrack": func(s *Store, _ string) error {
		// A Workspace that is not imported has no revision to give; DeleteTrack refuses it itself.
		was, _ := s.TrackRevision("Data")
		return only(s.DeleteTrack("Data", was))
	},
	"DeleteTargetRole": func(s *Store, _ string) error {
		var was Revision
		if roles, err := s.TargetRoles(); err == nil && len(roles) == 1 {
			was = roles[0].Revision
		}
		return only(s.DeleteTargetRole("sre", was))
	},
	"DeleteCV": func(s *Store, _ string) error {
		return only(s.DeleteCV("general", revisionOf([]byte("# Alex Quinn\n"))))
	},
	"AttachCVFile": func(s *Store, _ string) error {
		u, err := ReadUpload("Mine.pdf", strings.NewReader("mine"))
		if err != nil {
			return err
		}
		_, _, err = s.AttachCVFile(u, "")
		return err
	},
	"RemoveCVFile": func(s *Store, _ string) error {
		held, err := s.Attached(CVSlot())
		if err != nil {
			return err
		}
		return only(s.RemoveCVFile(held.Version()))
	},
	"RestoreDeleted":   func(s *Store, _ string) error { return only(s.RestoreDeleted(1, "")) },
	"RenameTrack":      func(s *Store, _ string) error { return only(s.RenameTrack("SWE", "Platform")) },
	"RecordFeedback":   func(s *Store, _ string) error { return s.RecordFeedback("A note.", "test") },
	"WriteManualSweep": func(s *Store, _ string) error { return only(s.WriteManualSweep("one.json", []byte("[]\n"))) },
	"WriteSweepReport": func(s *Store, _ string) error { return only(s.WriteSweepReport([]byte("{}\n"))) },
	"Exclusively": func(s *Store, f string) error {
		return s.Exclusively(context.Background(), func(s *Store) error { return s.WriteDocument(f, "resume.md", []byte("New.\n")) })
	},
}

func sibling(folder, name string) string { return filepath.Join(filepath.Dir(folder), name) }

func attachOne(s *Store, f string) error {
	u, err := ReadUpload("Mine.pdf", strings.NewReader("mine"))
	if err != nil {
		return err
	}
	_, _, err = s.Attach(resumeSlot(f), u, "")
	return err
}

func removeOne(s *Store, f string) error {
	held, err := s.Attached(resumeSlot(f))
	if err != nil {
		return err
	}
	return only(s.RemoveAttached(resumeSlot(f), held.Version()))
}

func resumeSlot(folder string) Slot { return Slot{folder: folder, document: AttachedResume} }

// prepare makes what one writer needs beyond the bench.
func prepare(t *testing.T, s *Store, name, folder string) {
	t.Helper()
	switch name {
	case "StartMasterProfile": // It starts a Profile, so there must be none.
		if _, err := s.db.Exec("DELETE FROM profile_sections WHERE document=?", masterProfileName); err != nil {
			t.Fatal(err)
		}
	case "PutProfileFileBack": // It puts back what a write left, so there must be one.
		if _, err := s.WriteProfileFile("projects.md", "now\n", ""); err != nil {
			t.Fatal(err)
		}
	}
	switch name {
	case "DismissOldRecords":
		path := filepath.Join(s.root, legacyWorkspaceFile)
		if err := os.WriteFile(path, []byte("{\"tracks\":[\"Later\"]}"), privateFileMode); err != nil {
			t.Fatal(err)
		}
		if len(s.ChangedOldRecords()) == 0 {
			t.Fatal("no old record to dismiss")
		}
	case "DismissPrivacyNotes":
		s.NotePrivacy("a note about the disk", true)
	case "SaveSkippedAd":
		if err := writers["DiscoverySkip"](s, folder); err != nil {
			t.Fatal(err)
		}
	case "DeleteTargetRole":
		if err := s.SaveTargetRole(TargetRole{ID: "sre", Track: "SWE", Category: "Operations", Priority: "primary",
			Titles: []string{"SRE"}, SearchTerms: []string{"SRE"}, Evidence: "On call", Gaps: "None"}); err != nil {
			t.Fatal(err)
		}
	case "RestoreDeleted":
		if _, err := s.DeleteCV("general", revisionOf([]byte("# Alex Quinn\n"))); err != nil {
			t.Fatal(err)
		}
	}
	if name == "BrowserSubmission" {
		if err := os.MkdirAll(filepath.Join(folder, outDir), privateDirMode); err != nil {
			t.Fatal(err)
		}
		for _, pdf := range []string{"Resume.pdf", "Cover Letter.pdf"} {
			if err := os.WriteFile(filepath.Join(folder, outDir, pdf), []byte("%PDF-1.7\nSynthetic\n%%EOF"), privateFileMode); err != nil {
				t.Fatal(err)
			}
		}
	}
	path := map[string]string{
		"RemoveAttached": filepath.Join(folder, "attached", "resume", "Mine.pdf"),
		"RemoveCVFile":   filepath.Join(s.root, cvDir, attachedDir, "Mine.pdf"),
	}[name]
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), privateDirMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine"), privateFileMode); err != nil {
		t.Fatal(err)
	}
}

// Every exported method that writes is called by the test below, so a new one is added to writers.
func TestEveryWriterIsInTheTable(t *testing.T) {
	t.Parallel()
	p := parseStore(t)
	for name := range p.funcs {
		f := p.funcs[name]
		if f.method && ast.IsExported(name) && !unlocked[name] && p.writes(name, false, nil) != "" && writers[name] == nil && documentWriters[name] == nil && snapshotWriters[name] == nil {
			t.Errorf("Store.%s writes to the Workspace: add a call of it to writers", name)
		}
	}
}

var snapshotWriters = map[string]func(*Store, string, *bytes.Buffer) error{
	"Backup": func(s *Store, dest string, _ *bytes.Buffer) error {
		return s.Backup(dest)
	},
	"BackupReport": func(s *Store, dest string, _ *bytes.Buffer) error {
		return only(s.BackupReport(dest))
	},
	"BackupForUpdate": func(s *Store, _ string, out *bytes.Buffer) error {
		backup, err := s.BackupForUpdate(context.Background())
		if err == nil {
			_, err = os.Stat(backup.path)
			if err == nil {
				out.WriteString(backup.path)
			}
		}
		return err
	},
	"WritePortableExport": func(s *Store, _ string, out *bytes.Buffer) error {
		return s.WritePortableExport(context.Background(), out)
	},
}

func TestSnapshotsWaitForTheWorkspaceLock(t *testing.T) {
	t.Parallel()
	for name, write := range snapshotWriters {
		t.Run(name, func(t *testing.T) {
			s, _ := lockBench(t)
			dest := filepath.Join(t.TempDir(), "backup")
			var out bytes.Buffer
			s.lock.wait = 30 * time.Millisecond
			release := hold(t, s.root)
			err := write(s, dest, &out)
			release()
			if !errors.Is(err, ErrLocked) {
				t.Fatalf("with the lock held: %v, want ErrLocked", err)
			}
			if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) || out.Len() != 0 {
				t.Fatalf("published output while locked: backup stat %v, export bytes %d", err, out.Len())
			}

			s.lock.wait = lockWait
			if err := write(s, dest, &out); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(dest); err != nil && out.Len() == 0 {
				t.Fatalf("no output after releasing the lock: backup stat %v", err)
			}
			hold(t, s.root)()
		})
	}
}

var documentWriters = map[string]func(*Store, string, int64, int64) error{
	"VersionCopy": func(s *Store, folder string, old, _ int64) error { return only(s.VersionCopy(folder, resumeFile, old)) },
	"RestoreDocument": func(s *Store, folder string, old, current int64) error {
		return s.RestoreDocument(folder, resumeFile, old, current)
	},
}

func TestDocumentWritersWaitForTheWorkspaceLock(t *testing.T) {
	t.Parallel()
	for name, op := range documentWriters {
		t.Run(name, func(t *testing.T) {
			s, folder := lockBench(t)
			if err := s.WriteDocument(folder, resumeFile, []byte("# Revised\n")); err != nil {
				t.Fatal(err)
			}
			versions, err := s.DocumentHistory(folder, resumeFile)
			if err != nil || len(versions) < 2 {
				t.Fatalf("versions %v: %v", versions, err)
			}
			checkWriterLock(t, s, folder, func(s *Store, folder string) error { return op(s, folder, versions[1].ID, versions[0].ID) })
		})
	}
}

// Until its import a Workspace is only read. Its old files are the import's source, and no
// program would read a change made to them after it.
func TestNoWriterChangesAWorkspaceThatIsNotImported(t *testing.T) {
	t.Parallel()
	root := legacyBench(t)
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	folder := filepath.Join(root, "jobs", "SWE", "acme")
	before := workspaceTree(t, root)
	for name, write := range writers {
		if name == "IgnoreLockAndKept" {
			continue // the one exception, below
		}
		if err := write(s, folder); err == nil {
			t.Errorf("%s was carried out", name)
		}
		if !maps.Equal(before, workspaceTree(t, root)) {
			t.Fatalf("%s changed the Workspace", name)
		}
	}
	for name, err := range map[string]error{
		"a record": s.Patch(folder, map[string]string{keyTitle: "Changed"}),
		"settings": s.SetTracks([]string{"SWE"}),
		"Profile":  s.SetContact(map[string]string{"Name": "Alex Quinn"}),
		"Document": s.WriteDocument(folder, resumeFile, []byte("New.\n")),
	} {
		if !errors.Is(err, ErrNotImported) {
			t.Errorf("%s: %v, want ErrNotImported", name, err)
		}
	}
	// doctor --fix may still bring its .gitignore up to date.
	if added, err := s.IgnoreLockAndKept(); err != nil || len(added) != len(ignoredLines) {
		t.Errorf("IgnoreLockAndKept = %v, %v", added, err)
	}
}

func TestEveryWriterWaitsForTheWorkspaceLock(t *testing.T) {
	t.Parallel()
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder := lockBench(t)
			prepare(t, s, name, folder)
			checkWriterLock(t, s, folder, write)
		})
	}
}
func checkWriterLock(t *testing.T, s *Store, folder string, write func(*Store, string) error) {
	t.Helper()
	s.lock.wait = 30 * time.Millisecond
	before := workspaceTree(t, s.root)
	release := hold(t, s.root)
	err := write(s, folder)
	var path *os.PathError
	if !errors.Is(err, ErrLocked) || !errors.As(err, &path) || path.Path != filepath.Join(s.root, lockFile) {
		t.Errorf("with the lock held: %v, want ErrLocked naming the lock file", err)
	}
	if after := workspaceTree(t, s.root); !maps.Equal(before, after) {
		t.Errorf("it wrote without the lock: %v", after)
	}

	// Once it is free the same call is carried out, and leaves it free.
	release()
	s.lock.wait = lockWait
	if err := write(s, folder); err != nil {
		t.Fatal(err)
	}
	if after := workspaceTree(t, s.root); maps.Equal(before, after) {
		t.Error("the call changes nothing, so this test shows nothing")
	}
	hold(t, s.root)()
}

func TestReadersNeitherWaitForTheLockNorMakeIt(t *testing.T) {
	t.Parallel()
	read := func(t *testing.T, s *Store, folder string) {
		t.Helper()
		apps, err := s.Scan()
		if err != nil || len(apps) != 2 {
			t.Errorf("Scan = %v, %v", apps, err)
		}
		if broken, err := s.BrokenFolders(); err != nil || len(broken) != 0 {
			t.Errorf("BrokenFolders = %v, %v", broken, err)
		}
		if cvs, err := s.CVs(); err != nil || len(cvs) != 1 {
			t.Errorf("CVs = %v, %v", cvs, err)
		}
		if tracks, err := s.Tracks(); err != nil || len(tracks) != 2 {
			t.Errorf("Tracks = %v, %v", tracks, err)
		}
		if _, err := s.ReadDocument(folder, "resume.md"); err != nil {
			t.Error(err)
		}
		if _, err := s.Attached(resumeSlot(folder)); err != nil {
			t.Error(err)
		}
		if _, err := s.Settings(); err != nil {
			t.Error(err)
		}
	}
	s, folder := lockBench(t)
	read(t, s, folder)
	if _, err := os.Lstat(s.lock.path); !os.IsNotExist(err) {
		t.Errorf("a reader made the lock file: %v", err)
	}
	s.lock.wait = 0
	defer hold(t, s.root)()
	read(t, s, folder)
}

func TestTheLockFileIsPrivateAndEmpty(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	if err := s.EnsureNotes(folder); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(s.lock.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatalf("lock = %v, %v", info, err)
	}
	// Windows ignores Unix permissions; private Workspace files are #533.
	if runtime.GOOS != "windows" && info.Mode() != privateFileMode {
		t.Errorf("lock mode = %v", info.Mode())
	}
}

// A writer called by another, as a move calls the record's writer, does not wait for itself.
func TestAChangeWritesThroughTheStoreItIsGiven(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	s.lock.wait = 30 * time.Millisecond
	err := s.Exclusively(t.Context(), func(tx *Store) error {
		if err := tx.WriteDocument(folder, resumeFile, []byte("# Revised\n")); err != nil {
			return err
		}
		return tx.KeepingPrevious(nil).Exclusively(t.Context(), func(tx *Store) error {
			if err := s.EnsureNotes(folder); !errors.Is(err, ErrLocked) {
				t.Errorf("a write around the change: %v, want ErrLocked", err)
			}
			return only(tx.Move(folder, "Draft", lockDay))
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	hold(t, s.root)()
}

// What change returns, or a panic in it, leaves the lock free.
// Closing the Store waits for a write that waits for another program, and takes no more.
func TestCloseWaitsForAWriteInProgress(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	release := hold(t, s.root)
	wrote, closed := make(chan error, 1), make(chan error, 1)
	go func() { wrote <- s.WriteDocument(folder, "resume.md", []byte("late")) }()
	for len(s.lock.turn) == 0 { // the write asks for the file next
		time.Sleep(time.Millisecond)
	}
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("Close returned with a write in progress: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := s.WriteDocument(folder, "resume.md", []byte("too late")); !errors.Is(err, errClosed) {
		t.Errorf("a write while closing = %v, want errClosed", err)
	}
	release()
	if err := errors.Join(<-wrote, <-closed); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(folder, "resume.md")); err != nil || string(got) != "late" {
		t.Errorf("resume.md = %q, %v; want the write that was in progress", got, err)
	}
}

// Another program that never lets go of the lock holds up the end of this one once, however
// many writes are left.
func TestEndingWaitsForALostLockOnce(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	defer hold(t, s.root)()
	s.lock.wait = 50 * time.Millisecond
	s.Ending()
	if err := s.WriteDocument(folder, "resume.md", []byte("x")); !errors.Is(err, ErrLocked) {
		t.Fatalf("write = %v, want ErrLocked", err)
	}
	s.lock.wait = time.Hour
	if err := s.WriteDocument(folder, "resume.md", []byte("x")); !errors.Is(err, ErrLocked) {
		t.Errorf("the next write = %v, want ErrLocked at once", err)
	}
}

// A write already queued behind the one that waits in vain is refused with it, and not let
// through when its turn comes. Time in the bubble moves only when both writers are blocked, so
// the second is known to be queued before the first gives up.
func TestEndingRefusesAWriteQueuedBehindALostLock(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		l := newWorkspaceLock(root)
		l.ending = true
		var first *os.File
		l.try = func(f *os.File) error { // called by the writer whose turn it is
			if first == nil {
				first = f
			}
			if f == first {
				return errLockHeld
			}
			return nil // the other program lets go just after the first gives up
		}
		ended := make(chan error, 2)
		take := func() {
			release, err := l.take(t.Context())
			if err == nil {
				release()
			}
			ended <- err
		}
		go take()
		synctest.Wait() // it has the turn, and waits for the file
		l.wait *= 2     // the second still has time left when its turn comes
		go take()
		synctest.Wait() // it waits for the turn
		if len(l.turn) != 1 || len(ended) != 0 {
			t.Fatalf("turn taken %d, ended %d; want both writers waiting", len(l.turn), len(ended))
		}
		for range 2 {
			if err := <-ended; !errors.Is(err, ErrLocked) {
				t.Errorf("write = %v, want ErrLocked", err)
			}
		}
	})
}

// Closing the Store a change was given would shut the database the change is using.
func TestCloseIsRefusedInsideAChange(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	err := s.Exclusively(t.Context(), func(held *Store) error {
		if err := held.Close(); !errors.Is(err, errCloseInside) {
			t.Errorf("Close = %v, want errCloseInside", err)
		}
		return held.AddTrack("Robotics")
	})
	if err != nil {
		t.Errorf("the change after the refused Close: %v", err)
	}
}

func TestTheLockIsGivenBackHoweverAChangeEnds(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	want := errors.New("no")
	if err := s.Exclusively(t.Context(), func(*Store) error { return want }); !errors.Is(err, want) {
		t.Errorf("Exclusively = %v", err)
	}
	hold(t, s.root)()
	func() {
		defer func() { _ = recover() }()
		_ = s.Exclusively(t.Context(), func(*Store) error { panic("no") })
	}()
	hold(t, s.root)()
}

func TestACancelledWaitEndsAtOnce(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"before", "behind another program", "behind this one"} {
		t.Run(when, func(t *testing.T) {
			s, _ := lockBench(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch when {
			case "before":
				cancel()
			case "behind this one":
				s.lock.turn <- struct{}{}
				defer func() { <-s.lock.turn }()
			default:
				defer hold(t, s.root)()
			}
			time.AfterFunc(20*time.Millisecond, cancel)
			// The lock's own limit is far off, so only the cancel can end this.
			s.lock.wait = time.Hour
			err := s.Exclusively(ctx, func(*Store) error { t.Error("change ran"); return nil })
			if !errors.Is(err, context.Canceled) || errors.Is(err, ErrLocked) || !strings.Contains(err.Error(), lockFile) {
				t.Errorf("Exclusively = %v", err)
			}
		})
	}
}

// Nothing is made, opened or locked through a link, and a thing that is no file cannot be waited on.
func TestALockPathThatIsNoFileRefusesTheWrite(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "elsewhere")
	for name, plant := range map[string]func(path string) error{
		"a link to nothing": func(p string) error { return os.Symlink(outside, p) },
		"a link to a file": func(p string) error {
			if err := os.WriteFile(p+"-file", nil, privateFileMode); err != nil {
				return err
			}
			return os.Symlink(p+"-file", p)
		},
		"a folder": func(p string) error { return os.Mkdir(p, privateDirMode) },
		"a pipe":   plantPipe,
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := lockBench(t)
			if err := plant(s.lock.path); errors.Is(err, errors.ErrUnsupported) {
				t.Skip("this system puts no pipe in a folder")
			} else if err != nil {
				t.Fatal(err)
			}
			before := workspaceTree(t, s.root)
			err := s.EnsureNotes(folder)
			if err == nil || errors.Is(err, ErrLocked) || !strings.Contains(err.Error(), s.lock.path) {
				t.Errorf("a write = %v, want a refusal naming the lock", err)
			}
			if strings.HasPrefix(name, "a link") != errors.Is(err, ErrLinked) {
				t.Errorf("a write = %v", err)
			}
			if !maps.Equal(before, workspaceTree(t, s.root)) {
				t.Error("it wrote")
			}
			if _, err := os.Lstat(outside); !os.IsNotExist(err) {
				t.Errorf("a file was made through the link: %v", err)
			}
		})
	}
}

// A link put there just after the look at the path is not followed by the open. Wherever the
// link leads, nothing there is made, locked or changed.
func TestALinkThatAppearsAfterTheLookIsNotFollowed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ there, target bool }{
		"in place of the file, to a file": {true, true},
		"in place of the file, to none":   {true, false},
		"where no file was, to a file":    {false, true},
		"where no file was, to none":      {false, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := lockBench(t)
			if tc.there {
				if err := os.WriteFile(s.lock.path, nil, privateFileMode); err != nil {
					t.Fatal(err)
				}
			}
			// The target is the lock of another Workspace, which is held: a writer that asks for
			// the lock of what the link leads to waits in vain, and says so.
			other := t.TempDir()
			target := filepath.Join(other, lockFile)
			if tc.target {
				if err := os.WriteFile(target, []byte("mine"), privateFileMode); err != nil {
					t.Fatal(err)
				}
				defer hold(t, other)()
			}
			swapped := false
			s.lock.looked = func() {
				if swapped {
					return
				}
				swapped = true
				if tc.there {
					if err := os.Remove(s.lock.path); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(target, s.lock.path); err != nil {
					t.Fatal(err)
				}
			}
			s.lock.wait = 200 * time.Millisecond
			err := s.Exclusively(t.Context(), func(*Store) error { t.Error("the change ran"); return nil })
			if !swapped {
				t.Fatal("the lock was opened without a call of looked between the look and the open, so this test shows nothing")
			}
			if err == nil || errors.Is(err, ErrLocked) || !strings.Contains(err.Error(), s.lock.path) {
				t.Errorf("a write = %v, want a refusal naming the lock", err)
			}
			info, err := os.Lstat(target)
			if tc.target != (err == nil) {
				t.Fatalf("the file outside the Workspace: %v", err)
			}
			if tc.target && info.Size() != int64(len("mine")) {
				t.Errorf("the file outside the Workspace was changed: %v", info)
			}
		})
	}
}

// holdEnv is the Workspace whose lock a run of this test binary is to hold.
const holdEnv = "ROLECALL_TEST_HOLD_LOCK"

// TestHoldTheLockInAProcessOfItsOwn is no test: it is the other program of the one below.
func TestHoldTheLockInAProcessOfItsOwn(t *testing.T) {
	t.Parallel()
	root := os.Getenv(holdEnv)
	if root == "" {
		t.Skip("run by TestAKilledProgramLeavesTheWorkspaceUnlocked")
	}
	hold(t, root)
	fmt.Println("held")
	time.Sleep(time.Minute)
}

func TestAKilledProgramLeavesTheWorkspaceUnlocked(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	holder := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHoldTheLockInAProcessOfItsOwn$")
	holder.Env = append(os.Environ(), holdEnv+"="+s.root)
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "held\n" {
		t.Fatalf("the other program said %q, %v", line, err)
	}
	s.lock.wait = 30 * time.Millisecond
	if err := s.EnsureNotes(folder); !errors.Is(err, ErrLocked) {
		t.Errorf("a write while another program has the lock: %v", err)
	}
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()
	s.lock.wait = lockWait
	if err := s.EnsureNotes(folder); err != nil {
		t.Errorf("a write after it was killed: %v", err)
	}
}

// A lock that could not be asked for is not the lock being free.
func TestALockThatFailsRefusesTheWrite(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	s.lock.try = func(*os.File) error { return syscall.EIO }
	before := workspaceTree(t, s.root)
	if err := s.WriteDocument(folder, "notes.md", []byte("x")); !errors.Is(err, syscall.EIO) || !strings.Contains(err.Error(), lockFile) {
		t.Errorf("a lock that failed: %v", err)
	}
	if !maps.Equal(before, workspaceTree(t, s.root)) {
		t.Error("it wrote")
	}
}

// Every writer is refused on a disk that cannot lock, and leaves every file as it was.
func TestEveryWriterIsRefusedOnADiskThatCannotLock(t *testing.T) {
	t.Parallel()
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			s, folder := lockBench(t)
			prepare(t, s, name, folder)
			before := workspaceTree(t, s.root)
			defer SimulateDiskWithoutLocks(s.root)()
			if err := write(s, folder); !errors.Is(err, ErrCannotLock) {
				t.Errorf("write = %v, want ErrCannotLock", err)
			}
			if !maps.Equal(before, workspaceTree(t, s.root)) {
				t.Error("it changed the Workspace")
			}
		})
	}
}

// The caller cancels, or the time limit passes, while the lock file is being opened: the lock
// is then free to take, and the change must still not run.
func TestAChangeIsNotMadeOnceTheWaitHasEndedWhileTheLockWasOpened(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		noLocks bool
		late    bool
		want    error
	}{
		{"cancelled", false, false, context.Canceled},
		{"past the time limit", false, true, ErrLocked},
		{"cancelled, on a disk without locks", true, false, context.Canceled},
		{"past the time limit, on a disk without locks", true, true, ErrLocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := lockBench(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.noLocks {
				s.lock.try = func(*os.File) error { return errNoLocks }
			}
			s.lock.looked = func() {
				if tc.late {
					time.Sleep(2 * s.lock.wait)
				} else {
					cancel()
				}
			}
			if tc.late {
				s.lock.wait = 100 * time.Millisecond
			}
			before := workspaceTree(t, s.root)
			err := s.Exclusively(ctx, func(held *Store) error {
				t.Error("the change ran")
				return held.AddTrack("Robotics")
			})
			if !errors.Is(err, tc.want) {
				t.Errorf("Exclusively = %v, want %v", err, tc.want)
			}
			if !maps.Equal(before, workspaceTree(t, s.root)) {
				t.Error("it wrote")
			}
			// The lock and this program's turn are both free again.
			s.lock.looked, s.lock.try, s.lock.wait = nil, tryLock, lockWait
			hold(t, s.root)()
			if err := s.AddTrack("Next"); err != nil {
				t.Error(err)
			}
		})
	}
}

// Someone deletes the lock file, or puts another there, while a writer waits for it: the
// writer's lock on the old file would keep no one out.
func TestALockFileThatWasDeletedIsNotTheLock(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	release := hold(t, s.root)
	defer release()
	if runtime.GOOS == "windows" {
		// Windows may refuse to delete a file that is open, so then it cannot happen.
		if err := os.Remove(s.lock.path); err != nil {
			return
		}
	}
	asked := 0
	s.lock.try = func(f *os.File) error {
		if asked++; asked == 1 {
			if err := os.Remove(s.lock.path); err != nil {
				t.Fatal(err)
			}
			return nil // as if the holder of the deleted file had just ended
		}
		return tryLock(f)
	}
	err := s.Exclusively(t.Context(), func(*Store) error {
		other, err := Open(s.root)
		if err != nil {
			return err
		}
		t.Cleanup(func() { _ = other.Close() })
		other.lock.wait = 30 * time.Millisecond
		if _, err := other.lock.take(t.Context()); !errors.Is(err, ErrLocked) {
			t.Errorf("another writer = %v, want it kept out", err)
		}
		return nil
	})
	if err != nil || asked != 2 {
		t.Errorf("Exclusively = %v after asking %d times", err, asked)
	}
}

// Programs that write without a break each get their turns: none is left waiting while the
// others come back time after time. No order among them is promised, so what is counted is
// how many writes of the others pass one that waits, and the bound is far above the few that
// a stall of this machine could let by.
func TestNoProgramWaitsLongWhileOthersKeepWriting(t *testing.T) {
	t.Parallel()
	first, _ := lockBench(t)
	stores := []*Store{first}
	for range 2 {
		s, err := Open(first.Root())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		stores = append(stores, s)
	}
	for _, s := range stores {
		// Slow to look again once it has found the lock had, as on a busy machine: it then has
		// next to no chance of finding it free between two writes of one that takes it straight
		// back.
		s.lock.try = func(f *os.File) error {
			err := tryLock(f)
			if errors.Is(err, errLockHeld) {
				time.Sleep(30 * time.Millisecond) // well within yieldFor
			}
			return err
		}
	}
	const turns, bound = 12, 30
	var written atomic.Int64 // writes made, by all
	var unserved atomic.Int64
	var tooLong atomic.Bool
	unserved.Store(int64(len(stores)))
	var wg sync.WaitGroup
	for _, s := range stores {
		wg.Go(func() {
			// It goes on writing until the others have had their turns too.
			for made := 0; unserved.Load() > 0 && !tooLong.Load(); {
				asked := written.Load()
				err := s.Exclusively(t.Context(), func(*Store) error {
					if passed := written.Load() - asked; passed > bound && tooLong.CompareAndSwap(false, true) {
						t.Errorf("%d writes of others passed one that was waiting", passed)
					}
					written.Add(1)
					time.Sleep(5 * time.Millisecond)
					return nil
				})
				if err != nil {
					t.Error(err)
					tooLong.Store(true)
					return
				}
				if made++; made == turns {
					unserved.Add(-1)
				}
			}
		})
	}
	wg.Wait()
}

// A place in line only orders those who wait. One that is never given up, as by a program
// that keeps a lock of its own on it, delays a write and does not refuse it.
func TestAPlaceInLineThatIsNeverGivenUpRefusesNoWrite(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	s.lock.wait = time.Second
	release := takePlace(t, s)
	defer release()
	ran := false
	if err := s.Exclusively(t.Context(), func(*Store) error { ran = true; return nil }); err != nil || !ran {
		t.Errorf("ran %v, err %v", ran, err)
	}
}

func TestACancelledWaitInLineEndsAtOnce(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	release := takePlace(t, s)
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	began := time.Now()
	err := s.Exclusively(ctx, func(*Store) error { t.Error("the change ran"); return nil })
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > lockWait/2-time.Second {
		t.Errorf("after %v: %v", time.Since(began), err)
	}
}

// takePlace stands a program that is first in line for s's lock.
func takePlace(t *testing.T, s *Store) (release func()) {
	t.Helper()
	f, err := s.lock.open()
	if err != nil {
		t.Fatal(err)
	}
	try, leave := openPlace(f)
	if err := try(); err != nil {
		t.Fatal(err)
	}
	return func() { leave(); _ = f.Close() }
}

// lateContext has a deadline that has passed and has not been told, as on a computer that stalled.
type lateContext struct {
	context.Context
	end time.Time
}

func (c lateContext) Deadline() (time.Time, bool) { return c.end, true }

// A caller's own time limit stops its write and no other: only a wait in vain for the lock
// refuses the next one while Rolecall is closing.
func TestACallersPassedLimitDoesNotRefuseTheNextWrite(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	s.Ending()
	// The deadline passes while the lock file is opened. A Context of another type is told of it
	// only by the clock.
	ctx := lateContext{t.Context(), time.Now().Add(50 * time.Millisecond)}
	s.lock.looked = func() { time.Sleep(100 * time.Millisecond) }
	err := s.Exclusively(ctx, func(*Store) error { t.Error("the change ran"); return nil })
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrLocked) {
		t.Errorf("Exclusively = %v, want the caller's own limit", err)
	}
	s.lock.looked = nil
	if err := s.AddTrack("Next"); err != nil {
		t.Error(err)
	}
}
