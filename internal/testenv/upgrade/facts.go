package upgrade

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// facts are what an Owner typed or kept, one value a name, such as
// "application/jobs/SWE/fern/title". A name with nothing to say is left out. Every name
// starts with its kind, which is what a Workspace from before the database is compared by:
// its files say nothing of the kinds that began with the database.
type facts map[string]string

func (f facts) set(value string, name ...string) {
	if value != "" {
		f[strings.Join(name, "/")] = value
	}
}

// add appends one entry to a list, so that an entry removed, added or moved changes it.
func (f facts) add(entry string, name ...string) {
	key := strings.Join(name, "/")
	f[key] += entry + "\n"
}

// entry is values as one unambiguous line.
func entry(values ...any) string {
	for i, value := range values {
		if b, ok := value.([]byte); ok {
			values[i] = string(b)
		}
	}
	b, err := json.Marshal(values)
	if err != nil {
		return fmt.Sprint(values...)
	}
	return string(b)
}

// canonical is JSON with its object keys in order and nothing empty, so that two writings of
// one value are equal. Text that is not JSON stays as it is.
func canonical(text []byte) string {
	var value any
	d := json.NewDecoder(strings.NewReader(string(text)))
	d.UseNumber()
	if err := d.Decode(&value); err != nil {
		return string(text)
	}
	if value = prune(value); value == nil {
		return ""
	}
	b, err := json.Marshal(value)
	if err != nil {
		return string(text)
	}
	return string(b)
}

// prune drops null, "" and empty lists and objects, which a record omits.
func prune(value any) any {
	switch v := value.(type) {
	case string:
		if v == "" {
			return nil
		}
	case []any:
		if len(v) == 0 {
			return nil
		}
		for i := range v {
			v[i] = prune(v[i])
		}
	case map[string]any:
		for key := range v {
			if v[key] = prune(v[key]); v[key] == nil {
				delete(v, key)
			}
		}
		if len(v) == 0 {
			return nil
		}
	}
	return value
}

// number writes a number one way, whether a file or a database held it.
func number(text string) string {
	n, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return text
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

func factDifferences(original Original, root string) []string {
	now, err := shownFacts(root)
	if err != nil {
		return []string{"V1 cannot read the Workspace: " + err.Error()}
	}
	// What a Workspace from before the database never held, the import may note of its own.
	kinds := map[string]bool{}
	if original.HasDatabase() {
		for name := range now {
			kinds[kind(name)] = true
		}
	} else {
		for _, k := range fileKinds {
			kinds[k] = true
		}
	}
	var found []string
	for _, name := range slices.Sorted(maps.Keys(merged(original.facts, now))) {
		was, got := original.facts[name], now[name]
		if !original.HasDatabase() && kind(name) == "history" {
			got = contentsOnly(got)
		}
		switch {
		case was == got || !kinds[kind(name)] && was == "":
		case got == "":
			found = append(found, "V1 does not show "+name+", which was "+short(strconv.Quote(was)))
		case was == "":
			found = append(found, "V1 shows "+name+" as "+short(strconv.Quote(got))+", which was not there")
		default:
			found = append(found, "V1 shows "+name+" as "+short(strconv.Quote(got))+", was "+short(strconv.Quote(was)))
		}
	}
	return found
}

// contentsOnly is a history without who recorded each version, why and when, which an import
// decides for itself.
func contentsOnly(history string) string {
	var contents string
	for line := range strings.Lines(history) {
		var values []any
		if json.Unmarshal([]byte(line), &values) != nil || len(values) == 0 {
			return history
		}
		contents += entry(values[len(values)-1]) + "\n"
	}
	return contents
}

func kind(name string) string {
	k, _, _ := strings.Cut(name, "/")
	return k
}

// fileKinds are the kinds of fact a Workspace from before the database holds. Within one,
// this build may neither lose a fact nor show one the files did not say.
var fileKinds = []string{"tracks", "application", "notes", "document", "history", "sent", "cv", "attachedcv", "profile", "profileversion", "contact", "setting", "roles"}

// shownText is a Markdown file as a screen reads it: without a byte order mark, and with LF
// line endings.
func shownText(data []byte) string {
	return strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
}

// contactTable is the `## Contact` table of master-profile.md, as SCHEMA.md gives it.
func contactTable(profile string) map[string]string {
	fields := map[string]string{}
	in := false
	for _, line := range strings.Split(shownText([]byte(profile)), "\n") {
		if strings.HasPrefix(line, "## ") {
			in = strings.TrimSpace(line[3:]) == "Contact"
			continue
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if !in || !strings.HasPrefix(strings.TrimSpace(line), "|") || len(cells) != 2 {
			continue
		}
		field, value := strings.TrimSpace(cells[0]), strings.TrimSpace(cells[1])
		if field == "Field" || strings.Trim(field, ":- ") == "" {
			continue
		}
		if start := strings.LastIndex(value, "*("); start >= 0 && strings.HasSuffix(value, ")*") {
			value = strings.TrimSpace(value[:start])
		}
		for _, wrap := range []string{"**", "*", "`"} {
			if len(value) > 2*len(wrap) && strings.HasPrefix(value, wrap) && strings.HasSuffix(value, wrap) {
				value = value[len(wrap) : len(value)-len(wrap)]
			}
		}
		fields[field] = value
	}
	return fields
}

func errorsFirst(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func filepathRel(base, name string) (string, error) {
	rel, err := filepath.Rel(base, name)
	return filepath.ToSlash(rel), err
}
