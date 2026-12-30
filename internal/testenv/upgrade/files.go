package upgrade

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// fileFacts is what an Owner kept in the files of a Workspace from before the database, read
// by a reader of its own that follows docs/reference/SCHEMA.md and uses none of store's.
func fileFacts(root string) (facts, error) {
	r := &reader{root: root, facts: facts{}}
	r.workspaceFile()
	r.legacyApplications()
	r.legacyProfile()
	r.cvs()
	if data, ok := r.file("jobs/roles.json"); ok {
		r.facts.set(canonical(data), "roles")
	}
	return r.facts, r.err
}

func (r *reader) workspaceFile() {
	data, ok := r.file("workspace.json")
	if !ok {
		return
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		r.err = errorsFirst(r.err, fmt.Errorf("workspace.json: %w", err))
		return
	}
	for key, value := range values {
		switch key {
		case "schema":
		case "tracks":
			var tracks []string
			r.err = errorsFirst(r.err, json.Unmarshal(value, &tracks))
			r.facts.set(strings.Join(tracks, "\n"), "tracks")
		default:
			r.facts.set(canonical(value), "setting", key)
		}
	}
}

func (r *reader) legacyProfile() {
	for _, name := range profileNames {
		data, ok := r.file("profile/" + name)
		if !ok {
			continue
		}
		r.facts.set(string(data), "profile", name)
		// An import records no version of the form answers: they have none until changed.
		if name != "form-answers.yml" {
			r.facts.add(entry(sum(data)), "profileversion", name)
		}
		if name == "master-profile.md" {
			for field, value := range contactTable(string(data)) {
				r.facts.set(value, "contact", field)
			}
		}
	}
}

func (r *reader) legacyApplications() {
	found, err := filepath.Glob(filepath.Join(r.root, "jobs", "*", "*", "meta.yml"))
	r.err = errorsFirst(r.err, err)
	for _, name := range found {
		rel, err := filepathRel(r.root, filepath.Dir(name))
		r.err = errorsFirst(r.err, err)
		data, ok := r.file(rel + "/meta.yml")
		if !ok {
			continue
		}
		if err := r.meta(rel, string(data)); err != nil {
			r.err = errorsFirst(r.err, fmt.Errorf("%s/meta.yml: %w", rel, err))
		}
		versioned := append([]string(nil), documentNames...)
		versioned = append(versioned, r.matches(rel, "out/*.pdf")...)
		for _, document := range documentNames {
			if data, ok := r.file(rel + "/" + document); ok {
				r.facts.set(sum(data), "document", rel, document)
			}
		}
		for _, document := range versioned {
			// The copy an MCP client's last replacement left becomes the version before.
			if data, ok := r.file(rel + "/.previous/" + document); ok {
				r.facts.add(entry(sum(data)), "history", rel, document)
			}
			if data, ok := r.file(rel + "/" + document); ok {
				r.facts.add(entry(sum(data)), "history", rel, document)
			}
		}
		for _, slot := range []string{"resume", "cover-letter"} {
			for _, file := range r.matches(rel, "attached/"+slot+"/*") {
				if data, ok := r.file(rel + "/" + file); ok {
					r.facts.add(entry(sum(data)), "history", rel, "attached/"+slot+".pdf")
				}
			}
		}
		if data, ok := r.file(rel + "/notes.md"); ok {
			r.facts.set(shownText(data), "notes", rel)
		}
		r.sent(rel)
	}
}

// matches are the files of the Application folder rel that pattern names, as slash paths.
func (r *reader) matches(rel, pattern string) []string {
	base := filepath.Join(r.root, filepath.FromSlash(rel))
	found, err := filepath.Glob(filepath.Join(base, filepath.FromSlash(pattern)))
	r.err = errorsFirst(r.err, err)
	var names []string
	for _, name := range found {
		if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() && !strings.HasPrefix(path.Base(filepath.ToSlash(name)), ".") {
			file, err := filepathRel(base, name)
			r.err = errorsFirst(r.err, err)
			names = append(names, file)
		}
	}
	return names
}

var listEntry = regexp.MustCompile(`^  - \{(.*)\}`)

