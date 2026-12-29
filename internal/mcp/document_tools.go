package mcp

import (
	"bytes"
	"encoding/base64"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The tools that remove an Application's Documents and attached files, and bring a version
// back (docs/reference/mcp.md → Documents and attached files). Each passes the current
// version it read from document_history, and what it replaces or removes stays in that
// history.

type deleteDocumentInput struct {
	ID   string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	File string `json:"file" jsonschema:"resume, cover-letter, gaps, follow-up, prep, answers, or a built PDF as out/<name>"`
	Was  int64  `json:"was" jsonschema:"the current version, from document_history"`
}

type deleteDocumentOutput struct {
	ID   string `json:"id"`
	File string `json:"file"`
	// Version is the one removed, for restore_document_version.
	Version int64  `json:"version" jsonschema:"the version removed: restore_document_version brings it back with was 0"`
	Warning string `json:"warning,omitempty"`
}

type restoreDocumentInput struct {
	ID      string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	File    string `json:"file" jsonschema:"a file as document_history takes it"`
	Version int64  `json:"version" jsonschema:"the version to bring back, from document_history"`
	Was     int64  `json:"was" jsonschema:"the current version from document_history, or 0 when none is marked current"`
}

type documentVersionOutput struct {
	ID      string `json:"id"`
	File    string `json:"file"`
	Version int64  `json:"version" jsonschema:"the current version now"`
}

type removeAttachedInput struct {
	ID       string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Document string `json:"document" jsonschema:"resume or cover-letter"`
	Was      int64  `json:"was" jsonschema:"the current version of attached-<document> from document_history, or 0 when nothing is attached"`
}

type attachInput struct {
	removeAttachedInput
	Name    string `json:"name" jsonschema:"the file's name, kept as it is: pdf, doc, docx, odt, rtf, txt, md or markdown"`
	Content string `json:"content_base64" jsonschema:"the file's bytes in base64, at most 10 MiB decoded"`
}

func documentTools(w *writer) []Tool {
	return []Tool{
		writeTool(w, "delete_document", "Delete one Markdown file or built PDF of an Application, at its current version from document_history. restore_document_version brings it back."+ownerAsked,
			Destructive, (*writer).deleteDocument),
		writeTool(w, "restore_document_version", "Bring back an earlier version of an Application's file, a deleted or removed one included. What it replaces stays in the history."+ownerAsked,
			Destructive, (*writer).restoreDocumentVersion),
		writeTool(w, "attach_file", "Attach a file the Owner gave you as the Resume or Cover letter of an Application, replacing the one attached. It is sent with the Application, so attach only that file."+ownerAsked,
			Destructive, (*writer).attachFile),
		writeTool(w, "remove_attached_file", "Remove the file attached to a Document of an Application, at its current version from document_history. Copies in sent/ stay. restore_document_version brings it back."+ownerAsked,
			Destructive, (*writer).removeAttachedFile),
	}
}

// documentFile is where name is in a's folder, once it and the folders over it are the
// Workspace's own.
func (w *writer) documentFile(a store.Application, name string) (string, error) {
	path := filepath.Join(a.Folder, filepath.FromSlash(name))
	if dir := filepath.Dir(path); dir != a.Folder {
		if e := ownPath(w.store.Root(), dir, fs.ModeDir); e != nil {
			return "", e
		}
	}
	if e := ownPath(w.store.Root(), path, 0); e != nil {
		return "", e
	}
	return path, nil
}

func (w *writer) deleteDocument(in deleteDocumentInput) (deleteDocumentOutput, error) {
	var out deleteDocumentOutput
	if !slices.Contains(deletableDocuments, in.File) && !strings.HasPrefix(in.File, "out/") {
		return out, &Error{Code: Refused, Reason: "file must be one of " + strings.Join(deletableDocuments, ", ") + ", or a built PDF as out/<name>"}
	}
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	name, err := historyName(w.store, a.Folder, in.File)
	if err != nil {
		return out, err
	}
	path, err := w.documentFile(a, name)
	if err != nil {
		return out, err
	}
	if err := w.store.DeleteDocument(a.Folder, name, in.Was); err != nil {
		return out, documentError(path, err)
	}
	out = deleteDocumentOutput{ID: in.ID, File: in.File, Version: in.Was}
	var left []string
	for _, pdf := range a.BuiltPDFs(in.File) {
		left = append(left, "out/"+pdf)
	}
	if len(left) > 0 {
		out.Warning = "its built PDF is still there and out of date (" + strings.Join(left, ", ") + "): delete it too if the Owner asked"
	}
	return out, nil
}

func (w *writer) restoreDocumentVersion(in restoreDocumentInput) (documentVersionOutput, error) {
	var out documentVersionOutput
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	name, err := historyName(w.store, a.Folder, in.File)
	if err != nil {
		return out, err
	}
	on := name
	if document, ok := strings.CutPrefix(in.File, attachedPrefix); ok {
		on = "attached/" + document // the folder the attached file is in
		if e := ownPath(w.store.Root(), filepath.Join(a.Folder, "attached"), fs.ModeDir); e != nil {
			return out, e
		}
		if e := ownPath(w.store.Root(), filepath.Join(a.Folder, filepath.FromSlash(on)), fs.ModeDir); e != nil {
			return out, e
		}
	} else if _, err := w.documentFile(a, name); err != nil {
		return out, err
	}
	path := filepath.Join(a.Folder, filepath.FromSlash(on))
	// What the restore replaces has to be in the history, readable.
	if in.Was != 0 {
		if _, err := w.store.ReadDocumentVersion(a.Folder, name, in.Was); err != nil {
			return out, documentError(path, err)
		}
	}
	if err := w.store.RestoreDocument(a.Folder, name, in.Version, in.Was); err != nil {
		return out, documentError(path, err)
	}
	now, err := currentVersion(w.store, a.Folder, name)
	if err != nil {
		return out, about(path, err)
	}
	return documentVersionOutput{ID: in.ID, File: in.File, Version: now}, nil
}

// attachedState is what a change to an attached file needs: the Slot, the file in it, nil
// for none, and its history's name. It refuses a was that is not the current version, and
// a file there whose copy cannot be read back.
func (w *writer) attachedState(in removeAttachedInput) (slot store.Slot, held *store.Attached, a store.Application, name string, err error) {
	if !slices.Contains(attachableDocuments, in.Document) {
		return slot, nil, a, "", &Error{Code: Invalid, Reason: "document must be one of " + strings.Join(attachableDocuments, ", ")}
	}
	if a, err = w.application(in.ID); err != nil {
		return slot, nil, a, "", err
	}
	dir := filepath.Join(a.Folder, "attached", in.Document)
	for _, folder := range []string{filepath.Dir(dir), dir} {
		if e := ownPath(w.store.Root(), folder, fs.ModeDir); e != nil {
			return slot, nil, a, "", e
		}
	}
	if slot, err = store.ApplicationSlot(a.Folder, in.Document); err != nil {
		return slot, nil, a, "", about(dir, err)
	}
	name = store.AttachmentHistoryName(in.Document)
	current, err := currentVersion(w.store, a.Folder, name)
	if err != nil {
		return slot, nil, a, "", about(dir, err)
	}
	if current != in.Was {
		return slot, nil, a, "", &Error{Code: Refused, Path: dir, Reason: reasonVersionStale}
	}
	if current != 0 {
		if _, err := w.store.ReadDocumentVersion(a.Folder, name, current); err != nil {
			return slot, nil, a, "", documentError(dir, err)
		}
	}
	if held, err = w.store.Attached(slot); err != nil {
		return slot, nil, a, "", about(dir, err)
	}
	return slot, held, a, name, nil
}

func (w *writer) attachFile(in attachInput) (documentVersionOutput, error) {
	var out documentVersionOutput
	tooLarge := &Error{Code: Invalid, Reason: "content_base64 must be a file of at most 10 MiB"}
	if len(in.Content) > base64.StdEncoding.EncodedLen(maxAttachedByClient) {
		return out, tooLarge
	}
	data, err := base64.StdEncoding.DecodeString(in.Content)
	if err != nil {
		return out, &Error{Code: Invalid, Reason: "content_base64 is not base64"}
	}
	if len(data) > maxAttachedByClient {
		return out, tooLarge
	}
	upload, err := store.ReadUpload(in.Name, bytes.NewReader(data))
	if err != nil {
		return out, documentError("", err)
	}
	slot, held, a, name, err := w.attachedState(in.removeAttachedInput)
	if err != nil {
		return out, err
	}
	if _, _, err := w.store.Attach(slot, upload, held.Version()); err != nil {
		return out, documentError(a.Folder, err)
	}
	now, err := currentVersion(w.store, a.Folder, name)
	if err != nil {
		return out, about(a.Folder, err)
	}
	return documentVersionOutput{ID: in.ID, File: attachedPrefix + in.Document, Version: now}, nil
}

func (w *writer) removeAttachedFile(in removeAttachedInput) (deleteDocumentOutput, error) {
	var out deleteDocumentOutput
	slot, held, a, _, err := w.attachedState(in)
	if err != nil {
		return out, err
	}
	if held == nil {
		return out, &Error{Code: NotFound, Path: filepath.Join(a.Folder, "attached", in.Document), Reason: "has no attached file"}
	}
	if _, err := w.store.RemoveAttached(slot, held.Version()); err != nil {
		return out, documentError(a.Folder, err)
	}
	return deleteDocumentOutput{ID: in.ID, File: attachedPrefix + in.Document, Version: in.Was}, nil
}
