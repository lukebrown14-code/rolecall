package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The tools that delete Tracks, role families, CVs and the general CV's attached file, and
// put them back (docs/reference/mcp.md → Deleting and restoring). The store keeps each
// thing before it removes it, so none of these has a delete without a restore.

type deleteTrackInput struct {
	Name      string         `json:"name" jsonschema:"the Track, exactly as the Owner named it"`
	Revision  store.Revision `json:"revision" jsonschema:"the Track's revision from list_tracks"`
	Confirmed bool           `json:"confirmed" jsonschema:"true only when the Owner asked for this Track, by name, to be deleted"`
}

type deleteRoleInput struct {
	ID       string         `json:"id" jsonschema:"the role family's ID, from list_tracks"`
	Revision store.Revision `json:"revision" jsonschema:"the role family's revision from list_tracks"`
}

type deleteCVInput struct {
	Name     string         `json:"name" jsonschema:"the CV cv/<name>.md, such as general"`
	Revision store.Revision `json:"revision" jsonschema:"the CV's revision from read_cv"`
}

type deletedOutput struct {
	DeletedItem int64 `json:"deleted_item" jsonschema:"pass it to restore_deleted_item to put this back"`
	warned
}

type cvFileOutput struct {
	Name    string `json:"name,omitempty" jsonschema:"empty when nothing is attached"`
	Size    int64  `json:"size,omitempty"`
	Version string `json:"version" jsonschema:"pass it as version to change the file; empty when nothing is attached"`
}

type attachCVFileInput struct {
	Version string `json:"version" jsonschema:"the version from read_general_cv_file, empty when nothing is attached"`
	Name    string `json:"name" jsonschema:"the file's name, kept as it is: pdf, doc, docx, odt, rtf, txt, md or markdown"`
	Content string `json:"content_base64" jsonschema:"the file's bytes in base64, at most 10 MiB decoded"`
}

type attachCVFileOutput struct {
	cvFileOutput
	DeletedItem int64 `json:"deleted_item,omitempty" jsonschema:"the file replaced, for restore_deleted_item"`
	warned
}

type restoredItemOutput struct {
	store.DeletedItem
	warned
}

type removeCVFileInput struct {
	Version string `json:"version" jsonschema:"the version from read_general_cv_file"`
}

type deletedItemsOutput struct {
	Items []store.DeletedItem `json:"items"`
}

type restoreDeletedInput struct {
	DeletedItem int64  `json:"deleted_item" jsonschema:"an id from list_deleted_items"`
	Current     string `json:"current,omitempty" jsonschema:"for a cv, the revision read_cv gives now; for a cv_file, the version read_general_cv_file gives now; empty when there is none"`
	Confirmed   bool   `json:"confirmed,omitempty" jsonschema:"for a source, true only when the Owner explicitly asks to add it back"`
}

func deletedTools(w *writer) []Tool {
	return []Tool{
		writeTool(w, "delete_track", "Delete a Track with its role families, positioning, pause state, search preferences and remembered skips, only when the Owner asks for that Track by name. "+
			"Refused while any Application uses it. restore_deleted_item brings it all back.",
			Destructive, (*writer).deleteTrack),
		writeTool(w, "delete_target_role", "Delete one role family with its titles and search terms. restore_deleted_item brings it back."+ownerAsked,
			Destructive, (*writer).deleteTargetRole),
		writeTool(w, "delete_cv", "Delete the CV cv/<name>.md and what was built from it in cv/out/<name>/. restore_deleted_item brings them back."+ownerAsked,
			Destructive, (*writer).deleteCV),
		NewTool("read_general_cv_file", "Read the name and version of the file the Owner attached to the general CV. It does not return what the file holds.", ReadOnly,
			func(context.Context, struct{}) (cvFileOutput, error) { return generalCVFile(w.store) }),
		writeTool(w, "attach_general_cv_file", "Attach a file the Owner gave you to the general CV, replacing the one attached, which restore_deleted_item brings back."+ownerAsked,
			Destructive, (*writer).attachCVFile),
		writeTool(w, "remove_general_cv_file", "Remove the file attached to the general CV. restore_deleted_item brings it back."+ownerAsked,
			Destructive, (*writer).removeCVFile),
		NewTool("list_deleted_items", "List the Tracks, role families, CVs, general CV files and Sources that were deleted or replaced through these tools, newest first.", ReadOnly,
			func(context.Context, struct{}) (deletedItemsOutput, error) {
				items, err := w.store.DeletedItems()
				return deletedItemsOutput{Items: items}, err
			}),
		writeTool(w, "restore_deleted_item", "Put back one item from list_deleted_items. A Track, role family or Source is refused while its name or ID is taken. A Source needs confirmed: true. "+
			"A CV or CV file replaces what is there now, which is kept as a new item."+ownerAsked,
			Destructive, (*writer).restoreDeletedItem),
	}
}

