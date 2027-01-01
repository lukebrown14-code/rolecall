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
	"time"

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
// puts each edit back as its Undo does: first without a new job ad and then with one, as Undo
// has a way of its own for each. After the edits V1 must show what the edits say and nothing else
// changed, and after the Undos what it showed before. Only an Application's history grows, by the
// entries each edit makes, which must hold what it replaced: Undo keeps them.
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
	grown := map[string][]string{}
	for _, ad := range []bool{false, true} {
		var edits []oneEdit
		problems, err := onEach(dest, func(s *store.Store, folder, rel string) error {
			done, err := edited(s, was, folder, rel, ad)
			if err == nil {
				edits = append(edits, done)
			}
			return err
		})
		found = append(found, problems...)
		if err != nil {
			return append(found, err.Error())
		}
		want := maps.Clone(was)
		for _, e := range edits {
			maps.Copy(want, e.shows)
			for name, line := range e.kept {
				grown[name] = append(grown[name], line)
			}
		}
		found = append(found, changed(dest, "an edit", want, grown)...)

		problems, err = onEach(dest, func(s *store.Store, folder, rel string) error {
			at := slices.IndexFunc(edits, func(e oneEdit) bool { return e.rel == rel })
			if at < 0 {
				return nil // its edit failed, and is reported
			}
			return undone(s, folder, edits[at], ad)
		})
		found = append(found, problems...)
		if err != nil {
			return append(found, err.Error())
		}
		// Undo writes the job ad itself, so the history notes the text it finds back in place.
		for _, e := range edits {
			if name := e.rel + "/jd.md"; ad && was["document/"+name] != "" {
				grown["history/"+name] = append(grown["history/"+name], entry("Unknown", "Existing file or external edit", "at", "", was["document/"+name]))
			}
		}
		found = append(found, changed(dest, "an edit and its Undo", was, grown)...)
	}
	return found
}

// oneEdit is an edit of the Application at rel: its files before and after, the facts it asked for,
// and the entry it adds to each history, without its time.
type oneEdit struct {
	rel           string
	before, after store.EditFiles
	shows         facts
	kept          map[string]string
}

// onEach calls act with every Application of the Workspace at root, and returns what failed.
func onEach(root string, act func(s *store.Store, folder, rel string) error) (found []string, err error) {
	s, err := store.OpenWorkspace(root)
	if err != nil {
		return nil, fmt.Errorf("V1 cannot open a copy of the Workspace: %w", err)
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	apps, err := s.Scan()
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		rel, err := filepathRel(s.Root(), a.Folder)
		if err != nil {
			return found, err
		}
		if err := act(s, a.Folder, rel); err != nil {
			found = append(found, fmt.Sprintf("an edit of %s and its Undo: %v", rel, err))
		}
	}
	return found, nil
}

// changed is what V1 shows of the Workspace at root that is not as want has it, with the entries
// of grown added to the histories.
func changed(root, after string, want facts, grown map[string][]string) (found []string) {
	now, err := shownFacts(root)
	if err != nil {
		return []string{"V1 cannot read the copy after " + after + ": " + err.Error()}
	}
	names := merged(want, now)
	for name := range grown {
		names[name] = "" // a first entry that was never made is in neither
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		a, b := want[name], now[name]
		if len(grown[name]) > 0 && strings.HasPrefix(b, a) {
			a, b = strings.Join(grown[name], "\n"), untimed(b[len(a):])
		}
		if a != b {
			found = append(found, fmt.Sprintf("after %s, V1 shows %s as %s, not %s", after, name, shortened(b, a), shortened(a, b)))
		}
	}
	return found
}

// untimed is history entries without the time each was made, which must be one.
func untimed(entries string) string {
	lines := strings.Split(strings.TrimSuffix(entries, "\n"), "\n")
	for i, line := range lines {
		var values []any
		if json.Unmarshal([]byte(line), &values) != nil || len(values) != 5 {
			continue
		}
		at, _ := values[2].(string)
		if _, err := time.Parse(time.RFC3339Nano, at); err == nil {
			values[2] = "at"
			lines[i] = entry(values...)
		}
	}
	return strings.Join(lines, "\n")
}

const (
	editedAd           = "A fictional job ad, edited and undone."
	editedCompleteness = "full"
)

