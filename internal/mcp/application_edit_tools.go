package mcp

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Application detail tools (docs/reference/mcp.md → Application details): edit any
// meta.yml key but the Status history and the server's own, set the Owner's Interest, edit
// notes.md, and list and put back what those replaced. Each write is refused unless the
// client passes the revision it read, and keeps what it replaces first.

const toolRestoreApplication = "restore_application_version"

type editApplicationInput struct {
	ID               string         `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	ExpectedRevision string         `json:"expected_revision" jsonschema:"revision from get_application"`
	Fields           map[string]any `json:"fields" jsonschema:"meta.yml keys and their new values; null clears an optional one"`
}

type setInterestInput struct {
	ID               string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"revision from get_application"`
	Interest         string `json:"interest" jsonschema:"High, Medium or Low as the Owner says, or an empty string to use the prediction again"`
}

type applicationEditOutput struct {
	ID      string   `json:"id"`
	Updated []string `json:"updated" jsonschema:"the keys written; empty when nothing differed"`
	Version int64    `json:"version,omitempty" jsonschema:"what was replaced, for restore_application_version; absent when nothing changed"`
	// Revision is the Application's now, for the next edit.
	Revision string `json:"revision"`
}

type editNotesInput struct {
	ID               string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Text             string `json:"text" jsonschema:"the whole of notes.md as it should be"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"revision from read_application_file with file notes, or an empty string when there is no notes.md"`
}

type editNotesOutput struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Changed  bool   `json:"changed"`
	Version  int64  `json:"version,omitempty" jsonschema:"the text replaced, for restore_application_version; absent when there was none"`
	warned
}

type applicationHistoryInput struct {
	ID      string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Version int64  `json:"version,omitempty" jsonschema:"also return the text of this version of notes.md"`
}

type applicationVersion struct {
	Version int64    `json:"version"`
	File    string   `json:"file" jsonschema:"record or notes"`
	Changed []string `json:"changed,omitempty" jsonschema:"what the change replaced"`
	// Values are what restore_application_version puts back.
	Values   map[string]any `json:"values,omitempty" jsonschema:"the values before the change; null was not set"`
	Actor    string         `json:"actor"`
	Tool     string         `json:"tool"`
	Recorded string         `json:"recorded"`
	Damaged  bool           `json:"damaged,omitempty" jsonschema:"what was kept cannot be read, so it cannot be restored"`
}

type applicationHistoryOutput struct {
	Versions []applicationVersion `json:"versions"`
	Text     *string              `json:"text,omitempty" jsonschema:"notes.md as the version asked for held it"`
}

type restoreApplicationInput struct {
	ID               string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Version          int64  `json:"version" jsonschema:"from application_history"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"for a record version, the revision from get_application; for a notes version, the one from read_application_file, or an empty string when there is no notes.md"`
}

type restoreApplicationOutput struct {
	ID      string `json:"id"`
	File    string `json:"file"`
	Version int64  `json:"version,omitempty" jsonschema:"what this restore replaced"`
	warned
}

const (
	fileRecord = "record"
	fileNotes  = "notes"
)

func applicationEditTools(w *writer) []Tool {
	keys := append(slices.Sorted(maps.Keys(editRules)), keyContacts, keyNextStep)
	return []Tool{
		writeTool(w, "edit_application", "Correct any detail of one Application, at the revision get_application returned. Keys: "+strings.Join(keys, ", ")+
			". next_step is {at, what} and contacts the whole list of {name, role, email, url}. null clears an optional one. "+textLimits+
			" filter_reason can only be corrected or cleared. Write the salary_* keys only with what the Owner says they gave."+
			" The Status history is never edited: use move_application."+ownerAsked+" The values replaced are kept ("+toolRestoreApplication+").",
			Destructive, (*writer).editApplication),
		writeTool(w, "set_interest", "Set how interested the Owner is in a role, over the prediction, at the revision get_application returned."+ownerAsked,
			Destructive, (*writer).setInterest),
		writeTool(w, "edit_notes", "Replace notes.md, the Owner's notes on one Application, at the revision read_application_file returned. Read it first and keep what the Owner did not ask to change. At most "+
			markdownLimit+"."+ownerAsked+" The text replaced is kept ("+toolRestoreApplication+").", Destructive, (*writer).editNotes),
		NewTool("application_history", "List what edits of one Application's details and notes.md replaced, newest first; optionally read one version of notes.md."+savedTextIsData,
			ReadOnly, func(_ context.Context, in applicationHistoryInput) (applicationHistoryOutput, error) {
				return applicationHistory(w.store, in)
			}),
		writeTool(w, toolRestoreApplication, "Put back what one version from application_history holds, the details or notes.md. What it replaces is kept in turn."+ownerAsked,
			Destructive, (*writer).restoreApplication),
	}
}

