package upgrade

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// fromFiles reads what an Owner kept in the files of a Workspace from before the database,
// by a reader of its own that follows docs/reference/SCHEMA.md and uses none of store's. It
// refuses a record file, a key or text that it does not know, so that a Workspace holding one
// cannot pass without the comparison being taught it.
func (r *reader) fromFiles() {
	r.unknownFiles()
	r.workspaceFile()
	r.legacyApplications()
	r.legacyProfile()
	r.cvs()
	if data, ok := r.file("jobs/roles.json"); ok {
		if !json.Valid(data) {
			r.err = errorsFirst(r.err, errors.New("jobs/roles.json: not one JSON value"))
		}
		r.facts.set(canonical(data), "roles")
	}
	r.importCreates()
}

// guardrails are the AI guardrails, each of which asks until the Owner chooses.
var guardrails = []string{"profile", "form_answers", "applications", "documents", "tracks", "settings"}

// importCreates is everything an import shows that no file says, with its value. With the
// rows importedRows allows, it is all that an import may make of its own.
func (r *reader) importCreates() {
	for _, name := range guardrails {
		if _, ok := r.facts["guardrail/"+name]; !ok {
			r.facts.set("ask", "guardrail", name)
		}
	}
	// No resume was brought in, so the Profile interview is at its first question.
	r.facts.set(firstQuestion, "onboarding", "question")
}

// recordFiles are the files SCHEMA.md gives profile/, jobs/ and cv/.
var recordFiles = func() *regexp.Regexp {
	documents := `(jd|fit|gaps|resume|cover-letter|follow-up|prep|answers)\.md`
	application := `jobs/[^/]+/[^/]+/(meta\.yml|notes\.md|` + documents + `|out/[^/]+\.pdf|\.previous/(` + documents + `|out/[^/]+\.pdf)` +
		`|attached/(resume|cover-letter)/[^/]+|sent/(manifest\.yml|` + documents + `|out/[^/]+|attached/(resume|cover-letter)/[^/]+)` +
		`|(sent\.undone-|\.submission-)[^/]+/.+)`
	return regexp.MustCompile(`^(profile/(master-profile\.md|projects\.md|writing-preferences\.md|phrasing-bank\.md|form-answers\.yml)` +
		`|jobs/(roles\.json|sweep-candidates\.md|manual-sweeps/[^/]+\.json|_archive/.+)|` + application +
		`|cv/([^/]+\.md|imported-resume\.txt|\.previous/[^/]+\.md|attached/[^/]+|out/[^/]+/[^/]+\.pdf))$`)
}()

func (r *reader) unknownFiles() {
	// A folder with no record may hold any file.
	leftOut := r.leftOut()
	for _, folder := range []string{"profile", "jobs", "cv"} {
		err := filepath.WalkDir(filepath.Join(r.root, folder), func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			rel, err := filepathRel(r.root, name)
			if err == nil && !recordFiles.MatchString(rel) && !slices.ContainsFunc(leftOut, func(left string) bool {
				return strings.HasPrefix(rel, left+"/")
			}) {
				err = fmt.Errorf("%s: a record file the reader does not know", rel)
			}
			return err
		})
		r.err = errorsFirst(r.err, absent(err))
	}
}

// settingKeys are the keys workspace.json may have (SCHEMA.md).
const settingKeys = "schema tracks search_area search_rules sources blockers drop_default_blockers letterWordCap letterWordMin " +
	"keySkillsMin keySkillsMax resumePageTarget visa pay_fx contactOmit templatePreset ai_guardrails trusted_links"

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
	for _, key := range slices.Sorted(maps.Keys(values)) {
		value := values[key]
		if !slices.Contains(strings.Fields(settingKeys), key) {
			r.err = errorsFirst(r.err, fmt.Errorf("workspace.json: unknown key %q", key))
		}
		switch key {
		case "schema":
		case "tracks":
			var tracks []string
			r.err = errorsFirst(r.err, json.Unmarshal(value, &tracks))
			r.facts.set(strings.Join(tracks, "\n"), "tracks")
		case "ai_guardrails":
			var modes map[string]string
			r.err = errorsFirst(r.err, json.Unmarshal(value, &modes))
			for name, mode := range modes {
				r.facts.set(mode, "guardrail", name)
			}
		case "trusted_links":
			var links []string
			r.err = errorsFirst(r.err, json.Unmarshal(value, &links))
			for _, link := range links {
				r.facts.add(link, "trustedlinks")
			}
		default:
			r.facts.set(canonical(value), "setting", key)
		}
	}
}

func (r *reader) legacyProfile() {
	// The order the import takes them in, which numbers their records.
	record := 0
	for _, name := range []string{"projects.md", "writing-preferences.md", "phrasing-bank.md", "master-profile.md", "form-answers.yml"} {
		data, ok := r.file("profile/" + name)
		if !ok {
			continue
		}
		r.facts.set(string(data), "profile", name)
		// An import records no version of the form answers: they have none until changed.
		if name == "form-answers.yml" {
			r.err = errorsFirst(r.err, formAnswers(r.facts, data))
			continue
		}
		record++
		r.facts.add(entry(sum(data)), "profileversion", name)
		r.facts.add(entry(record, "document", name, string(data), false, "profile/"+name, "Import", "", "", atImport),
			"profilehistory", strconv.Itoa(record))
		if name == "master-profile.md" {
			for field, value := range contactTable(string(data)) {
				r.facts.set(value, "contact", field)
			}
		}
	}
}

