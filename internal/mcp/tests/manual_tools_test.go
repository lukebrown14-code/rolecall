package mcp_test

// record_manual_search: the input, checks and file of manualsweep.py
// (SCHEMA.md → jobs/manual-sweeps/), read back by list_sources and run_sweep.

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

type recordOut struct {
	Path     string `json:"path"`
	Date     string `json:"date"`
	Recorded int    `json:"recorded"`
}

const manualConfig = `{
  "sources": [
    {"name": "Job Board", "type": "browser", "last_swept": "2000-01-01", "search_url": "https://example.test/jobs?where={location}"},
    {"name": "Careers", "type": "manual"},
    {"name": "Old Board", "type": "manual", "enabled": false},
    {"name": "Acme Board", "type": "api", "platform": "lever", "targets": [], "enabled": false}
  ],
  "search_area": {"places": ["New South Wales"]}
}`

// manualWorkspace is a Workspace whose only enabled Sources are searched by hand, so a
// Sweep of it fetches nothing.
func manualWorkspace(t *testing.T) (*sdk.ClientSession, string) {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "workspace.json"), manualConfig)
	return sweepSession(t, root, pluginDir(t)), root
}

func searched(changes map[string]any) map[string]any {
	out := map[string]any{"source": "Job Board", "query": "Analyst", "status": "searched", "count": 3}
	maps.Copy(out, changes)
	for key, value := range out {
		if value == nil {
			delete(out, key)
		}
	}
	return out
}

func record(t *testing.T, session *sdk.ClientSession, results ...map[string]any) recordOut {
	t.Helper()
	return decode[recordOut](t, callTool(t, session, "record_manual_search", map[string]any{"results": results}))
}

