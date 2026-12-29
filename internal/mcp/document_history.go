package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type historyInput struct {
	ID      string `json:"id" jsonschema:"Application ID relative to jobs/"`
	File    string `json:"file" jsonschema:"resume, cover-letter, jd, fit, gaps, answers, follow-up, prep, attached-resume, attached-cover-letter, or a built PDF as out/<name>"`
	Version int64  `json:"version,omitempty" jsonschema:"also return the text of this version"`
}
type historyOutput struct {
	Versions []store.DocumentVersion `json:"versions"`
	Files    []string                `json:"files" jsonschema:"every file of this Application that has a history, deleted ones included"`
	Text     string                  `json:"text,omitempty"`
}

// attachedPrefix is how a client names the file attached to a Document.
const attachedPrefix = "attached-"

// historyName is the store's name for the file a client calls file, of the Application in
// folder: never a path the client chose. A built PDF has to be one that is, or was, there.
func historyName(s *store.Store, folder, file string) (string, error) {
	if name := applicationFiles[file]; name != "" && file != "notes" {
		return name, nil
	}
	if document, ok := strings.CutPrefix(file, attachedPrefix); ok && slices.Contains(attachableDocuments, document) {
		return store.AttachmentHistoryName(document), nil
	}
	if pdf, ok := strings.CutPrefix(file, "out/"); ok {
		a, err := s.Rescan(folder)
		if err != nil {
			return "", err
		}
		if a != nil && slices.Contains(a.PDFs, pdf) {
			return file, nil
		}
		versioned, err := s.VersionedFiles(folder)
		if err != nil {
			return "", err
		}
		if slices.Contains(versioned, file) {
			return file, nil
		}
	}
	return "", &Error{Code: Invalid, Reason: "expected a managed Document or Input"}
}

// clientName is historyName turned back.
func clientName(name string) string {
	for _, document := range attachableDocuments {
		if name == store.AttachmentHistoryName(document) {
			return attachedPrefix + document
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(applicationFiles)) {
		if applicationFiles[kind] == name {
			return kind
		}
	}
	return name
}

// documentError is err from a Document or attached file call, about path.
func documentError(path string, err error) error {
	switch {
	case errors.Is(err, store.ErrReplacedChanged), errors.Is(err, store.ErrAttachedChanged):
		return &Error{Code: Refused, Path: path, Reason: reasonVersionStale}
	case errors.Is(err, sql.ErrNoRows):
		return &Error{Code: NotFound, Path: path, Reason: "has no such version"}
	case errors.Is(err, store.ErrAttachedName), errors.Is(err, store.ErrAttachedType),
		errors.Is(err, store.ErrAttachedEmpty), errors.Is(err, store.ErrAttachedTooLarge):
		return &Error{Code: Invalid, Reason: err.Error()} // names the rule, never the contents
	}
	return about(path, err)
}

const reasonVersionStale = "changed since it was read, so nothing was done. Read document_history again and retry"

// currentVersion is the version of name that is there now, or 0 when the file is not.
func currentVersion(s *store.Store, folder, name string) (int64, error) {
	versions, err := s.DocumentHistory(folder, name)
	if err != nil {
		return 0, err
	}
	for _, v := range versions {
		if v.Current {
			return v.ID, nil
		}
	}
	return 0, nil
}

func documentHistory(s *store.Store) Tool {
	return NewTool("document_history", "List the versions of an Application's file newest first, the current one marked, and optionally read one. Captures external changes. restore_document_version brings one back."+savedTextIsData, Additive, func(_ context.Context, in historyInput) (historyOutput, error) {
		out := historyOutput{Versions: []store.DocumentVersion{}, Files: []string{}}
		folder, e := readableApplicationID(s, in.ID)
		if e != nil {
			return out, e
		}
		name, err := historyName(s, folder, in.File)
		if err != nil {
			return out, err
		}
		versions, err := s.DocumentHistory(folder, name)
		if err != nil {
			return out, err
		}
		out.Versions = append(out.Versions, versions...)
		files, err := s.VersionedFiles(folder)
		if err != nil {
			return out, err
		}
		for _, file := range files {
			out.Files = append(out.Files, clientName(file))
		}
		if in.Version != 0 {
			data, err := s.ReadDocumentVersion(folder, name, in.Version)
			if err != nil {
				return out, documentError("", err)
			}
			if len(data) > store.MaxTextSize {
				return out, store.ErrTextTooLarge
			}
			if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || bytes.HasPrefix(data, []byte("%PDF")) {
				return out, &Error{Code: Invalid, Reason: fmt.Sprintf("version %d is not text", in.Version)}
			}
			out.Text = store.DocumentText(string(data))
		}
		return out, nil
	})
}