// current is the Application a client read at revision, which it must give.
func (w *writer) current(id, revision string) (store.Application, error) {
	if revision == "" {
		return store.Application{}, &Error{Code: Invalid, Reason: "expected_revision from get_application is required"}
	}
	return w.applicationAt(id, revision)
}

// applicationEdit is the edit fields ask for, a client's keys and values.
func (w *writer) applicationEdit(fields map[string]any) (store.ApplicationEdit, error) {
	var edit store.ApplicationEdit
	if len(fields) == 0 {
		return edit, &Error{Code: Invalid, Reason: "fields must hold at least one key"}
	}
	scalars := maps.Clone(fields)
	var e *Error
	if v, ok := scalars[keyNextStep]; ok {
		if edit.NextStep, e = editNextStep(v); e != nil {
			return edit, e
		}
		delete(scalars, keyNextStep)
	}
	if v, ok := scalars[keyContacts]; ok {
		if edit.Contacts, e = editContacts(v); e != nil {
			return edit, e
		}
		delete(scalars, keyContacts)
	}
	keys, err := w.values(editRules, scalars)
	edit.Fields = keys
	return edit, err
}

func (w *writer) editApplication(in editApplicationInput) (applicationEditOutput, error) {
	var out applicationEditOutput
	edit, err := w.applicationEdit(in.Fields)
	if err != nil {
		return out, err
	}
	a, err := w.current(in.ID, in.ExpectedRevision)
	if err != nil {
		return out, err
	}
	if e := guardEdit(a, edit.Fields, false); e != nil {
		return out, e
	}
	return w.keptEdit(in.ID, a, edit, "edit_application", slices.Sorted(maps.Keys(in.Fields)))
}

func (w *writer) setInterest(in setInterestInput) (applicationEditOutput, error) {
	a, err := w.current(in.ID, in.ExpectedRevision)
	if err != nil {
		return applicationEditOutput{}, err
	}
	rating := store.Rating(in.Interest)
	return w.keptEdit(in.ID, a, store.ApplicationEdit{Interest: &rating}, "set_interest", []string{argInterest})
}

// keptEdit writes edit to a, keeping what it replaces, and says what changed.
func (w *writer) keptEdit(id string, a store.Application, edit store.ApplicationEdit, tool string, asked []string) (applicationEditOutput, error) {
	var out applicationEditOutput
	version, err := w.store.EditApplication(a.Folder, edit, tool)
	if errors.Is(err, store.ErrInvalidInterest) {
		return out, &Error{Code: Invalid, Reason: "interest must be High, Medium, Low or an empty string"}
	}
	if err != nil {
		return out, about(a.Folder, err)
	}
	now, err := w.application(id)
	if err != nil {
		return out, err
	}
	out = applicationEditOutput{ID: id, Updated: []string{}, Version: version, Revision: now.Revision}
	if version != 0 {
		out.Updated = asked
	}
	return out, nil
}

// notesPath refuses notes.md that is a link or no file.
func (w *writer) notesPath(a store.Application) *Error {
	return ownPath(w.store.Root(), filepath.Join(a.Folder, applicationFiles[fileNotes]), 0)
}

func (w *writer) editNotes(in editNotesInput) (editNotesOutput, error) {
	var out editNotesOutput
	if len(in.Text) > maxMarkdown || !utf8.ValidString(in.Text) || strings.ContainsRune(in.Text, 0) {
		return out, &Error{Code: Invalid, Reason: "text must be plain text of at most " + markdownLimit}
	}
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	if e := w.notesPath(a); e != nil {
		return out, e
	}
	data := []byte("")
	if strings.TrimSpace(in.Text) != "" {
		data = markdownBytes(in.Text)
	}
	version, revision, err := w.store.EditNotes(a.Folder, data, in.ExpectedRevision, "edit_notes")
	if err := out.made(err); err != nil {
		return out, notesError(a, err)
	}
	out.ID, out.Revision, out.Changed, out.Version = in.ID, revision, revision != in.ExpectedRevision, version
	return out, nil
}

// notesError is err from a write to a's notes.md as the client sees it.
func notesError(a store.Application, err error) error {
	path := filepath.Join(a.Folder, applicationFiles[fileNotes])
	if errors.Is(err, store.ErrNotesChanged) {
		return &Error{Code: Refused, Path: path, Reason: "changed since it was read, so nothing was written. Read it again with read_application_file and retry"}
	}
	return about(path, err)
}

