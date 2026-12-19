package store

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Edit only the selected answer, preserving unrelated lines including unknown keys.
// An existing inline section is expanded to indented lines if it needs an update.
func setFormAnswer(raw, section, field, value string) (string, error) {
	bom := ""
	if strings.HasPrefix(raw, "\ufeff") {
		bom, raw = "\ufeff", strings.TrimPrefix(raw, "\ufeff")
	}
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	answer := field + ": " + strconv.Quote(value)
	entries, err := formEntries(DocumentText(raw))
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.section == section && entry.key == field {
			i := entry.line - 1
			if section == "" {
				lines[i] = answer
				return bom + strings.Join(lines, "\n") + "\n", nil
			}
			if strings.HasPrefix(lines[i], formIndent) {
				lines[i] = formIndent + answer
				return bom + strings.Join(lines, "\n") + "\n", nil
			}
			break
		}
	}
	if raw == "" {
		lines = []string{"schema: 1"}
	}
	if section == "" {
		// Blank top-level scalars do not appear in formEntries.
		for i, line := range lines {
			key, _, _ := strings.Cut(line, ":")
			if key == field {
				lines[i] = answer
				return bom + strings.Join(lines, "\n") + "\n", nil
			}
		}
		return bom + strings.Join(append(lines, answer), "\n") + "\n", nil
	}
	for i, line := range lines {
		key, rest, _ := strings.Cut(line, ":")
		if key != section {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(rest), "{") {
			pairs, _, err := parseFlow(strings.TrimSpace(rest))
			if err != nil {
				return "", err
			}
			pairs[field] = value
			block := []string{section + ":"}
			for _, key := range slices.Sorted(maps.Keys(pairs)) {
				block = append(block, formIndent+key+": "+strconv.Quote(pairs[key]))
			}
			lines = slices.Replace(lines, i, i+1, block...)
		} else {
			lines = slices.Insert(lines, i+1, formIndent+answer)
		}
		return bom + strings.Join(lines, "\n") + "\n", nil
	}
	lines = append(lines, section+":", formIndent+answer)
	return bom + strings.Join(lines, "\n") + "\n", nil
}
