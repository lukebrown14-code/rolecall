package mcp

import (
	"context"
	"errors"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

type templateSettings struct {
	Preset           string         `json:"preset" jsonschema:"the saved preset, or empty when existing Workspace Template files can still override the shipped Template"`
	ResumePageTarget int            `json:"resume_page_target"`
	Revision         store.Revision `json:"revision"`
}

func getTemplateSettings(s *store.Store) Tool {
	return NewTool("get_template_settings", "Read the saved Template preset, Resume page target and Workspace settings revision.", ReadOnly,
		func(_ context.Context, _ struct{}) (templateSettings, error) {
			ws, rev, err := s.SettingsRevision()
			if err != nil {
				return templateSettings{}, toError(err)
			}
			if ws.Err != nil {
				return templateSettings{}, &Error{Code: Malformed, Path: ws.Path, Reason: reasonCannotRead}
			}
			return templateSettings{ws.TemplatePreset, ws.ResumePageTarget, rev}, nil
		})
}

type templatePresetInput struct {
	Preset           string         `json:"preset" jsonschema:"large_text for larger body text or default to restore the shipped Template"`
	ExpectedRevision store.Revision `json:"expected_revision" jsonschema:"revision from get_template_settings"`
}

func setTemplatePreset(w *writer, plugin string) Tool {
	return writeTool(w, "set_template_preset", "Set the shipped Template preset when explicitly requested by the Owner. "+
		"Use default to restore the shipped Template. Existing Template files and built Documents are preserved.", Destructive,
		func(w *writer, in templatePresetInput) (struct{}, error) {
			var out struct{}
			if err := store.CheckTemplatePreset(in.Preset); err != nil {
				return out, &Error{Code: Invalid, Reason: err.Error()}
			}
			if in.Preset == store.TemplateLargeText {
				if err := documents.CheckLargeTextTemplate(plugin); err != nil {
					return out, buildError("", err)
				}
			}
			err := w.store.Expect(in.ExpectedRevision).SetTemplatePreset(in.Preset)
			if errors.Is(err, store.ErrWorkspaceChanged) {
				return out, &Error{Code: Refused, Reason: "settings changed, read get_template_settings again"}
			}
			return out, err
		})
}
