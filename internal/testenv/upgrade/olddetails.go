package upgrade

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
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
				value = strings.Trim(strings.TrimSpace(value), `"`)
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

// leftOut are the folders under jobs/ that hold no meta.yml, by slash path.
func (r *reader) leftOut() []string {
	found, err := filepath.Glob(filepath.Join(r.root, "jobs", "*", "*"))
	r.err = errorsFirst(r.err, err)
	var folders []string
	for _, name := range found {
		rel, err := filepathRel(r.root, name)
		r.err = errorsFirst(r.err, err)
		info, err := os.Lstat(name)
		if err != nil || !info.IsDir() || path.Base(path.Dir(rel)) == store.ManualSweepsDir {
			r.err = errorsFirst(r.err, err)
			continue
		}
		if _, err := os.Lstat(filepath.Join(name, "meta.yml")); errors.Is(err, fs.ErrNotExist) {
			folders = append(folders, rel)
		}
	}
	return folders
}

// importNotes records the folders an import leaves out, and the Tracks of the Applications
// that workspace.json does not list, which it adds after the listed ones.
func (r *reader) importNotes(records []string) {
	for _, folder := range r.leftOut() {
		r.facts.add(folder, "importnote", "folders")
	}
	var tracks []string
	if listed := r.facts["tracks"]; listed != "" {
		tracks = strings.Split(listed, "\n")
	}
	for _, rel := range records {
		track := r.facts["application/"+rel+"/track"]
		if track == "" || slices.Contains(tracks, track) {
			continue
		}
		tracks = append(tracks, track)
		r.facts.add(track, "importnote", "tracks")
	}
	r.facts.set(strings.Join(tracks, "\n"), "tracks")
}

// shownImportNotes is what the first-open notice says an import added and left out.
func shownImportNotes(s *store.Store, f facts) error {
	record := s.FirstOpenBackup()
	for _, folder := range record.Skipped {
		f.add(folder, "importnote", "folders")
	}
	for _, track := range record.TracksAdded {
		f.add(track, "importnote", "tracks")
	}
	return nil
}
