package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type recordFeedbackInput struct {
	Note string `json:"note" jsonschema:"what was attempted, what happened and what would be better"`
}

type recordFeedbackOutput struct {
	Path string `json:"path"`
}

// recordFeedback is docs/reference/mcp.md's record_feedback.
func recordFeedback(s *store.Store, version string) Tool {
	return NewTool("record_feedback", fmt.Sprintf("Save a note about improving Rolecall itself, for the Owner to read later: a tool failed, a workaround was needed, a step was confusing, or the Owner gave feedback. At most %d characters. Never include names, employers, ad text, Resume or Profile content, Application ids, paths or web addresses. Nothing is sent anywhere.", store.FeedbackNoteLimit), Additive,
		func(_ context.Context, in recordFeedbackInput) (recordFeedbackOutput, error) {
			if err := s.RecordFeedback(in.Note, version); err != nil {
				if errors.Is(err, store.ErrFeedback) {
					return recordFeedbackOutput{}, &Error{Code: Refused, Reason: err.Error()}
				}
				return recordFeedbackOutput{}, err
			}
			return recordFeedbackOutput{Path: store.FeedbackFile}, nil
		})
}
