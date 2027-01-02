package screens

import (
	"fmt"
	"html/template"
	"net/http"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

type versionRow struct {
	store.DocumentVersion
	Compare, Download, Word, Open, Reveal, Restore, Text, Says, When string
}
type historyView struct {
	Title, Comparison string
	Rows              []versionRow
	Selected          []versionRow
}

func historyLabel(name string) string {
	if strings.HasPrefix(name, "attached/") {
		return "Attached " + documentLabels[strings.TrimSuffix(path.Base(name), ".pdf")]
	}
	return path.Base(name)
}

// versionSays is who made a version and why. An imported one has no known author.
func versionSays(v store.DocumentVersion) string {
	if v.Actor == "" || v.Actor == "Unknown" {
		return v.Reason
	}
	return v.Actor + ": " + v.Reason
}

func (a *app) versionWhen(v store.DocumentVersion) string {
	at, err := time.Parse(time.RFC3339Nano, v.Recorded)
	if err != nil {
		return v.Recorded
	}
	return at.In(a.clock().Location()).Format(fullDate + ", 15:04")
}

func versionID(q *http.Request, key string) int64 {
	n, _ := strconv.ParseInt(q.URL.Query().Get(key), 10, 64)
	return n
}

func (a *app) history(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		query := q.URL.Query()
		id, name := query.Get(paramApp), query.Get(fieldName)
		r, ok := a.chosen(id)
		if !ok {
			http.NotFound(w, q)
			return
		}
		versions, err := a.workspace.DocumentHistory(r.Folder, name)
		if err != nil {
			http.NotFound(w, q)
			return
		}
		v := historyView{Title: "Versions of " + historyLabel(name)}
		selected := versionID(q, "version")
		for i, item := range versions {
			href := func(route string, args ...string) string {
				return a.dialogHref("/files/"+route, id, append([]string{fieldName, name, "version", fmt.Sprint(item.ID)}, args...)...)
			}
			row := versionRow{DocumentVersion: item, Says: versionSays(item), When: a.versionWhen(item), Compare: href("history"), Download: href("version"), Open: href("open-version"), Reveal: href("open-version", "reveal", "1")}
			if wordLabels[name] != "" {
				row.Word = href("word")
			}
			if !item.Current {
				expected := versions[0].ID
				if !versions[0].Current {
					expected = 0
				}
				row.Restore = href("restore", "expected", fmt.Sprint(expected))
			}
			if i == 0 || item.ID == selected {
				data, filename, err := a.workspace.DownloadDocumentVersion(r.Folder, name, item.ID)
				if err != nil {
					http.NotFound(w, q)
					return
				}
				if readable(filename) && len(data) <= store.MaxTextSize {
					row.Text = store.DocumentText(string(data))
				} else {
					row.Text = fmt.Sprintf("%d bytes · SHA-256 %s", len(data), item.Digest)
				}
				v.Selected = append(v.Selected, row)
			}
			v.Rows = append(v.Rows, row)
		}
		const comparisonPair = 2
		if len(v.Selected) == comparisonPair {
			latest, old := v.Selected[0], v.Selected[1]
			switch {
			case latest.Digest == old.Digest:
				v.Comparison = "Identical files"
			case readable(name) && latest.Text != old.Text:
				i := 0
				for i < min(len(latest.Text), len(old.Text)) && latest.Text[i] == old.Text[i] {
					i++
				}
				v.Comparison = fmt.Sprintf("First difference on line %d", 1+strings.Count(latest.Text[:i], "\n"))
			default:
				v.Comparison = "File contents differ"
			}
		}
		draw(w, t, "document-history", v)
	}
}

func (a *app) versionDownload(w http.ResponseWriter, q *http.Request, downloads *template.Template) {
	query := q.URL.Query()
	r, ok := a.chosen(query.Get(paramApp))
	if !ok {
		http.NotFound(w, q)
		return
	}
	name := query.Get(fieldName)
	data, filename, err := a.workspace.DownloadDocumentVersion(r.Folder, name, versionID(q, "version"))
	if err != nil {
		http.NotFound(w, q)
		return
	}
	a.sendGenerated(w, q, downloads, filename, octetStreamMIME, data)
}

func (a *app) versionAction(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		query := q.URL.Query()
		id, name := query.Get(paramApp), query.Get(fieldName)
		r, ok := a.chosen(id)
		if !ok {
			http.NotFound(w, q)
			return
		}
		version := versionID(q, "version")
		message := "Could not open version."
		if q.URL.Path == a.path("/files/restore") {
			message = "Could not restore. Refresh history and try again."
			if err := a.workspace.RestoreDocument(r.Folder, name, version, versionID(q, "expected")); err == nil || store.Made(err) {
				a.changedNow(id)
				message = "Restored " + historyLabel(name)
				if err != nil {
					message += " · " + err.Error()
				}
			} else if partlyMade(err) {
				a.changedNow(id)
				message = err.Error()
			}
		} else {
			file, err := a.workspace.VersionCopy(r.Folder, name, version)
			reveal := query.Get("reveal") == "1"
			if reveal && runtime.GOOS != macOS {
				file = filepath.Dir(file)
			}
			if err == nil && a.startExternal(tracker.Open(file, reveal)) == nil {
				message = "Opened a copy of " + historyLabel(name)
			}
		}
		draw(w, t, "feedback", feedback{Message: message})
	}
}
