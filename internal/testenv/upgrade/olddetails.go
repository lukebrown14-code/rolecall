package upgrade

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// What an import of a Workspace from before the database keeps apart from its records
// (SCHEMA.md): the lines of meta.yml that Rolecall does not use, the Tracks it adds and the
// folders under jobs/ it leaves out. The reader finds each for itself.

// oldKeys are the keys Rolecall does not use that the reader knows: the dashboard era's
// (SCHEMA.md) and those of testenv.OldDetailsWorkspace. It refuses any other, as it does
// every key it has not been taught.
const oldKeys = "applied applied_approx followup salary outcome outcome_date rejection_reason tags remarks asked"

// splitOld splits meta.yml text into what gives a record its values, and the Owner's other
// lines word for word: a key of oldKeys, with the indented lines under it, and
// a followed_up that is not a date.
func splitOld(data []byte) (rest []byte, old []string) {
	owners := strings.Fields(oldKeys)
	var out bytes.Buffer
	var blanks []string
	unused := false
	for line := range strings.SplitSeq(strings.TrimSuffix(shownText(data), "\n"), "\n") {
		switch {
		case strings.TrimSpace(line) == "":
			blanks = append(blanks, line)
			continue
		case strings.HasPrefix(line, "#"):
			continue
		case line[0] != ' ' && line[0] != '\t':
			key, value, ok := strings.Cut(line, ":")
			unused = ok && slices.Contains(owners, key)
			if key == "followed_up" {
				value = dayText(value)
				_, err := time.Parse(time.DateOnly, value)
				unused = value != "" && err != nil
			}
		case unused:
			old = append(old, blanks...)
		}
		blanks = nil
		if unused {
			old = append(old, line)
		} else {
			out.WriteString(line + "\n")
		}
	}
	return out.Bytes(), old
}

// dayText is the text of a value that should be a day: without its quotes and the comment
// that may follow it.
func dayText(value string) string {
	value = strings.TrimSpace(value)
	if quoted, ok := strings.CutPrefix(value, `"`); ok {
		if day, after, closed := strings.Cut(quoted, `"`); closed {
			if after = strings.TrimSpace(after); after == "" || strings.HasPrefix(after, "#") {
				return day
			}
		}
		return value
	}
	if strings.HasPrefix(value, "#") {
		return ""
	}
	day, _, _ := strings.Cut(value, " #")
	return strings.TrimSpace(day)
}

// leftOut are the folders under jobs/ that hold no meta.yml, by slash path. Hidden folders,
// the archive and the manual Sweep records are not among them.
func (r *reader) leftOut() []string {
	found, err := filepath.Glob(filepath.Join(r.root, "jobs", "*", "*"))
	r.err = errorsFirst(r.err, err)
	var folders []string
	for _, name := range found {
		rel, err := filepathRel(r.root, name)
		r.err = errorsFirst(r.err, err)
		info, err := os.Lstat(name)
		track := path.Base(path.Dir(rel))
		hidden := strings.HasPrefix(track, ".") || strings.HasPrefix(path.Base(rel), ".") || track == "_archive" || track == store.ManualSweepsDir
		if err != nil || !info.IsDir() || hidden {
			r.err = errorsFirst(r.err, err)
			continue
		}
		if _, err := os.Lstat(filepath.Join(name, "meta.yml")); errors.Is(err, fs.ErrNotExist) {
			folders = append(folders, rel)
		}
	}
	return folders
}

// importNotes records the folders an import leaves out, the meta.yml files with lines it does
// not use, and the Tracks of the Applications that workspace.json does not list, which it adds
// after the listed ones.
func (r *reader) importNotes(records []string) {
	for _, folder := range r.leftOut() {
		r.facts.add(folder, "importnote", "folders")
	}
	var tracks []string
	if listed := r.facts["tracks"]; listed != "" {
		tracks = strings.Split(listed, "\n")
	}
	for _, rel := range records {
		if r.facts["olddetails/"+rel] != "" {
			r.facts.add(rel+"/meta.yml", "importnote", "files")
		}
		track := r.facts["application/"+rel+"/track"]
		if track == "" || slices.Contains(tracks, track) {
			continue
		}
		tracks = append(tracks, track)
		r.facts.add(track, "importnote", "tracks")
	}
	r.facts.set(strings.Join(tracks, "\n"), "tracks")
}

// noteKinds are what an import's notes may say.
var noteKinds = []string{"files", "folders", "tracks"}

// noteProblem is what is wrong with noted, the import's part of the first-open record, beside
// what the old files call for, or "".
func noteProblem(f facts, noted any) string {
	want := map[string]any{}
	for _, kind := range noteKinds {
		if list := f["importnote/"+kind]; list != "" {
			names := strings.Split(strings.TrimSuffix(list, "\n"), "\n")
			slices.Sort(names)
			want[kind] = names
		}
	}
	got := map[string]any{}
	fields, ok := noted.(map[string]any)
	if noted != nil && !ok {
		return "what the import did is not an object"
	}
	for kind, value := range fields {
		list, ok := value.([]any)
		if !ok || !slices.Contains(noteKinds, kind) {
			got[kind] = value
			continue
		}
		var names []string
		for _, name := range list {
			names = append(names, fmt.Sprint(name))
		}
		slices.Sort(names)
		got[kind] = names
	}
	if reflect.DeepEqual(got, want) {
		return ""
	}
	return fmt.Sprintf("it says the import did %v, not %v", got, want)
}

// shownImportNotes is what the first-open notice says an import added and left out.
func shownImportNotes(s *store.Store, f facts) error {
	record := s.FirstOpenBackup()
	for kind, names := range map[string][]string{
		"files":   slices.Concat(record.OldFiles, record.MoreOldFiles),
		"folders": slices.Concat(record.Skipped, record.MoreSkipped),
		"tracks":  record.TracksAdded,
	} {
		for _, name := range names {
			f.add(name, "importnote", kind)
		}
	}
	return nil
}