// meta reads one meta.yml: `key: value` lines, and the status_log and contacts lists.
func (r *reader) meta(rel, text string) error {
	keys := map[string]string{}
	var list string
	for _, line := range strings.Split(shownText([]byte(text)), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if m := listEntry.FindStringSubmatch(line); m != nil {
			fields, err := flow(m[1])
			if err != nil {
				return err
			}
			switch list {
			case "status_log":
				r.facts.add(entry(fields["status"], fields["at"], fields["approx"] == "true"), "application", rel, "statuses")
			case "contacts":
				r.facts.add(entry(fields["name"], fields["role"], fields["email"], fields["url"]), "application", rel, "contacts")
			default:
				return fmt.Errorf("an entry outside a list: %q", line)
			}
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return fmt.Errorf("not a key: %q", line)
		}
		value = strings.TrimSpace(value)
		if value == "" || value == "[]" {
			list = key
			continue
		}
		if strings.HasPrefix(value, "{") {
			fields, err := flow(value[1:strings.LastIndex(value, "}")])
			if err != nil {
				return err
			}
			switch key {
			case "next_step":
				r.facts.set(entry(fields["at"], fields["what"]), "application", rel, key)
			default:
				return fmt.Errorf("an unknown map: %q", line)
			}
			continue
		}
		scalar, _, err := scalar(value, "#")
		if err != nil {
			return err
		}
		keys[key] = scalar
	}
	// The dashboard era's single contact: one text, which is a name, an address or a URL.
	if who := keys["contact"]; who != "" {
		c := [4]string{who}
		switch {
		case strings.HasPrefix(who, "http://") || strings.HasPrefix(who, "https://"):
			c = [4]string{3: who}
		case strings.Contains(who, "@") && !strings.ContainsAny(who, " \t"):
			c = [4]string{2: who}
		}
		r.facts.add(entry(c[0], c[1], c[2], c[3]), "application", rel, "contacts")
	}
	delete(keys, "contact")
	requirement, legacy := keys["cover_letter_requirement"], keys["resume_only"]
	if requirement == "" && legacy != "" {
		requirement = map[string]string{"true": "omitted", "false": "requested"}[legacy]
	}
	delete(keys, "resume_only")
	delete(keys, "schema")
	keys["cover_letter_requirement"] = requirement
	for key, value := range keys {
		switch key {
		case "applicants", "term_months", "pay_min", "pay_max", "salary_expected":
			value = number(value)
		case "filter_overruled", "closes_unclear":
			if value != "true" {
				value = ""
			}
		}
		r.facts.set(value, "application", rel, key)
	}
	return nil
}

// flow reads the inside of a one-line map: `key: value, key: "value"`.
func flow(text string) (map[string]string, error) {
	fields := map[string]string{}
	for text = strings.TrimSpace(text); text != ""; text = strings.TrimSpace(strings.TrimPrefix(text, ",")) {
		key, rest, ok := strings.Cut(text, ":")
		if !ok {
			return nil, fmt.Errorf("not a key: %q", text)
		}
		value, rest, err := scalar(strings.TrimSpace(rest), ",")
		if err != nil {
			return nil, err
		}
		fields[strings.TrimSpace(key)], text = value, rest
	}
	return fields, nil
}

// scalar takes one plain or double-quoted value off the front of text. A plain one ends at
// stop, and, when stop is "#", at a comment.
func scalar(text, stop string) (value, rest string, err error) {
	if strings.HasPrefix(text, `"`) {
		quoted, err := strconv.QuotedPrefix(text)
		if err != nil {
			return "", "", fmt.Errorf("%q: %w", text, err)
		}
		value, err = strconv.Unquote(quoted)
		rest = strings.TrimSpace(text[len(quoted):])
		if strings.HasPrefix(rest, "#") {
			rest = ""
		}
		return value, rest, err
	}
	end := strings.Index(text, stop)
	if stop == "#" {
		end = strings.Index(text, " #")
	}
	if end < 0 {
		end = len(text)
	}
	return strings.TrimSpace(text[:end]), text[end:], nil
}