// atImport stands for the time of the import, which no file says.
const atImport = "at import"

func (r *reader) legacyApplications() {
	found, err := filepath.Glob(filepath.Join(r.root, "jobs", "*", "*", "meta.yml"))
	r.err = errorsFirst(r.err, err)
	var records []string
	for _, name := range found {
		rel, err := filepathRel(r.root, filepath.Dir(name))
		r.err = errorsFirst(r.err, err)
		data, ok := r.file(rel + "/meta.yml")
		if !ok {
			continue
		}
		records = append(records, rel)
		if err := r.meta(rel, data); err != nil {
			r.err = errorsFirst(r.err, fmt.Errorf("%s/meta.yml: %w", rel, err))
		}
		versioned := append([]string(nil), documentNames...)
		versioned = append(versioned, r.matches(rel, "out/*.pdf")...)
		for _, document := range documentNames {
			if data, ok := r.file(rel + "/" + document); ok {
				r.facts.set(sum(data), "document", rel, document)
			}
		}
		version := func(name, reason, attached string, data []byte) {
			r.facts.add(entry("Unknown", reason, atImport, attached, sum(data)), "history", rel, name)
		}
		for _, document := range versioned {
			// The copy an MCP client's last replacement left becomes the version before.
			if data, ok := r.file(rel + "/.previous/" + document); ok {
				version(document, "Imported previous copy", "", data)
			}
			if data, ok := r.file(rel + "/" + document); ok {
				version(document, "Imported", "", data)
			}
		}
		for _, slot := range []string{"resume", "cover-letter"} {
			for _, file := range r.matches(rel, "attached/"+slot+"/*") {
				if data, ok := r.file(rel + "/" + file); ok {
					version("attached/"+slot+".pdf", "Imported", path.Base(file), data)
				}
			}
		}
		if data, ok := r.file(rel + "/notes.md"); ok {
			r.facts.set(shownText(data), "notes", rel)
		}
		r.sent(rel)
		r.readiness(rel, nil)
	}
	r.importNotes(records)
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

// metaKeys are the scalar keys SCHEMA.md gives meta.yml.
const metaKeys = "schema title company track url aggregator_url closes fit cover_letter_requirement resume_only posted " +
	"posted_label applicants source filter_reason filter_note filter_overruled location work_arrangement recruiter " +
	"employment_type term_months extension sponsorship pay_min pay_max pay_unit currency closes_unclear jd_completeness " +
	"added_by search_query listing listing_checked followed_up close_reason salary_expected salary_basis salary_stated_as offer_pay contact"

// meta reads one meta.yml: `key: value` lines, next_step, and the status_log and contacts
// lists.
func (r *reader) meta(rel string, data []byte) error {
	data, old := splitOld(data)
	r.facts.set(strings.Join(old, "\n"), "olddetails", rel)
	lines, err := yamlLines(data)
	if err != nil {
		return err
	}
	keys := map[string]string{}
	seen := map[string]bool{}
	list := ""
	for _, line := range lines {
		if line.nested {
			if line.key != "" {
				return fmt.Errorf("an indented key: %q", line.key)
			}
			switch list {
			case "status_log":
				if err := only(line.fields, "status at approx corrects"); err != nil {
					return err
				}
				r.facts.add(entry(line.fields["status"], line.fields["at"], line.fields["approx"] == "true", line.fields["corrects"]), "application", rel, "statuses")
			case "contacts":
				if err := only(line.fields, "name role email url"); err != nil {
					return err
				}
				r.facts.add(entry(line.fields["name"], line.fields["role"], line.fields["email"], line.fields["url"]), "application", rel, "contacts")
			default:
				return errors.New("an entry outside a list")
			}
			continue
		}
		if seen[line.key] {
			return fmt.Errorf("%s is given twice", line.key)
		}
		seen[line.key], list = true, ""
		switch {
		case line.key == "status_log" || line.key == "contacts":
			if line.fields != nil || line.value != "" && line.value != "[]" {
				return fmt.Errorf("%s is not a list", line.key)
			}
			list = line.key
		case line.key == "next_step":
			if line.value != "" {
				return errors.New("next_step is not a map")
			}
			if line.fields != nil {
				if err := only(line.fields, "at what"); err != nil {
					return err
				}
				r.facts.set(entry(line.fields["at"], line.fields["what"]), "application", rel, line.key)
				for field, column := range map[string]string{"at": "next_at", "what": "next_what"} {
					if line.fields[field] != "" {
						r.written[rel] = append(r.written[rel], column)
					}
				}
			}
		case line.fields != nil || !slices.Contains(strings.Fields(metaKeys), line.key):
			return fmt.Errorf("unknown key %q", line.key)
		default:
			keys[line.key] = line.value
		}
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
	for key, value := range keys {
		if value != "" && key != "schema" && key != "track" && key != "contact" {
			r.written[rel] = append(r.written[rel], key)
		}
	}
	requirement, legacy := keys["cover_letter_requirement"], keys["resume_only"]
	if requirement == "" && legacy != "" {
		requirement = map[string]string{"true": "omitted", "false": "requested"}[legacy]
	}
	delete(keys, "resume_only")
	delete(keys, "schema")
	keys["cover_letter_requirement"] = requirement
	for key, value := range keys {
		switch key {
		case "applicants", "term_months", "pay_min", "pay_max", "salary_expected", "offer_pay":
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