// deletedError is err from deleting or restoring, as the client is told it.
func deletedError(path string, err error) error {
	var used *store.TrackInUseError
	var spelling *store.CVSpellingError
	switch {
	case errors.As(err, &used):
		return &Error{Code: Refused, Reason: "the Track is used by " + strconv.Itoa(used.Applications) +
			" Applications, so it was not deleted. Move them to another Track first, only if the Owner asks"}
	case errors.Is(err, store.ErrItemChanged), errors.Is(err, store.ErrAttachedChanged):
		return &Error{Code: Refused, Path: path, Reason: "changed since you read it, so nothing was done. Read it again and retry"}
	case errors.Is(err, store.ErrNoDeletedItem):
		return &Error{Code: NotFound, Reason: err.Error() + ". Call list_deleted_items"}
	case errors.Is(err, store.ErrRestoreBlocked):
		return &Error{Code: Refused, Reason: err.Error()}
	case errors.As(err, &spelling):
		return &Error{Code: Refused, Path: path, Reason: "is there in other capitals: use the name " + spelling.Name}
	case errors.Is(err, os.ErrNotExist):
		return &Error{Code: NotFound, Path: path, Reason: reasonMissing}
	case errors.Is(err, store.ErrRoleNotFound):
		return &Error{Code: NotFound, Reason: "no role family has this ID. Call list_tracks to check it"}
	case errors.Is(err, store.ErrRoleChanged):
		return &Error{Code: Refused, Reason: "the role family changed since you read it, so nothing was done. Call list_tracks and retry"}
	case errors.Is(err, sql.ErrNoRows):
		return trackError(err)
	}
	return about(path, err)
}

func (w *writer) deleteTrack(in deleteTrackInput) (deletedOutput, error) {
	if !in.Confirmed {
		return deletedOutput{}, &Error{Code: Refused, Reason: "set confirmed only when the Owner asked for this Track, by name, to be deleted"}
	}
	id, err := w.store.DeleteTrack(in.Name, in.Revision)
	if err != nil {
		return deletedOutput{}, deletedError("", err)
	}
	return deletedOutput{DeletedItem: id}, nil
}

func (w *writer) deleteTargetRole(in deleteRoleInput) (deletedOutput, error) {
	id, err := w.store.DeleteTargetRole(in.ID, in.Revision)
	if err != nil {
		return deletedOutput{}, deletedError("", err)
	}
	return deletedOutput{DeletedItem: id}, nil
}

// ownCV is cv/<name>.md once cv/, the file and cv/out/<name>/ are the Workspace's own.
func (w *writer) ownCV(name string) (string, error) {
	root := w.store.Root()
	dir := filepath.Join(root, "cv")
	path := filepath.Join(dir, name+".md")
	for _, folder := range []string{dir, filepath.Join(dir, "out"), filepath.Join(dir, "out", name)} {
		if e := ownPath(root, folder, fs.ModeDir); e != nil {
			return "", e
		}
	}
	if e := ownPath(root, path, 0); e != nil {
		return "", e
	}
	return path, nil
}

func (w *writer) deleteCV(in deleteCVInput) (deletedOutput, error) {
	name, ok := store.CVName(in.Name)
	if !ok {
		return deletedOutput{}, &Error{Code: Invalid, Reason: reasonCVName}
	}
	path, err := w.ownCV(name)
	if err != nil {
		return deletedOutput{}, err
	}
	var out deletedOutput
	out.DeletedItem, err = w.store.DeleteCV(name, in.Revision)
	if err := out.made(err); err != nil {
		return deletedOutput{}, deletedError(path, err)
	}
	return out, nil
}

