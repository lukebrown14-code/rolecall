package store

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// contactFields is the order the Contact table lists its fields in. Fields the Owner
// added that are not listed here follow them, alphabetically.
var contactFields = []string{"Name", "Email", "Phone", "Location", "LinkedIn", "GitHub", "Work rights"}

// SetContact writes the Contact table of profile/master-profile.md, written from the
// Desktop app's Contact form. Each given field replaces the
// stored value, an empty one removes it, and fields not given are kept. Everything
// outside the `## Contact` section is left as it was; a file with no Contact section
// gets one after its title.
func (s *Store) SetContact(fields map[string]string) error {
	return s.exclusively(func(s *Store) error {
		doc, err := s.ReadMasterProfile()
		if err != nil {
			return err
		}
		if !doc.Exists() && s.settingsDB != nil {
			return s.StartMasterProfile(fields)
		}
		if s.settingsDB == nil && strings.TrimSpace(string(doc.Bytes())) == "" {
			// Legacy workspaces start with only a title and contact table.
			return s.writeMasterProfile("# Master Profile\n\n"+contactSection(fields), doc.Revision())
		}
		_, _, err = s.SetProfileContact(fields, doc.Revision())
		return err
	})
}

// SetProfileContact replaces the `## Contact` table of master-profile.md, keeping every
// other byte of the file. Fields not given keep their stored value; an empty one removes
// its row, and the rows are written in the Contact order (profile_contact.go). A file with no
// Contact section gets one after its title. was, before and wrote are as for
// SetProfileSection, and the read, the compare and the write are one change under the
// Workspace lock.
func (s *Store) SetProfileContact(fields map[string]string, was string) (before []byte, wrote string, err error) {
	err = s.exclusively(func(tx *Store) error {
		text, readErr := tx.readMasterProfileText()
		if readErr != nil {
			return readErr
		}
		if profileRevision([]byte(text)) != was {
			return ErrProfileChanged
		}
		eol := lineEnding(text)
		spans := profileSpans(text)
		merged := profileContact(text, spans)
		for k, v := range fields {
			merged[k] = v
		}
		table := profileBlock(strings.TrimPrefix(contactSection(merged), "## Contact\n"), eol)
		var out string
		if at := spanIndex(spans, "Contact"); at < 0 {
			out = insertProfileSection(text, "## Contact"+eol+eol+table, eol)
		} else {
			span := spans[at]
			lead, _, tail := blankEdges(text[span.bodyStart:span.bodyEnd])
			out = text[:span.bodyStart] + lead + table + tail + text[span.bodyEnd:]
		}
		if writeErr := tx.writeMasterProfile(out, was); writeErr != nil {
			return writeErr
		}
		before, wrote = []byte(text), profileRevision([]byte(out))
		return nil
	})
	return before, wrote, err
}

// ContactFields reads the `## Contact` table of master-profile.md text, and names the
// required fields with no value, in Name, Email order.
func ContactFields(profile string) (fields map[string]string, missing []string) {
	fields = profileContact(profile, profileSpans(profile))
	return fields, missingContact(fields)
}

// contactSection is the `## Contact` heading and its table, ending in a newline.
func contactSection(fields map[string]string) string {
	var extra []string
	for k := range fields {
		if !slices.Contains(contactFields, k) {
			extra = append(extra, k)
		}
	}
	slices.Sort(extra)
	var b strings.Builder
	b.WriteString("## Contact\n\n| Field | Value |\n| :-- | :-- |\n")
	for _, field := range append(slices.Clone(contactFields), extra...) {
		if value := strings.TrimSpace(fields[field]); value != "" {
			fmt.Fprintf(&b, "| %s | %s |\n", field, strings.ReplaceAll(value, "|", "\\|"))
		}
	}
	return b.String()
}

// requiredContact is the order the Profile screen reports missing fields in.
var requiredContact = []string{"Name", "Email"}

var (
	// A trailing italic aside on a cell is a note to the human, not the value.
	contactNote = regexp.MustCompile(`\s*\*\([^)\n]*\)\*\s*$`)
	// Bold, italic and code wrappers are presentation, so the value is inside.
	contactMarkup = regexp.MustCompile("\\*\\*([^*\\n]+)\\*\\*|\\*([^*\\n]+)\\*|`([^`\\n]+)`")
)

func profileContact(text string, spans []profileSpan) map[string]string {
	at := spanIndex(spans, "Contact")
	if at < 0 {
		return map[string]string{}
	}
	span := spans[at]
	return parseContact(strings.Split(DocumentText(text[span.bodyStart:span.bodyEnd]), "\n"))
}

// parseContact reads `| Field | Value |` rows, skipping the header and divider.
func parseContact(lines []string) map[string]string {
	fields := map[string]string{}
	for _, line := range lines {
		line = strings.TrimRight(line, " \t\r")
		if len(line) < 2 || line[0] != '|' || line[len(line)-1] != '|' {
			continue
		}
		cells := strings.Split(line[1:len(line)-1], "|")
		key := strings.TrimSpace(cells[0])
		if key == "" || key == "Field" || divider(key) {
			continue
		}
		fields[key] = cleanCell(strings.Join(cells[1:], "|"))
	}
	return fields
}

// divider reports a table scaffolding row such as `:-- | :--`.
func divider(key string) bool {
	for _, r := range key {
		if !strings.ContainsRune(":- ", r) {
			return false
		}
	}
	return true
}

// cleanCell drops a trailing note and unwraps emphasis and code markers.
func cleanCell(value string) string {
	v := contactNote.ReplaceAllString(strings.TrimSpace(value), "")
	return strings.TrimSpace(contactMarkup.ReplaceAllString(v, "${1}${2}${3}"))
}

// missingContact names the required fields with no value, in required order.
func missingContact(contact map[string]string) []string {
	missing := []string{}
	for _, field := range requiredContact {
		if contact[field] == "" {
			missing = append(missing, field)
		}
	}
	return missing
}
