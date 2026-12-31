package upgrade

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Some things are only lost when an Owner acts: restoring what was deleted, or sending what
// was prepared. Each is done here on a disposable copy of the Workspace, with the product's
// own functions, and what comes of it is compared with the original. Nothing is sent: a
// submission only records what the Owner says happened.

// copyWorkspace copies the Workspace at root, keeping each file's time, which says whether
// what was made from a draft still counts.
func copyWorkspace(root, dest string) error {
	if err := os.CopyFS(dest, os.DirFS(root)); err != nil {
		return err
	}
	return filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		return os.Chtimes(filepath.Join(dest, rel), info.ModTime(), info.ModTime())
	})
}

// onACopy calls act with a copy of the Workspace at root, opened as Rolecall opens it.
func onACopy(root string, act func(*store.Store) []string) (found []string) {
	dir, err := os.MkdirTemp("", "rolecall-acted-*")
	if err != nil {
		return []string{err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	dest := filepath.Join(dir, "workspace")
	if err := copyWorkspace(root, dest); err != nil {
		return []string{err.Error()}
	}
	s, err := store.OpenWorkspace(dest)
	if err != nil {
		return []string{"V1 cannot open a copy of the Workspace: " + err.Error()}
	}
	defer func() {
		if err := s.Close(); err != nil {
			found = append(found, err.Error())
		}
	}()
	return act(s)
}

// strict decodes JSON, refusing a key into does not have.
func strict(data []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(into)
}

type keptFile struct {
	Name string `json:"name"`
	At   int64  `json:"at"`
	Data []byte `json:"data"`
}

// actedDifferences restores every deleted item and compares it with what the old database
// kept of it, and then carries each pending submission to its end, as an Owner who saw the
// employer take it would, and compares what is recorded as sent with what was prepared. One
// copy serves both, as neither touches what the other reads. An edit and its Undo have a copy
// of their own, from editedAndUndone.
func actedDifferences(original Original, root string) []string {
	found := editedAndUndone(root)
	if len(original.deleted) == 0 && len(original.submissions) == 0 {
		return found
	}
	return append(found, onACopy(root, func(s *store.Store) []string {
		var found []string
		for _, pending := range original.submissions {
			if err := send(s, pending); err != nil {
				found = append(found, fmt.Sprintf("the submission of %s cannot go on: %v", pending.folder, err))
			}
		}
		for _, item := range original.deleted {
			if err := restore(s, item); err != nil {
				found = append(found, fmt.Sprintf("restoring the deleted %s %q: %v", item.kind, item.name, err))
			}
		}
		return found
	})...)
}

// editedAndUndone edits every Application on a disposable copy, as the Desktop Edit does, then
// puts each edit back as its Undo does. What Rolecall shows afterwards must be what it showed
// before. The edit's own entry in an Application's history is the one change allowed: it is
// kept on purpose, and Undo never removes it.
func editedAndUndone(root string) (found []string) {
	dir, err := os.MkdirTemp("", "rolecall-edited-*")
	if err != nil {
		return []string{err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	dest := filepath.Join(dir, "workspace")
	if err := copyWorkspace(root, dest); err != nil {
		return []string{err.Error()}
	}
	was, err := shownFacts(dest)
	if err != nil {
		return []string{"V1 cannot read a copy of the Workspace: " + err.Error()}
	}
	s, err := store.OpenWorkspace(dest)
	if err != nil {
		return []string{"V1 cannot open a copy of the Workspace: " + err.Error()}
	}
	apps, err := s.Scan()
	if err != nil {
		return append(found, errors.Join(err, s.Close()).Error())
	}
	for _, a := range apps {
		rel, _ := filepathRel(s.Root(), a.Folder)
		for _, ad := range []bool{false, true} {
			if err := editAndUndo(s, a.Folder, rel, ad); err != nil {
				found = append(found, fmt.Sprintf("an edit of %s and its Undo, new job ad %v: %v", rel, ad, err))
			}
		}
	}
	if err := s.Close(); err != nil {
		return append(found, err.Error())
	}
	now, err := shownFacts(dest)
	if err != nil {
		return append(found, "V1 cannot read the copy after the round trip: "+err.Error())
	}
	for _, name := range slices.Sorted(maps.Keys(merged(was, now))) {
		a, b := was[name], now[name]
		if a == b || (kind(name) == "history" && strings.HasPrefix(b, a)) {
			continue
		}
		found = append(found, fmt.Sprintf("after an edit and its Undo, V1 shows %s as %s, was %s", name, shortened(b, a), shortened(a, b)))
	}
	return found
}

// editAndUndo makes one edit of the Application in folder and takes it back. As the Desktop
// does, it reads jd.md only when the edit replaces the ad: Undo has a way of its own for each.
func editAndUndo(s *store.Store, folder, rel string, ad bool) error {
	before, err := s.ReadEditFiles(folder, ad)
	if err != nil {
		return err
	}
	edit := store.ApplicationEdit{Fields: map[string]string{"location": "Edited and undone, " + rel}}
	if _, err := s.EditApplication(folder, edit, "round trip"); err != nil {
		return err
	}
	if ad {
		if err := s.ReplaceJD(folder, "A fictional job ad, edited and undone.", "full"); err != nil {
			return err
		}
	}
	after, err := s.ReadEditFiles(folder, ad)
	if err != nil {
		return err
	}
	sameMeta := store.EditFiles{Meta: after.Meta}.Same(store.EditFiles{Meta: before.Meta})
	sameAd := store.EditFiles{JD: after.JD, HasJD: true}.Same(store.EditFiles{JD: before.JD, HasJD: true})
	if sameMeta || ad && sameAd {
		return errors.New("the edit changed nothing, so the round trip shows nothing")
	}
	if err := s.PutEditBack(folder, before, after); err != nil {
		return err
	}
	now, err := s.ReadEditFiles(folder, ad)
	if err != nil {
		return err
	}
	if !now.Same(before) {
		return errors.New("the files are not as they were")
	}
	return nil
}

func restore(s *store.Store, item deleted) error {
	switch item.kind {
	case store.DeletedCV:
		return restoreCV(s, item)
	case store.DeletedCVFile:
		return restoreCVFile(s, item)
	case store.DeletedRole:
		return restoreRole(s, item)
	case store.DeletedTrack:
		return restoreTrack(s, item)
	}
	return errors.New("a kind of deleted item the comparison does not know")
}

func restoreCV(s *store.Store, item deleted) error {
	var kept struct {
		Text  keptFile   `json:"text"`
		Built []keptFile `json:"built"`
	}
	if err := strict(item.snapshot, &kept); err != nil {
		return err
	}
	path := filepath.Join(s.Root(), "cv", item.name+".md")
	was := store.Revision("")
	if now, err := os.ReadFile(path); err == nil {
		was = store.RevisionOf(now)
	}
	if _, err := s.RestoreDeleted(item.id, string(was)); err != nil {
		return err
	}
	want := map[string][]byte{path: kept.Text.Data}
	for _, built := range kept.Built {
		want[filepath.Join(s.Root(), "cv", "out", item.name, built.Name)] = built.Data
	}
	for name, data := range want {
		got, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, data) {
			return fmt.Errorf("%s came back with %d bytes, and held %d", filepath.Base(name), len(got), len(data))
		}
	}
	return nil
}

func restoreCVFile(s *store.Store, item deleted) error {
	var kept keptFile
	if err := strict(item.snapshot, &kept); err != nil {
		return err
	}
	now, err := s.Attached(store.CVSlot())
	if err != nil {
		return err
	}
	if _, err := s.RestoreDeleted(item.id, now.Version()); err != nil {
		return err
	}
	file, held, err := s.OpenAttached(store.CVSlot())
	if err != nil {
		return err
	}
	data, err := io.ReadAll(file)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if held.Name != kept.Name || !bytes.Equal(data, kept.Data) {
		return fmt.Errorf("came back as %q with %d bytes, and was %q with %d", held.Name, len(data), kept.Name, len(kept.Data))
	}
	return nil
}

func restoreRole(s *store.Store, item deleted) error {
	var kept struct {
		Track      string   `json:"track"`
		Position   int      `json:"position"`
		Attributes string   `json:"attributes"`
		Titles     []string `json:"titles"`
		Catalogue  string   `json:"catalogue"`
	}
	if err := strict(item.snapshot, &kept); err != nil {
		return err
	}
	if _, err := s.RestoreDeleted(item.id, ""); err != nil {
		return err
	}
	want := map[string]any{}
	if err := json.Unmarshal([]byte(kept.Attributes), &want); err != nil {
		return err
	}
	want["track"], want["titles"] = kept.Track, kept.Titles
	roles, err := s.TargetRoles()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(roles, func(r store.TargetRole) bool { return r.ID == item.name })
	if i < 0 {
		return errors.New("it did not come back")
	}
	if i != min(kept.Position, len(roles)-1) {
		return fmt.Errorf("it came back at position %d, and was at %d", i, kept.Position)
	}
	roles[i].Revision = ""
	return sameJSON(roles[i], want)
}

func sameJSON(got, want any) error {
	a, err := json.Marshal(got)
	if err != nil {
		return err
	}
	b, err := json.Marshal(want)
	if err != nil {
		return err
	}
	if canonical(a) != canonical(b) {
		return fmt.Errorf("came back as %s, and was %s", canonical(a), canonical(b))
	}
	return nil
}

func restoreTrack(s *store.Store, item deleted) error {
	// A Track snapshot with search settings, skipped ads or roles is refused until this
	// compares them.
	var kept struct {
		Name        string `json:"name"`
		Position    int    `json:"position"`
		Revision    int64  `json:"revision"`
		Paused      bool   `json:"paused"`
		Positioning *struct {
			Emphasis     string `json:"emphasis"`
			Tone         string `json:"tone"`
			Restrictions string `json:"restrictions"`
			Revision     int64  `json:"revision"`
		} `json:"positioning"`
	}
	if err := strict(item.snapshot, &kept); err != nil {
		return err
	}
	if _, err := s.RestoreDeleted(item.id, ""); err != nil {
		return err
	}
	tracks, err := s.Tracks()
	if err != nil {
		return err
	}
	if i := slices.Index(tracks, kept.Name); i != min(kept.Position, len(tracks)-1) {
		return fmt.Errorf("it came back at position %d of %q, and was at %d", i, tracks, kept.Position)
	}
	paused, err := s.PausedTracks()
	if err != nil {
		return err
	}
	if paused[kept.Name] != kept.Paused {
		return fmt.Errorf("it came back paused=%v", paused[kept.Name])
	}
	if p := kept.Positioning; p != nil {
		got, err := s.TrackPositioning(kept.Name)
		if err != nil {
			return err
		}
		if got.Emphasis != p.Emphasis || got.Tone != p.Tone || got.Restrictions != p.Restrictions {
			return fmt.Errorf("its positioning came back as %q, %q, %q", got.Emphasis, got.Tone, got.Restrictions)
		}
	}
	return nil
}

func send(s *store.Store, pending submission) error {
	folder := filepath.Join(s.Root(), filepath.FromSlash(pending.folder))
	step := func(request store.SubmissionRequest, want string) error {
		request.Attempt = pending.attempt
		got, err := s.BrowserSubmission(folder, request)
		if err == nil && got.State != want {
			err = fmt.Errorf("%s left it %q", request.Action, got.State)
		}
		return err
	}
	if pending.state == store.SubmissionPrepared {
		if err := step(store.SubmissionRequest{Action: "approve", Approved: true}, "submit_once"); err != nil {
			return err
		}
	}
	if err := step(store.SubmissionRequest{Action: "confirm", Confirmed: true}, "applied"); err != nil {
		return err
	}
	a, err := s.ScanFolder(folder)
	if err != nil {
		return err
	}
	if a.Status != store.StatusApplied {
		return fmt.Errorf("its Status is %q after it was sent", a.Status)
	}
	sent, err := s.SentCopy(folder)
	if err != nil || sent == nil {
		return errors.Join(err, errors.New("nothing is recorded as sent"))
	}
	got := map[string]string{}
	for _, file := range sent.Files {
		if !strings.HasPrefix(file.Path, "sent/out/") {
			continue
		}
		open, _, err := s.OpenKept(folder, file.Path)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(open)
		if err := errors.Join(err, open.Close()); err != nil {
			return err
		}
		got[file.Path] = sum(data)
	}
	return errors.Join(differences(differs("sent file", pending.files, got))...)
}

func differences(found []string) []error {
	var errs []error
	for _, d := range found {
		errs = append(errs, errors.New(d))
	}
	return errs
}