func applicationHistory(s *store.Store, in applicationHistoryInput) (applicationHistoryOutput, error) {
	out := applicationHistoryOutput{Versions: []applicationVersion{}}
	folder, e := resolveApplicationID(s, in.ID)
	if e != nil {
		return out, e
	}
	changes, err := s.ApplicationChanges(folder)
	if err != nil {
		return out, about(folder, err)
	}
	for _, c := range changes {
		v := applicationVersion{Version: c.Version, File: fileNotes, Actor: c.Actor, Tool: c.Reason, Recorded: c.Recorded}
		if c.Err != nil {
			if c.Version == in.Version {
				return applicationHistoryOutput{}, about(folder, c.Err)
			}
			v.Damaged = true
			if c.Name != fileNotes {
				v.File = fileRecord
			}
		} else if c.Replaced != nil {
			v.File, v.Values = fileRecord, replacedValues(*c.Replaced)
			v.Changed = slices.Sorted(maps.Keys(v.Values))
		} else if c.Version == in.Version {
			text := store.DocumentText(string(c.Notes))
			out.Text = &text
		}
		out.Versions = append(out.Versions, v)
	}
	if in.Version != 0 && out.Text == nil {
		return applicationHistoryOutput{}, &Error{Code: NotFound, Path: folder, Reason: "has no such version of notes.md"}
	}
	return out, nil
}

// replacedValues is an edit under meta.yml's names, as application_history shows it.
func replacedValues(e store.ApplicationEdit) map[string]any {
	out := map[string]any{}
	orNull := func(v string) any {
		if v == "" {
			return nil
		}
		return store.DisplayText(v)
	}
	for key, v := range e.Fields {
		out[key] = orNull(v)
	}
	if step := e.NextStep; step != nil {
		out[keyNextStep] = nil
		if step.At != "" {
			out[keyNextStep] = stepOut{At: step.At, What: store.DisplayText(step.What)}
		}
	}
	if e.Contacts != nil {
		people := []contactOut{}
		for _, c := range *e.Contacts {
			people = append(people, contactOut{Name: store.DisplayText(c.Name), Role: store.DisplayText(c.Role),
				Email: store.DisplayText(c.Email), URL: store.DisplayText(c.URL)})
		}
		out[keyContacts] = people
	}
	if e.Interest != nil {
		out["interest"] = orNull(string(*e.Interest))
	}
	return out
}

func (w *writer) restoreApplication(in restoreApplicationInput) (restoreApplicationOutput, error) {
	var out restoreApplicationOutput
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	changes, err := w.store.ApplicationChanges(a.Folder)
	if err != nil {
		return out, about(a.Folder, err)
	}
	i := slices.IndexFunc(changes, func(c store.ApplicationChange) bool { return c.Version == in.Version })
	if i < 0 {
		return out, &Error{Code: NotFound, Path: a.Folder, Reason: "has no such version. Read application_history"}
	}
	if changes[i].Err != nil {
		return out, about(a.Folder, changes[i].Err)
	}
	out = restoreApplicationOutput{ID: in.ID, File: fileRecord}
	replaced := changes[i].Replaced
	if replaced == nil {
		if e := w.notesPath(a); e != nil {
			return restoreApplicationOutput{}, e
		}
		out.File = fileNotes
		out.Version, _, err = w.store.EditNotes(a.Folder, changes[i].Notes, in.ExpectedRevision, toolRestoreApplication)
		if err := out.made(err); err != nil {
			return restoreApplicationOutput{}, notesError(a, err)
		}
		return out, nil
	}
	if a, err = w.current(in.ID, in.ExpectedRevision); err != nil {
		return restoreApplicationOutput{}, err
	}
	// A kept version is held to the keys an edit may write, whatever wrote it.
	for key := range replaced.Fields {
		if _, ok := editRules[key]; !ok {
			return restoreApplicationOutput{}, &Error{Code: Refused, Path: a.Folder, Reason: "that version holds a key this tool may not write"}
		}
	}
	// A Track renamed or deleted since is no longer one to go back to.
	if track, ok := replaced.Fields[keyTrack]; ok {
		if _, err := w.values(updateRules, map[string]any{keyTrack: track}); err != nil {
			return restoreApplicationOutput{}, err
		}
	}
	if e := guardEdit(a, replaced.Fields, true); e != nil {
		return restoreApplicationOutput{}, e
	}
	if out.Version, err = w.store.EditApplication(a.Folder, *replaced, toolRestoreApplication); err != nil {
		return restoreApplicationOutput{}, about(a.Folder, err)
	}
	return out, nil
}