// The cases of plugin/tests/test_manualsweep.py, and the report that reads the file back.
func TestRecordedManualSearchesShowInTheNextReport(t *testing.T) {
	t.Parallel()
	session, root := manualWorkspace(t)
	out := record(t, session,
		map[string]any{"source": "job board", "query": " Analyst ", "location": "New South Wales", "status": "searched", "count": 0},
		map[string]any{"source": "Careers", "query": "Analyst", "status": "blocked", "note": "Login <wall> & more"},
	)
	logs, err := filepath.Glob(filepath.Join(root, "jobs", "manual-sweeps", "*"))
	if err != nil || len(logs) != 1 {
		t.Fatalf("manual-sweeps = %v %v, want one file", logs, err)
	}
	name := filepath.Base(logs[0])
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-[0-9a-f]{32}\.json$`).MatchString(name) || !strings.HasPrefix(name, out.Date) {
		t.Errorf("file name = %q, date %q", name, out.Date)
	}
	if out.Path != "jobs/manual-sweeps/"+name || out.Recorded != 2 {
		t.Errorf("out = %+v", out)
	}
	text := read(t, logs[0])
	stamped := regexp.MustCompile(`"recorded_at": "` + out.Date + `T\d{2}:\d{2}:\d{2}\.\d{6}[+-]\d{2}:\d{2}"`)
	want := `{
  "recorded_at": "<at>",
  "date": "` + out.Date + `",
  "results": [
    {
      "source": "Job Board",
      "query": "Analyst",
      "location": "New South Wales",
      "status": "searched",
      "count": 0,
      "note": "",
      "results_url": "",
      "site_total": null,
      "jobs": null,
      "source_address": "<key>"
    },
    {
      "source": "Careers",
      "query": "Analyst",
      "location": "",
      "status": "blocked",
      "count": null,
      "note": "Login <wall> & more",
      "results_url": "",
      "site_total": null,
      "jobs": null,
      "source_address": "<key>"
    }
  ]
}
`
	keyed := regexp.MustCompile(`"source_address": "[0-9a-f]{16}"`)
	if got := keyed.ReplaceAllString(stamped.ReplaceAllString(text, `"recorded_at": "<at>"`), `"source_address": "<key>"`); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]fs.FileMode{logs[0]: 0o600, filepath.Dir(logs[0]): 0o700} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
				t.Errorf("%s: %v %v, want %o", path, info.Mode().Perm(), err, mode)
			}
		}
	}

	// Only the search that was made counts.
	listed := decode[sourcesOut](t, callTool(t, session, "list_sources", map[string]any{}))
	swept := map[string]string{}
	for _, s := range listed.Sources {
		swept[s.Name] = s.LastSwept
	}
	if swept["Job Board"] != out.Date || swept["Careers"] != "" {
		t.Errorf("last_swept = %v", swept)
	}
	runSweep(t, session, nil)
	for _, want := range []string{"last swept: " + out.Date, "https://example.test/jobs?where=New%20South%20Wales"} {
		if !strings.Contains(report(t, root), want) {
			t.Errorf("report lacks %q:\n%s", want, report(t, root))
		}
	}

	// A second run is a second file.
	record(t, session, searched(nil))
	if logs, _ = filepath.Glob(filepath.Join(root, "jobs", "manual-sweeps", "*")); len(logs) != 2 {
		t.Errorf("after two runs: %v", logs)
	}
}

func TestRecordManualSearchWithoutARegistryTakesTheDefaultHandSearches(t *testing.T) {
	t.Parallel()
	root := blankRoot(t)
	session := sweepSession(t, root, pluginDir(t))
	record(t, session, searched(map[string]any{"source": "seek"}), searched(map[string]any{"source": "LinkedIn", "status": "skipped", "count": nil, "note": "no time"}))
}

func TestRecordManualSearchTakesTheCataloguesFreeTextSources(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, filepath.Join(root, "workspace.json"), `{"tracks": ["SWE"], "sources": [{"name": "Careers", "type": "manual"}]}`)
	if err := os.MkdirAll(filepath.Join(root, "jobs"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "jobs", "roles.json"), `{"version": 1, "manual_search_sources": ["Seek"], "roles": [
		{"id": "analyst", "category": "Data", "track": "SWE", "evidence": "none", "gaps": "none", "titles": ["Analyst"], "search_terms": ["analyst"], "priority": "primary"}]}`)
	record(t, sweepSession(t, root, pluginDir(t)), searched(map[string]any{"source": "Seek", "count": 0}))
}

func TestRecordManualSearchRefusals(t *testing.T) {
	t.Parallel()
	session, root := manualWorkspace(t)
	long := func(n int) string { return strings.Repeat("x", n) }
	note := func(changes map[string]any) map[string]any {
		out := searched(map[string]any{"status": "blocked", "count": nil, "note": "Login"})
		maps.Copy(out, changes)
		return out
	}
	for name, bad := range map[string]map[string]any{
		"an unknown Source":            searched(map[string]any{"source": "Nowhere"}),
		"a disabled Source":            searched(map[string]any{"source": "Old Board"}),
		"a Source the Sweep fetches":   searched(map[string]any{"source": "Acme Board"}),
		"no query":                     searched(map[string]any{"query": "  "}),
		"an unknown status":            searched(map[string]any{"status": "done"}),
		"searched without a count":     searched(map[string]any{"count": nil}),
		"a negative count":             searched(map[string]any{"count": -1}),
		"a count that is not whole":    searched(map[string]any{"count": 1.5}),
		"a count that is text":         searched(map[string]any{"count": "3"}),
		"blocked with a count":         note(map[string]any{"count": 0}),
		"blocked without a note":       note(map[string]any{"note": " "}),
		"skipped without a note":       searched(map[string]any{"status": "skipped", "count": nil}),
		"a location that is no string": searched(map[string]any{"location": 4}),
		"a key it does not take":       searched(map[string]any{"url": "https://example.test"}),
		"a long query":                 searched(map[string]any{"query": long(301)}),
		"a long location":              searched(map[string]any{"location": long(301)}),
		"a long note":                  note(map[string]any{"note": long(2001)}),
		"a script link":                searched(map[string]any{"results_url": "javascript:alert(1)"}),
		"a file link":                  searched(map[string]any{"results_url": "file:///etc/hosts"}),
		"a link naming a user":         searched(map[string]any{"results_url": "https://jobs.example.test" + "@elsewhere.test/"}),
		"a link with hidden text":      searched(map[string]any{"results_url": "https://jobs.example.test/\u202egnp"}),
		"a long results link":          searched(map[string]any{"results_url": "https://jobs.example.test/" + long(2000)}),
		"a negative total":             searched(map[string]any{"site_total": -1}),
		"more jobs than the count":     searched(map[string]any{"count": 0, "jobs": []any{map[string]any{"title": "Analyst"}}}),
		"too many jobs":                searched(map[string]any{"count": 500, "jobs": slices.Repeat([]any{map[string]any{"title": "Analyst"}}, 101)}),
		"a job without a title":        searched(map[string]any{"jobs": []any{map[string]any{"title": " "}}}),
		"a job with a long title":      searched(map[string]any{"jobs": []any{map[string]any{"title": long(301)}}}),
		"a job with a script link":     searched(map[string]any{"jobs": []any{map[string]any{"title": "Analyst", "url": "javascript:alert(1)"}}}),
		"blocked with jobs":            note(map[string]any{"jobs": []any{map[string]any{"title": "Analyst"}}}),
		"a confirmation":               searched(map[string]any{"confirmed": true}),
	} {
		t.Run(name, func(t *testing.T) {
			// One bad result refuses the good one with it.
			refuses(t, session, root, "record_manual_search", map[string]any{"results": []any{searched(nil), bad}}, mcp.Invalid)
		})
	}
	for name, results := range map[string][]map[string]any{
		"none":             {},
		"too many":         slices.Repeat([]map[string]any{searched(nil)}, 501),
		"more than a file": slices.Repeat([]map[string]any{note(map[string]any{"note": long(2000), "query": long(300)})}, 500),
	} {
		t.Run(name, func(t *testing.T) {
			refuses(t, session, root, "record_manual_search", map[string]any{"results": results}, mcp.Invalid)
		})
	}
	refuses(t, session, root, "record_manual_search", map[string]any{}, mcp.Invalid)
}

func TestRecordManualSearchKeepsHiddenCharactersOut(t *testing.T) {
	t.Parallel()
	session, root := manualWorkspace(t)
	out := record(t, session, searched(map[string]any{"query": "Ana\u202elyst", "note": "one\ntwo\x1b"}))
	var saved struct {
		Results []struct{ Query, Note string } `json:"results"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(root, out.Path))), &saved); err != nil {
		t.Fatal(err)
	}
	if got := saved.Results[0]; got.Query != "Analyst" || got.Note != "one two" {
		t.Errorf("saved %q %q", got.Query, got.Note)
	}
}

func TestRecordManualSearchNeverFollowsASymlink(t *testing.T) {
	t.Parallel()
	for _, linked := range []string{"jobs", "jobs/manual-sweeps"} {
		t.Run(linked, func(t *testing.T) {
			session, root := manualWorkspace(t)
			outside := t.TempDir()
			path := filepath.Join(root, linked)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, path); err != nil {
				t.Skip("no symlinks:", err)
			}
			refuses(t, session, root, "record_manual_search", map[string]any{"results": []any{searched(nil)}}, mcp.Refused)
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Errorf("written outside the Workspace: %v %v", entries, err)
			}
		})
	}
}
