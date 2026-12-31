package store

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// formAnswersFile is profile/form-answers.yml (SCHEMA.md → form-answers.yml).
const formAnswersFile = "form-answers.yml"

// formSections maps each section to the keys it takes; a nil list takes any key, as forms
// differ.
var formSections = map[string][]string{
	"identity":      {"title", "legal_first", "legal_middle", "legal_last", "preferred_name", "gender", "pronouns"},
	"address":       {"street", "city", "state", "postcode", "country"},
	"phone":         {"display", "compact"},
	"links":         {"linkedin", "github", "website"},
	"work_rights":   {"visa", "visa_expiry", "needs_sponsorship", "notice"},
	"declarations":  nil,
	consentsSection: {"privacy_statement", "marketing_opt_ins"},
	"diversity":     nil,
	"questions":     nil,
	// The day Rolecall saved each answer that goes out of date (form_questions.go).
	answeredSection: {"travel_plans", "current_pay"},
}

// formSchemaKey is the top-level key that fixes the file's version.
const formSchemaKey = "schema"

// formPolicyKey is the top-level key that says what to do about an unknown answer; its one
// value is formPolicyAsk.
const (
	formPolicyKey = "unknown_policy"
	formPolicyAsk = "ask"
)

// formScalars are the top-level keys that are not sections.
var formScalars = []string{formSchemaKey, "flexible_work", formPolicyKey}

// FormAnswers is the Owner's profile/form-answers.yml, checked. Answers holds what the
// file gives, keyed as the file is: `schema` and `unknown_policy` always, then each
// answer that is not blank, a section's answers under the section's name, and
// `work_rights.needs_sponsorship` as a bool. A key nothing reads is left out and named in
// Warnings.
type FormAnswers struct {
	Answers  map[string]any
	Warnings []FormAnswersWarning
}

// FormAnswersWarning is a line of form-answers.yml that was read but not used. Message
// names the key, never its value.
type FormAnswersWarning struct {
	Line    int
	Message string
}

// FormAnswersError is a line of form-answers.yml that cannot be read, or a value outside
// its list. Reason names the key, never its value (ADR-0005); Line is 0 when the whole
// file is at fault.
type FormAnswersError struct {
	Path   string
	Line   int
	Reason string
}

func (e *FormAnswersError) Error() string {
	if e.Line == 0 {
		return e.Path + ": " + e.Reason
	}
	return fmt.Sprintf("%s:%d: %s", e.Path, e.Line, e.Reason)
}

// FormAnswers reads and checks profile/form-answers.yml. A missing file returns an error
// satisfying os.ErrNotExist, and a link that leads outside the Workspace is
// ErrOutsideWorkspace. A file that cannot be read is a *FormAnswersError. Read-only.
func (s *Store) FormAnswers() (FormAnswers, error) {
	path := filepath.ToSlash(filepath.Join("profile", formAnswersFile))
	b, err := s.ReadBuildFile(filepath.Join(s.root, "profile", formAnswersFile))
	if err != nil {
		return FormAnswers{}, err
	}
	if !utf8.Valid(b) {
		return FormAnswers{}, &FormAnswersError{Path: path, Reason: "cannot be read as UTF-8 text"}
	}
	// A byte order mark is not part of the first line; DocumentText leaves no escape
	// sequence in a value that reaches the reader.
	answers, err := ParseFormAnswers(DocumentText(strings.TrimPrefix(string(b), "\ufeff")))
	var bad *FormAnswersError
	if errors.As(err, &bad) {
		bad.Path = path
	}
	return answers, err
}

