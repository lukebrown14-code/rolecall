package upgrade

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The reader's own parser for the one-line YAML of meta.yml, form-answers.yml and
// sent/manifest.yml. It refuses whatever it does not know, so that nothing an Owner wrote is
// passed over in silence: a key, text after a value, or a key given twice.

// yamlLine is one line that says something: `key: value`, or `  - {…}` in a list.
type yamlLine struct {
	nested bool
	// key is "" for a list entry.
	key, value string
	// fields are those of a `{…}` value or a list entry, and nil otherwise.
	fields map[string]string
}

func yamlLines(data []byte) ([]yamlLine, error) {
	var found []yamlLine
	for _, line := range strings.Split(shownText(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		read := yamlLine{nested: strings.HasPrefix(line, "  ")}
		if flow, ok := strings.CutPrefix(line, "  - "); ok {
			fields, err := flowMap(flow)
			if err != nil {
				return nil, fmt.Errorf("%q: %w", line, err)
			}
			read.fields = fields
			found = append(found, read)
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "  "), ":")
		if !ok || key == "" || strings.TrimSpace(key) != key {
			return nil, fmt.Errorf("not a key: %q", line)
		}
		read.key, value = key, strings.TrimSpace(value)
		var err error
		switch {
		case strings.HasPrefix(value, "{"):
			read.fields, err = flowMap(value)
		case value == "[]":
			read.value = value
		case strings.HasPrefix(value, `"`):
			var rest string
			read.value, rest, err = quoted(value)
			if err == nil && rest != "" && !strings.HasPrefix(rest, "#") {
				err = errors.New("text after the value")
			}
		case strings.HasPrefix(value, "#"):
		default:
			read.value = withoutComment(value)
		}
		if err != nil {
			return nil, fmt.Errorf("%q: %w", line, err)
		}
		found = append(found, read)
	}
	return found, nil
}

// withoutComment is a plain value without the comment a space or a tab starts after it.
func withoutComment(value string) string {
	for i := 1; i < len(value); i++ {
		if value[i] == '#' && (value[i-1] == ' ' || value[i-1] == '\t') {
			return strings.TrimSpace(value[:i])
		}
	}
	return value
}

func quoted(text string) (value, rest string, err error) {
	prefix, err := strconv.QuotedPrefix(text)
	if err != nil {
		return "", "", err
	}
	value, err = strconv.Unquote(prefix)
	return value, strings.TrimSpace(text[len(prefix):]), err
}

// flowMap reads `{key: value, key: "value"}`, after which only a comment may come.
func flowMap(text string) (map[string]string, error) {
	text, ok := strings.CutPrefix(text, "{")
	if !ok {
		return nil, errors.New("not a map")
	}
	fields := map[string]string{}
	for {
		text = strings.TrimSpace(text)
		if rest, ok := strings.CutPrefix(text, "}"); ok {
			if rest = strings.TrimSpace(rest); rest != "" && !strings.HasPrefix(rest, "#") {
				return nil, errors.New("text after the map")
			}
			return fields, nil
		}
		key, rest, ok := strings.Cut(text, ":")
		if !ok {
			return nil, fmt.Errorf("not a key: %q", text)
		}
		rest = strings.TrimSpace(rest)
		var value string
		if strings.HasPrefix(rest, `"`) {
			var err error
			if value, rest, err = quoted(rest); err != nil {
				return nil, err
			}
		} else {
			end := strings.IndexAny(rest, ",}")
			if end < 0 {
				return nil, errors.New("the map is not closed")
			}
			value, rest = strings.TrimSpace(rest[:end]), rest[end:]
		}
		key = strings.TrimSpace(key)
		if _, ok := fields[key]; ok {
			return nil, fmt.Errorf("%s is given twice", key)
		}
		fields[key] = value
		if after, ok := strings.CutPrefix(rest, ","); ok {
			rest = after
		} else if !strings.HasPrefix(rest, "}") {
			return nil, fmt.Errorf("text after %s", key)
		}
		text = rest
	}
}

// only refuses a key that known, a space-separated list, does not have.
func only(fields map[string]string, known string) error {
	for key := range fields {
		if !slices.Contains(strings.Fields(known), key) {
			return fmt.Errorf("unknown key %q", key)
		}
	}
	return nil
}

// formSections is each section of form-answers.yml and the keys SCHEMA.md gives it; "" takes
// any key.
var formSections = map[string]string{
	"identity":     "title legal_first legal_middle legal_last preferred_name gender pronouns",
	"address":      "street city state postcode country",
	"phone":        "display compact",
	"links":        "linkedin github website",
	"work_rights":  "visa visa_expiry needs_sponsorship notice",
	"declarations": "",
	"consents":     "privacy_statement marketing_opt_ins",
	"diversity":    "",
	"questions":    "",
	"answered":     "travel_plans current_pay",
}

// formAnswers is every answer form-answers.yml gives, worked out from its text, as a fact
// named answer/<section>/<key>. schema and unknown_policy are there whether it says or not.
func formAnswers(f facts, data []byte) error {
	lines, err := yamlLines(data)
	if err != nil {
		return err
	}
	f.set("1", "answer", "schema")
	f.set("ask", "answer", "unknown_policy")
	section := ""
	answer := func(section, key, value string) error {
		known, ok := formSections[section]
		if !ok || known != "" && !slices.Contains(strings.Fields(known), key) {
			return fmt.Errorf("unknown answer %s.%s", section, key)
		}
		f.set(value, "answer", section, key)
		return nil
	}
	for _, line := range lines {
		if line.nested {
			if section == "" || line.key == "" || line.fields != nil {
				return fmt.Errorf("an answer outside a section: %q", line.key)
			}
			if err := answer(section, line.key, line.value); err != nil {
				return err
			}
			continue
		}
		section = ""
		switch _, isSection := formSections[line.key]; {
		case isSection && line.fields != nil:
			for key, value := range line.fields {
				if err := answer(line.key, key, value); err != nil {
					return err
				}
			}
		case isSection && line.value == "":
			section = line.key
		case (line.key == "schema" || line.key == "unknown_policy" || line.key == "flexible_work") && line.fields == nil:
			f.set(line.value, "answer", line.key)
		default:
			return fmt.Errorf("unknown key %q", line.key)
		}
	}
	return nil
}

// manifest is what sent/manifest.yml of the Application rel says.
func manifest(f facts, rel string, data []byte) error {
	lines, err := yamlLines(data)
	if err != nil {
		return err
	}
	listing := false
	for _, line := range lines {
		switch {
		case line.nested && line.key == "" && listing:
			if err := only(line.fields, "path bytes"); err != nil {
				return err
			}
			f.set(line.fields["bytes"], "manifest", rel, "files", line.fields["path"])
		case line.nested || line.fields != nil:
			return fmt.Errorf("unknown line %q", line.key)
		case line.key == "files" && (line.value == "" || line.value == "[]"):
			listing = line.value == ""
		case line.key == "at":
			at, err := time.Parse(time.RFC3339, line.value)
			if err != nil {
				return err
			}
			f.set(at.UTC().Format(time.RFC3339), "sentat", rel)
			listing = false
		case slices.Contains(strings.Fields("schema url source application_id attempt salary_expected salary_basis salary_stated_as"), line.key):
			f.set(line.value, "manifest", rel, line.key)
			listing = false
		default:
			return fmt.Errorf("unknown key %q", line.key)
		}
	}
	return nil
}
