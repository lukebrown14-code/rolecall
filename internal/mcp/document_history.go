package mcp

import (
	"context"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type historyInput struct {
	ID      string `json:"id" jsonschema:"Application ID relative to jobs/"`
	File    string `json:"file" jsonschema:"resume, cover-letter, jd, fit, gaps, answers, follow-up or prep"`
	Version int64  `json:"version,omitempty" jsonschema:"also return the text of this version"`
}
type historyOutput struct {
	Versions []store.DocumentVersion `json:"versions"`
	Text     string                  `json:"text,omitempty"`
}

func documentHistory(s *store.Store) Tool {
	return NewTool("document_history", "List versions newest first and optionally read one. Captures external changes. Restore in Desktop."+savedTextIsData, Additive, func(_ context.Context, in historyInput) (historyOutput, error) {
		var out historyOutput
		folder, e := readableApplicationID(s, in.ID)
		if e != nil {
			return out, e
		}
		name := applicationFiles[in.File]
		if name == "" || in.File == fileNotes {
			return out, &Error{Code: Invalid, Reason: "expected a managed Document or Input"}
		}
		versions, err := s.DocumentHistory(folder, name)
		if err != nil {
			return out, err
		}
		out.Versions = versions
		if in.Version != 0 {
			data, err := s.ReadDocumentVersion(folder, name, in.Version)
			if err != nil {
				return out, err
			}
			if len(data) > store.MaxTextSize {
				return out, store.ErrTextTooLarge
			}
			out.Text = store.DocumentText(string(data))
		}
		return out, nil
	})
}