// ParseFormAnswers checks the text of a form-answers.yml: a top-level `key: value`, or a
// section given as a one-line flow map or as `key: value` lines indented two spaces below
// it. A key nothing reads is a warning; a line that cannot be read, a `schema` that is not
// 1, an `unknown_policy` that is not ask, a `consents` value that is not accept or
// decline, or a `needs_sponsorship` that is not true or false is a *FormAnswersError with
// no Path.
func ParseFormAnswers(text string) (FormAnswers, error) {
	out := FormAnswers{Answers: map[string]any{formSchemaKey: 1, formPolicyKey: formPolicyAsk}, Warnings: []FormAnswersWarning{}}
	entries, err := formEntries(text)
	if err != nil {
		return FormAnswers{}, err
	}
	for _, e := range entries {
		label := e.key
		if e.section != "" {
			label = e.section + "." + e.key
		}
		if !knownFormKey(e.section, e.key) {
			out.Warnings = append(out.Warnings, FormAnswersWarning{Line: e.line, Message: "unknown key " + label + " ignored"})
			continue
		}
		if e.value == "" {
			continue // left blank: unknown
		}
		bad := func(reason string) (FormAnswers, error) {
			return FormAnswers{}, &FormAnswersError{Line: e.line, Reason: reason}
		}
		var value any = e.value
		switch {
		case label == formSchemaKey:
			if e.value != "1" {
				return bad("schema must be 1")
			}
			continue
		case label == formPolicyKey:
			if e.value != formPolicyAsk {
				return bad(formPolicyKey + " must be " + formPolicyAsk)
			}
		case e.section == consentsSection:
			if e.value != "accept" && e.value != "decline" && e.value != FormAlwaysAsk {
				return bad(label + " must be accept or decline")
			}
		case label == "work_rights.needs_sponsorship":
			if e.value != "true" && e.value != "false" {
				return bad(label + " must be true or false")
			}
			value = e.value == "true"
		}
		if e.section == "" {
			out.Answers[e.key] = value
			continue
		}
		section, _ := out.Answers[e.section].(map[string]any)
		if section == nil {
			section = map[string]any{}
			out.Answers[e.section] = section
		}
		section[e.key] = value
	}
	return out, nil
}

func knownFormKey(section, key string) bool {
	if section == "" {
		return slices.Contains(formScalars, key)
	}
	keys, ok := formSections[section]
	return ok && (keys == nil || slices.Contains(keys, key))
}

// formEntry is one answer: its line, its section ("" at the top), key and value.
type formEntry struct {
	line         int
	section, key string
	value        string
}

const formIndent = "  "

// formEntries lists every answer in the file, in order; the keys of one flow map are in
// alphabetical order.
func formEntries(text string) ([]formEntry, error) {
	var entries []formEntry
	seen := map[[2]string]bool{}
	section := ""
	for i, line := range strings.Split(text, "\n") {
		number := i + 1
		fail := func(reason string) ([]formEntry, error) {
			return nil, &FormAnswersError{Line: number, Reason: reason}
		}
		if strings.Trim(line, " \t") == "" || strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			continue
		}
		nested := strings.HasPrefix(line, formIndent)
		body := line
		if nested {
			body = line[len(formIndent):]
		}
		key, raw, found := strings.Cut(body, ":")
		if strings.HasPrefix(body, " ") || strings.HasPrefix(body, "\t") || !found || !keyPattern.MatchString(key) {
			return fail("want 'key: value', indented two spaces inside a section")
		}
		if nested && section == "" {
			return fail("indented line outside a section")
		}
		if !nested {
			section = ""
		}
		name := [2]string{"", key}
		if nested {
			name = [2]string{section, key}
		}
		if seen[name] {
			return fail(key + " is given twice")
		}
		seen[name] = true
		unreadable := "cannot read the value of " + key + ": use plain text or double quotes, and keep a { } section on one line"
		rest := strings.Trim(raw, " \t")
		blankOrComment := rest == "" || strings.HasPrefix(rest, "#")
		_, isSection := formSections[key]
		switch {
		case nested:
			value, err := scalar(raw)
			if err != nil {
				return fail(unreadable)
			}
			entries = append(entries, formEntry{number, section, key, value})
		case isSection && blankOrComment:
			section = key
		case isSection && strings.HasPrefix(rest, "{"):
			pairs, _, err := parseFlow(raw)
			if err != nil {
				return fail(unreadable)
			}
			for _, k := range slices.Sorted(maps.Keys(pairs)) {
				entries = append(entries, formEntry{number, key, k, pairs[k]})
			}
		case isSection:
			return fail(key + " is a section: give it keys")
		case blankOrComment:
			section = key // a section nothing reads; its lines are warned about
		case strings.HasPrefix(rest, "{"):
			entries = append(entries, formEntry{number, "", key, ""})
		default:
			value, err := scalar(raw)
			if err != nil {
				return fail(unreadable)
			}
			entries = append(entries, formEntry{number, "", key, value})
		}
	}
	return entries, nil
}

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
