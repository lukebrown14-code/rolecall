package store

import (
	"encoding/json"
	"errors"
)

const (
	templatePresetKey = "templatePreset"
	TemplateDefault   = "default"
	TemplateLargeText = "large_text"
)

// CheckTemplatePreset accepts only the presentation choices supported by the shipped Template.
func CheckTemplatePreset(preset string) error {
	switch preset {
	case TemplateDefault, TemplateLargeText:
		return nil
	default:
		return errors.New("choose the default or large_text Template preset")
	}
}

// SetTemplatePreset saves a preset without changing any Template files or built Documents.
func (s *Store) SetTemplatePreset(preset string) error {
	if err := CheckTemplatePreset(preset); err != nil {
		return err
	}
	value, err := json.Marshal(preset)
	if err != nil {
		return err
	}
	return s.setWorkspaceKey(templatePresetKey, value)
}
