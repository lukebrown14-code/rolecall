package upgrade

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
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

func factDifferences(original Original, root string, upgrade Upgrade) []string {
	now, err := shownFacts(root)
	if err != nil {
		return []string{"V1 cannot read the Workspace: " + err.Error()}
	}
	var found []string
	for _, name := range slices.Sorted(maps.Keys(merged(original.facts, now))) {
		was, got := original.facts[name], now[name]
		if !original.HasDatabase() && (kind(name) == "history" || kind(name) == "profilehistory") {
			got = timeless(got, kind(name), upgrade)
		}
		switch {
		case was == got:
		case got == "":
			found = append(found, "V1 does not show "+name+", which was "+shortened(was, ""))
		case was == "":
			found = append(found, "V1 shows "+name+" as "+shortened(got, "")+", which was not there")
		default:
			found = append(found, "V1 shows "+name+" as "+shortened(got, was)+", was "+shortened(was, got))
		}
	}
	return found
}

// timeless writes atImport for the time of each version an import recorded, which it takes
// from the clock. A version with no time, or one outside the upgrade, stays as it is, and so
// differs.
func timeless(history, kind string, upgrade Upgrade) string {
	at := map[string]int{"history": 2, "profilehistory": 9}[kind]
	var found string
	for line := range strings.Lines(history) {
		var values []any
		if json.Unmarshal([]byte(line), &values) != nil || len(values) <= at || !during(values[at], upgrade) {
			return history
		}
		values[at] = atImport
		found += entry(values...) + "\n"
	}
	return found
}

// during is whether value is a time while the upgrade ran. A record may keep only seconds.
func during(value any, upgrade Upgrade) bool {
	text, _ := value.(string)
	at, err := time.Parse(time.RFC3339, text)
	return err == nil && !at.Before(upgrade.Began.Truncate(time.Second)) && !at.After(upgrade.Ended)
}

// shortened is value for a message, cut short. A long one gives its length and, when it
// differs from other, where: the two may look the same up to there.
func shortened(value, other string) string {
	if len(value) <= most {
		return strconv.Quote(value)
	}
	at := 0
	for other != "" && at < len(value) && at < len(other) && value[at] == other[at] {
		at++
	}
	if other == "" || at < most/2 {
		return fmt.Sprintf("%q… (%d bytes)", value[:most], len(value))
	}
	return fmt.Sprintf("%q… (%d bytes, first differing at byte %d: …%q…)", value[:most/2], len(value), at,
		value[at-most/4:min(len(value), at+most/4)])
}

const most = 80

func kind(name string) string {
	k, _, _ := strings.Cut(name, "/")
	return k
}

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