// edited makes one edit of the Application in folder. As the Desktop does, it reads jd.md only
// when the edit replaces the ad. was is what V1 showed before, and so what the history must keep.
func edited(s *store.Store, was facts, folder, rel string, ad bool) (e oneEdit, err error) {
	e = oneEdit{rel: rel, shows: facts{}, kept: map[string]string{}}
	if e.before, err = s.ReadEditFiles(folder, ad); err != nil {
		return e, err
	}
	location := "Edited and undone, " + rel
	if _, err = s.EditApplication(folder, store.ApplicationEdit{Fields: map[string]string{"location": location}}, "round trip"); err != nil {
		return e, err
	}
	e.shows.set(location, "application", rel, "location")
	replaced, err := json.Marshal(map[string]any{"fields": map[string]string{"location": was["application/"+rel+"/location"]}})
	if err != nil {
		return e, err
	}
	e.kept["history/"+rel+"/record.json"] = entry("Owner", "round trip", "at", "", canonical(replaced))
	if ad {
		if err = s.ReplaceJD(folder, editedAd, editedCompleteness); err != nil {
			return e, err
		}
		e.shows.set(editedCompleteness, "application", rel, "jd_completeness")
		now := sum([]byte(editedAd + "\n"))
		e.shows.set(now, "document", rel, "jd.md")
		// This history holds each text the ad has had, so the one replaced is in it already.
		if replaced := was["document/"+rel+"/jd.md"]; !strings.Contains(was["history/"+rel+"/jd.md"], replaced) {
			return e, errors.New("the job ad it replaces is not in the history")
		}
		e.kept["history/"+rel+"/jd.md"] = entry("Owner", "Edited", "at", "", now)
	}
	e.after, err = s.ReadEditFiles(folder, ad)
	return e, err
}

// undone takes the edit back, and is an error unless its files are as they were.
func undone(s *store.Store, folder string, e oneEdit, ad bool) error {
	if err := s.PutEditBack(folder, e.before, e.after); err != nil {
		return err
	}
	now, err := s.ReadEditFiles(folder, ad)
	if err != nil {
		return err
	}
	if !now.Same(e.before) {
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
	case store.DeletedSource:
		return restoreSource(s, item)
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
	// A Track snapshot with search settings or roles is refused until this compares them.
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
		// v0.11 kept only the key and the reason.
		Skips []struct {
			AdKey               string `json:"ad_key"`
			Reason              string `json:"reason"`
			Title               string `json:"title"`
			Company             string `json:"company"`
			URL                 string `json:"url"`
			Date                string `json:"date"`
			PreferencesRevision string `json:"preferences_revision"`
		} `json:"skips"`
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
	listed, err := s.SkippedAds(kept.Name)
	if err != nil {
		return err
	}
	want, got := map[string]string{}, map[string]string{}
	for _, ad := range kept.Skips {
		want[ad.AdKey] = entry(ad.Reason, ad.Title, ad.Company, ad.URL, ad.Date, ad.PreferencesRevision)
	}
	for _, ad := range listed {
		got[ad.AdKey] = skipEntry(ad)
	}
	return errors.Join(differences(differs("skipped ad", want, got))...)
}

func restoreSource(s *store.Store, item deleted) error {
	var kept struct {
		Entry    string `json:"entry"`
		Position int    `json:"position"`
	}
	if err := strict(item.snapshot, &kept); err != nil {
		return err
	}
	if _, err := s.RestoreDeleted(item.id, ""); err != nil {
		return err
	}
	values, _, err := s.SettingValues()
	if err != nil {
		return err
	}
	var sources []json.RawMessage
	if err := json.Unmarshal(values["sources"], &sources); err != nil {
		return err
	}
	at := min(kept.Position, len(sources)-1)
	if at < 0 || canonical(sources[at]) != canonical([]byte(kept.Entry)) {
		return fmt.Errorf("%s is not at position %d of %s", kept.Entry, kept.Position, sources)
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
		revision, err := reviewed(s, folder, pending)
		if err != nil {
			return err
		}
		if err := step(store.SubmissionRequest{Action: "approve", Approved: true, FormRevision: revision}, "submit_once"); err != nil {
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
	if record := slices.ContainsFunc(sent.Files, func(f store.SentFile) bool { return f.Path == "sent/form-record.md" }); pending.form && !record {
		return errors.New("its form record is not kept with what was sent")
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

// reviewed is the revision of the form record an Owner approves. An attempt an older release
// prepared has none, so the client first saves the form with every prepared file attached.
func reviewed(s *store.Store, folder string, pending submission) (int64, error) {
	if pending.form {
		record, err := s.FormRecord(folder)
		return record.Revision, err
	}
	documents := []string{store.AttachedResume}
	if len(pending.files) > 1 {
		documents = append(documents, store.AttachedCoverLetter)
	}
	record, err := s.SaveFormRecord(folder, store.FormContent{URL: "https://jobs.example.test/apply"}, documents, 0)
	return record.Revision, err
}

func differences(found []string) []error {
	var errs []error
	for _, d := range found {
		errs = append(errs, errors.New(d))
	}
	return errs
}
