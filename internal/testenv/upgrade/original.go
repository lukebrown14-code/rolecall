package upgrade

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// What the reader works out from the old Workspace beyond its records: each Status, whether
// each file made from a draft still counts, and what a disposable copy restores and sends.

// builtSlack is how much older than its draft a built PDF may be and still count.
const builtSlack = 2 * time.Second

// deleted is one row of deleted_items.
type deleted struct {
	id         int64
	kind, name string
	snapshot   []byte
}

// submission is one browser submission not yet confirmed, and the digests of its copies by
// the path each has once sent.
type submission struct {
	folder, state, attempt string
	files                  map[string]string
	// form is whether the client saved a record of the employer's form.
	form bool
}

// skippedAd is an ad the fixtures skipped. The database keeps only a digest of its address,
// so reading a saved reason back needs the ad, typed here from the fixture's generator.
type skippedAd struct{ address, company, title, text string }

var skippedAds = []skippedAd{{"https://jobs.example.test/skipped/1", "Grevillea Foods", "Junior Fitter", "A skipped ad."}}

func (ad skippedAd) key() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(store.URLKey(ad.address))))
}

// statuses is each Application's current Status: the last entry of its history, or Lead for
// one with none.
func (r *reader) statuses() {
	for name := range r.facts {
		rel, isApplication := strings.CutPrefix(name, "application/")
		rel, isTitle := strings.CutSuffix(rel, "/title")
		if !isApplication || !isTitle {
			continue
		}
		status := "Lead"
		for line := range strings.Lines(r.facts["application/"+rel+"/statuses"]) {
			var values []any
			if err := json.Unmarshal([]byte(line), &values); err == nil && len(values) > 0 {
				status = fmt.Sprint(values[0])
			}
		}
		r.facts.set(status, "status", rel)
	}
}

// modified is when a file was last written, and whether it is there.
func (r *reader) modified(rel string) (time.Time, bool) {
	info, err := os.Stat(filepath.Join(r.root, filepath.FromSlash(rel)))
	if err != nil {
		return time.Time{}, false
	}
	return info.ModTime(), true
}

// text is whether the file holds anything but space.
func (r *reader) text(rel string) bool {
	data, ok := r.file(rel)
	return ok && len(bytes.TrimSpace(data)) != 0
}

// newer is whether the draft has text written after what was made from it.
func (r *reader) newer(draft, made string) bool {
	d, hasDraft := r.modified(draft)
	m, hasMade := r.modified(made)
	return hasDraft && hasMade && r.text(draft) && d.Sub(m) > builtSlack
}

// wholePDF is whether data starts and ends as a PDF does.
func wholePDF(data []byte) bool {
	return len(data) > 8 && bytes.HasPrefix(data, []byte("%PDF-")) && bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF"))
}

// latest is the last written file of the folder dir that wanted picks, or "".
func (r *reader) latest(dir string, wanted func(string) bool) string {
	entries, err := os.ReadDir(filepath.Join(r.root, filepath.FromSlash(dir)))
	if err != nil {
		return ""
	}
	found := ""
	var at time.Time
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") || !wanted(e.Name()) {
			continue
		}
		if when, ok := r.modified(path.Join(dir, e.Name())); ok && !when.Before(at) {
			found, at = e.Name(), when
		}
	}
	return found
}

// source is what a database recorded that a PDF was made from.
type source struct {
	digest        string
	none, pending bool
}

// outOfDate is whether the draft is no longer what a recorded PDF was made from. One with no
// record is not.
func (r *reader) outOfDate(sources map[string]source, name, draft string) bool {
	s, ok := sources[name]
	if !ok {
		return false
	}
	data, has := r.file(draft)
	switch {
	case s.pending:
		return true
	case s.none:
		return has
	}
	return !has || s.digest != sum(data)
}

// ready records each attached file of the Application rel, and whether it and each built PDF
// still count. sources is nil for a Workspace without a database, whose import records each
// draft as the one there is, but for an attached file older than its draft.
func (r *reader) ready() {
	sources := map[string]map[string]source{}
	r.each("SELECT a.folder,v.name,v.source IS NULL,lower(hex(v.source)),v.pending FROM document_versions v JOIN applications a ON a.id=v.application_id ORDER BY v.id", func(v []string) {
		if sources[v[0]] == nil {
			sources[v[0]] = map[string]source{}
		}
		sources[v[0]][v[1]] = source{digest: v[3], none: v[2] == "1", pending: v[4] == "1"}
	})
	r.each("SELECT folder FROM applications", func(v []string) { r.readiness(v[0], sources[v[0]]) })
}

func (r *reader) readiness(rel string, sources map[string]source) {
	for slot, word := range map[string]string{store.AttachedResume: "Resume", store.AttachedCoverLetter: "Cover Letter"} {
		draft := rel + "/" + slot + ".md"
		dir := rel + "/attached/" + slot
		if name := r.latest(dir, func(string) bool { return true }); name != "" {
			data, _ := r.file(dir + "/" + name)
			r.facts.set(entry(name, sum(data)), "attached", rel, slot)
			if strings.EqualFold(path.Ext(name), ".pdf") {
				d, hasDraft := r.modified(draft)
				a, _ := r.modified(dir + "/" + name)
				newer := hasDraft && r.text(draft) && d.After(a)
				r.draftNewer[rel+"/"+slot] = newer
				if wholePDF(data) {
					state := "ready"
					if newer || r.outOfDate(sources, "attached/"+slot+".pdf", draft) {
						state = "stale"
					}
					r.facts.set(state, "attachment", rel, slot)
				}
			}
		}
		built := r.latest(rel+"/out", func(name string) bool {
			// v0.12 starts a PDF's name with its Document. Before, the name held these words.
			return path.Ext(name) == ".pdf" && (strings.HasPrefix(name, slot+"-") || strings.Contains(name, word))
		})
		if built == "" {
			continue
		}
		state := "current"
		if r.newer(draft, rel+"/out/"+built) || r.outOfDate(sources, "out/"+built, draft) {
			state = "stale"
		}
		r.facts.set(state, "export", rel, slot)
	}
}

// deletedItems keeps what each deleted item holds, to compare with what restoring it gives.
func (r *reader) deletedItems() {
	if !r.has("deleted_items") {
		return
	}
	r.each("SELECT id,kind,name,snapshot FROM deleted_items ORDER BY id", func(v []string) {
		id, err := strconv.ParseInt(v[0], 10, 64)
		r.err = errorsFirst(r.err, err)
		r.deleted = append(r.deleted, deleted{id, v[1], v[2], []byte(v[3])})
	})
}