// generalCVFolder is cv/attached/, once it and cv/ are the Workspace's own.
func generalCVFolder(s *store.Store) (string, error) {
	root := s.Root()
	dir := filepath.Join(root, "cv", "attached")
	for _, folder := range []string{filepath.Dir(dir), dir} {
		if e := ownPath(root, folder, fs.ModeDir); e != nil {
			return "", e
		}
	}
	return dir, nil
}

func cvFileOf(a *store.Attached) cvFileOutput {
	if a == nil {
		return cvFileOutput{}
	}
	return cvFileOutput{Name: a.Name, Size: a.Size, Version: a.Version()}
}

func generalCVFile(s *store.Store) (cvFileOutput, error) {
	dir, err := generalCVFolder(s)
	if err != nil {
		return cvFileOutput{}, err
	}
	held, err := s.Attached(store.CVSlot())
	if err != nil {
		return cvFileOutput{}, about(dir, err)
	}
	return cvFileOf(held), nil
}

func (w *writer) attachCVFile(in attachCVFileInput) (attachCVFileOutput, error) {
	var out attachCVFileOutput
	upload, err := clientUpload(in.Name, in.Content)
	if err != nil {
		return out, err
	}
	dir, err := generalCVFolder(w.store)
	if err != nil {
		return out, err
	}
	now, id, err := w.store.AttachCVFile(upload, in.Version)
	if err := out.made(err); err != nil {
		return out, deletedError(dir, err)
	}
	out.cvFileOutput, out.DeletedItem = cvFileOf(now), id
	return out, nil
}

func (w *writer) removeCVFile(in removeCVFileInput) (deletedOutput, error) {
	dir, err := generalCVFolder(w.store)
	if err != nil {
		return deletedOutput{}, err
	}
	var out deletedOutput
	out.DeletedItem, err = w.store.RemoveCVFile(in.Version)
	if err := out.made(err); err != nil {
		return deletedOutput{}, deletedError(dir, err)
	}
	return out, nil
}

func (w *writer) restoreDeletedItem(in restoreDeletedInput) (restoredItemOutput, error) {
	var item restoredItemOutput
	items, err := w.store.DeletedItems()
	if err != nil {
		return item, err
	}
	for _, i := range items {
		if i.ID == in.DeletedItem {
			item.DeletedItem = i
		}
	}
	// The files a restore writes are checked as the delete checked them.
	path := ""
	switch item.Kind {
	case store.DeletedCV:
		if name, ok := store.CVName(item.Name); ok {
			path, err = w.ownCV(name)
		} else {
			err = &Error{Code: Refused, Reason: reasonCVName}
		}
	case store.DeletedCVFile:
		path, err = generalCVFolder(w.store)
	case store.DeletedSource:
		// Putting a Source back adds one, which needs the same word as any other addition.
		if !in.Confirmed {
			err = settingsError(store.ErrSourceUnconfirmed)
		}
	}
	if err != nil {
		return item, err
	}
	_, err = w.store.RestoreDeleted(in.DeletedItem, in.Current)
	if err := item.made(err); err != nil {
		return item, deletedError(path, err)
	}
	return item, nil
}

// clientUpload is the file a client sends to attach, refused when it is too large.
func clientUpload(name, content string) (store.Upload, error) {
	tooLarge := &Error{Code: Invalid, Reason: "content_base64 must be a file of at most 10 MiB"}
	if len(content) > base64.StdEncoding.EncodedLen(maxAttachedByClient) {
		return store.Upload{}, tooLarge
	}
	data, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		return store.Upload{}, &Error{Code: Invalid, Reason: "content_base64 is not base64"}
	}
	if len(data) > maxAttachedByClient {
		return store.Upload{}, tooLarge
	}
	upload, err := store.ReadUpload(name, bytes.NewReader(data))
	if err != nil {
		return store.Upload{}, documentError("", err)
	}
	return upload, nil
}
