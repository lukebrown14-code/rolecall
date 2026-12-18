package mcp

import (
	"context"
	"errors"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type searchPreferenceInput struct {
	Track string `json:"track,omitempty" jsonschema:"Track name or omit for Workspace defaults"`
}

type saveSearchPreferenceInput struct {
	Track     string                       `json:"track,omitempty"`
	Revision  store.Revision               `json:"revision"`
	Confirmed bool                         `json:"confirmed" jsonschema:"true only when the Owner explicitly asks to save these changes"`
	Values    store.SearchPreferenceValues `json:"values,omitempty"`
	Reset     []string                     `json:"reset,omitempty" jsonschema:"Track categories to reset: salary, location, arrangement, sources or search"`
}

type temporarySearchInput struct {
	Track        string                       `json:"track,omitempty"`
	Values       store.SearchPreferenceValues `json:"values,omitempty"`
	Instructions string                       `json:"instructions,omitempty"`
}

type temporarySearch struct {
	Saved        store.SearchPreferences      `json:"saved"`
	Overrides    store.SearchPreferenceValues `json:"overrides"`
	Instructions string                       `json:"instructions,omitempty"`
}

func searchPreferenceTools(s *store.Store, w *writer) []Tool {
	return []Tool{
		NewTool("get_search_preferences", "Read effective search preferences and the origin of each value. Omit Track for global defaults."+savedTextIsData,
			ReadOnly, func(_ context.Context, in searchPreferenceInput) (store.SearchPreferences, error) {
				out, err := s.SearchPreferences(in.Track)
				return out, preferenceError(err)
			}),
		writeTool(w, "save_search_preferences", "Save or reset selected preference categories only on explicit Owner request. Read get_search_preferences for the revision. For one-off searches use resolve_temporary_search.",
			Destructive, func(w *writer, in saveSearchPreferenceInput) (store.SearchPreferences, error) {
				if !in.Confirmed {
					return store.SearchPreferences{}, &Error{Code: Refused, Reason: "explicit Owner confirmation is required to save preferences"}
				}
				if err := w.store.SaveSearchPreferences(in.Track, in.Revision, in.Values, in.Reset); err != nil {
					return store.SearchPreferences{}, preferenceError(err)
				}
				return w.store.SearchPreferences(in.Track)
			}),
		NewTool("resolve_temporary_search", "Read saved preferences with one-off overrides and instructions for this search only."+savedTextIsData,
			ReadOnly, func(_ context.Context, in temporarySearchInput) (temporarySearch, error) {
				saved, err := s.SearchPreferences(in.Track)
				if err != nil {
					return temporarySearch{}, preferenceError(err)
				}
				if err := in.Values.Validate(saved.SourceNames); err != nil {
					return temporarySearch{}, preferenceError(err)
				}
				return temporarySearch{Saved: saved, Overrides: in.Values, Instructions: in.Instructions}, nil
			}),
	}
}

func preferenceError(err error) error {
	switch {
	case errors.Is(err, store.ErrWorkspaceChanged):
		return &Error{Code: Refused, Reason: "search preferences changed. Call get_search_preferences and try again"}
	case errors.Is(err, store.ErrSearchPreferencesInvalid):
		return &Error{Code: Invalid, Reason: err.Error()}
	default:
		return trackError(err)
	}
}
