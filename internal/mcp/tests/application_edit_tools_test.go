package mcp_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

type applicationRead struct {
	Revision  string           `json:"revision"`
	Meta      map[string]any   `json:"meta"`
	StatusLog []map[string]any `json:"status_log"`
	Interest  string           `json:"owner_interest"`
}

type applicationEditOut struct {
	Updated  []string `json:"updated"`
	Version  int64    `json:"version"`
	Revision string   `json:"revision"`
}

type notesOut struct {
	Text     string `json:"text"`
	Revision string `json:"revision"`
	Changed  bool   `json:"changed"`
	Version  int64  `json:"version"`
}

type applicationHistoryOut struct {
	Versions []struct {
		Version int64          `json:"version"`
		File    string         `json:"file"`
		Changed []string       `json:"changed"`
		Values  map[string]any `json:"values"`
		Actor   string         `json:"actor"`
		Tool    string         `json:"tool"`
		Damaged bool           `json:"damaged"`
	} `json:"versions"`
	Text *string `json:"text"`
}

func getApp(t *testing.T, session *sdk.ClientSession, id string) applicationRead {
	t.Helper()
	return decode[applicationRead](t, callTool(t, session, "get_application", map[string]any{"id": id}))
}

func editApp(t *testing.T, session *sdk.ClientSession, id string, fields map[string]any) applicationEditOut {
	t.Helper()
	return decode[applicationEditOut](t, callTool(t, session, "edit_application", map[string]any{
		"id": id, "expected_revision": getApp(t, session, id).Revision, "fields": fields,
	}))
}

func restoreApp(t *testing.T, session *sdk.ClientSession, id string, version int64) *sdk.CallToolResult {
	t.Helper()
	return callTool(t, session, "restore_application_version", map[string]any{
		"id": id, "version": version, "expected_revision": getApp(t, session, id).Revision,
	})
}

func history(t *testing.T, session *sdk.ClientSession, id string) applicationHistoryOut {
	t.Helper()
	return decode[applicationHistoryOut](t, callTool(t, session, "application_history", map[string]any{"id": id}))
}

func editNotes(t *testing.T, session *sdk.ClientSession, id, text, revision string) *sdk.CallToolResult {
	t.Helper()
	return callTool(t, session, "edit_notes", map[string]any{"id": id, "text": text, "expected_revision": revision})
}

// asJSON is v as a client reads it, to compare with a value of get_application.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	var out any
	if err := json.Unmarshal([]byte(toJSON(t, v)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Every meta.yml key get_application returns is one edit_application writes, or one of the
// few it leaves to Rolecall. A change puts every one back, and no edit touches the Status
// history.
func TestEveryApplicationKeyCanBeEditedAndRestored(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/docs-ready" // Rejected, so it takes a close_reason
	callTool(t, session, "update_jd", map[string]any{"id": id, "jd_markdown": "A fictional ad.", "jd_completeness": "blurb"})
	edits := map[string]any{
		"title": "Staff Engineer", "company": "Corrected Pty", "track": "Platform",
		"url": "https://example.test/jobs/1", "aggregator_url": "https://example.test/listing/1",
		"closes": "2027-01-31", "fit": "Good", "cover_letter_requirement": "required", "resume_only": false,
		"posted": "2026-12-01", "posted_label": "3d ago", "applicants": 7, "source": "greenhouse",
		"location": "Brisbane, QLD", "work_arrangement": "hybrid", "recruiter": "Example Recruiting",
		"employment_type": "contract", "term_months": 12, "extension": "possible", "sponsorship": "offered",
		"pay_min": 95.5, "pay_max": 110, "pay_unit": "hour", "currency": "AUD", "closes_unclear": true,
		"jd_completeness": "full", "search_query": "platform engineer", "listing": "closed",
		"listing_checked": "2026-12-02", "filter_note": "A fictional note", "followed_up": "2026-12-03",
		"close_reason": "salary", "salary_expected": 160000, "salary_basis": "base", "salary_stated_as": "160k", "offer_pay": 165000,
		"next_step": map[string]any{"at": "2027-01-05T10:30", "what": "Call, then {notes}"},
		"contacts": []any{
			map[string]any{"name": "Sam Lee", "role": "Recruiter", "email": "sam.lee@example.test"},
			map[string]any{"url": "https://example.test/in/robin"},
		},
	}

	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			Meta struct {
				Properties map[string]any `json:"properties"`
			} `json:"meta"`
		} `json:"properties"`
	}
	i := slices.IndexFunc(listed.Tools, func(tool *sdk.Tool) bool { return tool.Name == "get_application" })
	if err := json.Unmarshal([]byte(toJSON(t, listed.Tools[i].OutputSchema)), &schema); err != nil {
		t.Fatal(err)
	}
	// filter_reason is corrected only where a rule set one (TestFilterReasonCanOnlyBeCorrected).
	audited := append(slices.Collect(maps.Keys(edits)), "schema", "added_by", "filter_overruled", "filter_reason")
	for key := range schema.Properties.Meta.Properties {
		if !slices.Contains(audited, key) {
			t.Errorf("meta.yml key %q is neither editable nor left to Rolecall on purpose", key)
		}
	}
	if len(schema.Properties.Meta.Properties) != len(audited) {
		t.Errorf("get_application has %d keys, audited %d", len(schema.Properties.Meta.Properties), len(audited))
	}

	before := getApp(t, session, id)
	text := recordText(t, root, id)
	out := editApp(t, session, id, edits)
	if out.Version == 0 || out.Revision == before.Revision {
		t.Fatalf("result = %+v, want a kept version and a new revision", out)
	}
	after := getApp(t, session, id)
	for key, want := range edits {
		got := after.Meta[key]
		if key == "resume_only" {
			got = got == true
		}
		if !reflect.DeepEqual(got, asJSON(t, want)) {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	if !reflect.DeepEqual(after.StatusLog, before.StatusLog) {
		t.Errorf("status_log = %v, want it as it was: %v", after.StatusLog, before.StatusLog)
	}
	versions := history(t, session, id).Versions
	if len(versions) != 1 || versions[0].Version != out.Version || versions[0].Actor != "Harness" ||
		versions[0].Tool != "edit_application" || versions[0].Values["title"] != before.Meta["title"] {
		t.Fatalf("history = %+v, want the replaced values as the Harness's", versions)
	}
	if record := toolRecord(t, root, "edit_application"); record["outcome"] != "ok" || strings.Contains(fmt.Sprint(record), "Corrected") {
		t.Errorf("activity record = %v, want ok and no values", record)
	}

	decode[map[string]any](t, restoreApp(t, session, id, out.Version))
	if got := recordText(t, root, id); got != text {
		t.Errorf("restored record =\n%s\nwant\n%s", got, text)
	}
	// The restore kept what it replaced, so it can itself be undone.
	undo := history(t, session, id).Versions[0]
	if undo.Tool != "restore_application_version" || undo.Values["company"] != "Corrected Pty" {
		t.Errorf("history after restore = %+v", undo)
	}
}

// A later edit does not lose the original, what update_application replaces is kept too,
// and no restore moves the Status.
func TestRestoreReachesEveryEarlierValue(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/lead-contract"
	original := getApp(t, session, id).Meta["title"]
	decode[map[string]any](t, callTool(t, session, "update_application", map[string]any{"id": id, "fields": map[string]any{"title": "Second"}}))
	editApp(t, session, id, map[string]any{"title": "Third"})
	decode[map[string]any](t, callTool(t, session, "move_application", map[string]any{"id": id, "status": "Draft"}))
	moved := getApp(t, session, id).StatusLog

	versions := history(t, session, id).Versions
	if len(versions) != 2 || versions[1].Tool != "update_application" || versions[1].Values["title"] != original {
		t.Fatalf("history = %+v", versions)
	}
	decode[map[string]any](t, restoreApp(t, session, id, versions[1].Version))
	after := getApp(t, session, id)
	if after.Meta["title"] != original {
		t.Errorf("title = %v, want %v", after.Meta["title"], original)
	}
	if !reflect.DeepEqual(after.StatusLog, moved) {
		t.Errorf("status_log = %v, want %v", after.StatusLog, moved)
	}
	// An edit that changes nothing keeps nothing.
	count := len(history(t, session, id).Versions)
	if out := editApp(t, session, id, map[string]any{"title": original}); out.Version != 0 || len(out.Updated) != 0 {
		t.Errorf("unchanged edit = %+v", out)
	}
	if got := len(history(t, session, id).Versions); got != count {
		t.Errorf("versions = %d, want %d", got, count)
	}

	// A version is its own Application's.
	other := editApp(t, session, "SWE/lead-hourly", map[string]any{"location": "Perth"})
	if got := failureOf(t, restoreApp(t, session, id, other.Version)); got.Code != mcp.NotFound {
		t.Errorf("another Application's version = %+v, want not_found", got)
	}
	stale := getApp(t, session, id).Revision
	editApp(t, session, id, map[string]any{"location": "Darwin"})
	text := recordText(t, root, id)
	for name, revision := range map[string]string{"stale": stale, "none": ""} {
		got := failureOf(t, callTool(t, session, "restore_application_version", map[string]any{"id": id, "version": versions[1].Version, "expected_revision": revision}))
		if want := map[string]mcp.Code{"stale": mcp.Refused, "none": mcp.Invalid}[name]; got.Code != want {
			t.Errorf("%s revision: restore = %+v, want %s", name, got, want)
		}
	}
	if recordText(t, root, id) != text {
		t.Error("a refused restore changed the record")
	}
}

// A Track that has been renamed since is not one a restore can go back to.
func TestRestoreRefusesATrackThatIsGone(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/lead-contract"
	out := editApp(t, session, id, map[string]any{"track": "Platform"})
	sqlExec(t, root, "UPDATE tracks SET name='Backend' WHERE name='SWE'")
	if got := failureOf(t, restoreApp(t, session, id, out.Version)); got.Code != mcp.Invalid {
		t.Errorf("restore to a renamed Track = %+v, want invalid", got)
	}
	if got := getApp(t, session, id).Meta["track"]; got != "Platform" {
		t.Errorf("track = %v", got)
	}
}

func TestEditApplicationRefusals(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/fern" // a Lead with no ad text
	addRecord(t, root, "_archive/old")
	read := getApp(t, session, id)
	text := recordText(t, root, id)
	for name, tc := range map[string]struct {
		fields map[string]any
		code   mcp.Code
	}{
		"status_log":           {map[string]any{"status_log": []any{}}, mcp.Refused},
		"status":               {map[string]any{"status": "Applied"}, mcp.Refused},
		"added_by":             {map[string]any{"added_by": "owner"}, mcp.Refused},
		"filter_overruled":     {map[string]any{"filter_overruled": true}, mcp.Refused},
		"schema":               {map[string]any{"schema": 2}, mcp.Refused},
		"unknown, all or none": {map[string]any{"title": "New", "owner": "x"}, mcp.Refused},
		"new filter_reason":    {map[string]any{"filter_reason": "expired"}, mcp.Refused},
		"fit without an ad":    {map[string]any{"fit": "Strong"}, mcp.Refused},
		"close_reason, open":   {map[string]any{"close_reason": "salary"}, mcp.Refused},
		"required title":       {map[string]any{"title": nil}, mcp.Invalid},
		"unlisted Track":       {map[string]any{"track": "Nope"}, mcp.Invalid},
		"next_step date":       {map[string]any{"next_step": map[string]any{"at": "tomorrow"}}, mcp.Invalid},
		"next_step member":     {map[string]any{"next_step": map[string]any{"at": "2027-01-01", "when": "x"}}, mcp.Invalid},
		"nameless contact":     {map[string]any{"contacts": []any{map[string]any{"role": "Recruiter"}}}, mcp.Invalid},
		"contact email":        {map[string]any{"contacts": []any{map[string]any{"email": "sam@"}}}, mcp.Invalid},
		"contact link":         {map[string]any{"contacts": []any{map[string]any{"url": "javascript:alert(1)"}}}, mcp.Invalid},
		"no fields":            {map[string]any{}, mcp.Invalid},
	} {
		got := failureOf(t, callTool(t, session, "edit_application", map[string]any{"id": id, "expected_revision": read.Revision, "fields": tc.fields}))
		if got.Code != tc.code {
			t.Errorf("%s = %+v, want %s", name, got, tc.code)
		}
	}
	for name, tc := range map[string]struct {
		id, revision string
		code         mcp.Code
	}{
		"stale revision": {id, "1.1.999", mcp.Refused},
		"no revision":    {id, "", mcp.Invalid},
		"archive":        {"_archive/old", read.Revision, mcp.Refused},
		"a path":         {"../x", read.Revision, mcp.Invalid},
	} {
		got := failureOf(t, callTool(t, session, "edit_application", map[string]any{"id": tc.id, "expected_revision": tc.revision, "fields": map[string]any{"title": "New"}}))
		if got.Code != tc.code {
			t.Errorf("%s = %+v, want %s", name, got, tc.code)
		}
	}
	if recordText(t, root, id) != text || len(history(t, session, id).Versions) != 0 {
		t.Error("a refused edit changed the record or kept a version")
	}
}

// A Fit the Owner gave without an ad can be cleared and put back, though no client can
// give one.
func TestRestoreAFitGivenWithoutAnAd(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/fern"
	sqlExec(t, root, "UPDATE applications SET fit='Good' WHERE folder='jobs/SWE/fern'")
	cleared := editApp(t, session, id, map[string]any{"fit": nil})
	decode[map[string]any](t, restoreApp(t, session, id, cleared.Version))
	if got := getApp(t, session, id).Meta["fit"]; got != "Good" {
		t.Errorf("fit = %v, want the Owner's back", got)
	}
}

// filter_reason is corrected or cleared where a Search rule set one, and comes back only
// while the Application is still Dismissed, so no edit can reach filter_overruled.
func TestFilterReasonCanOnlyBeCorrected(t *testing.T) {
	t.Parallel()
	session, _ := workspaceCopy(t)
	const id = "SWE/filtered-expired"
	editApp(t, session, id, map[string]any{"filter_reason": "closed"})
	cleared := editApp(t, session, id, map[string]any{"filter_reason": nil})
	decode[map[string]any](t, restoreApp(t, session, id, cleared.Version))
	if got := getApp(t, session, id).Meta["filter_reason"]; got != "closed" {
		t.Fatalf("filter_reason = %v, want the cleared one back", got)
	}
	cleared = editApp(t, session, id, map[string]any{"filter_reason": nil})
	decode[map[string]any](t, callTool(t, session, "move_application", map[string]any{"id": id, "status": "Lead"}))
	if got := failureOf(t, restoreApp(t, session, id, cleared.Version)); got.Code != mcp.Refused {
		t.Errorf("restoring a reason onto a Lead = %+v, want refused", got)
	}
}

func TestSetInterest(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/fern"
	before := getApp(t, session, id)
	args := map[string]any{"id": id, "expected_revision": before.Revision, "interest": "High"}
	out := decode[applicationEditOut](t, callTool(t, session, "set_interest", args))
	if got := getApp(t, session, id); got.Interest != "High" || got.Revision != out.Revision {
		t.Fatalf("interest = %q revision %s, result %+v", got.Interest, got.Revision, out)
	}
	if got := failureOf(t, callTool(t, session, "set_interest", args)); got.Code != mcp.Refused {
		t.Errorf("stale revision = %+v, want refused", got)
	}
	args["expected_revision"], args["interest"] = out.Revision, "Keen"
	if got := failureOf(t, callTool(t, session, "set_interest", args)); got.Code != mcp.Invalid {
		t.Errorf("unknown rating = %+v, want invalid", got)
	}
	decode[map[string]any](t, restoreApp(t, session, id, out.Version))
	if got := getApp(t, session, id).Interest; got != before.Interest {
		t.Errorf("interest = %q, want %q", got, before.Interest)
	}
	if toolRecord(t, root, "restore_application_version")["outcome"] != "ok" {
		t.Error("the restore is not in the activity log")
	}
}

func TestEditNotesAndPutThemBack(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/docs-written"
	path := inJobs(root, id, "notes.md")
	// CRLF and no final newline: a restore puts back the bytes, not the text.
	const original = "Met Sam at a meetup.\r\nAsk about on-call."
	write(t, path, original)

	note := decode[notesOut](t, callTool(t, session, "read_application_file", map[string]any{"id": id, "file": "notes"}))
	if note.Revision == "" {
		t.Fatal("read_application_file gave no revision for notes")
	}
	first := decode[notesOut](t, editNotes(t, session, id, "First rewrite.", note.Revision))
	second := decode[notesOut](t, editNotes(t, session, id, "", first.Revision))
	if got := read(t, path); got != "" || !first.Changed || first.Version == 0 || second.Version == 0 {
		t.Fatalf("notes = %q, results %+v %+v", got, first, second)
	}
	if got := failureOf(t, editNotes(t, session, id, "Stale.", note.Revision)); got.Code != mcp.Refused {
		t.Errorf("stale revision = %+v, want refused", got)
	}
	if got := failureOf(t, editNotes(t, session, id, "a\x00b", second.Revision)); got.Code != mcp.Invalid {
		t.Errorf("binary text = %+v, want invalid", got)
	}
	old := decode[applicationHistoryOut](t, callTool(t, session, "application_history", map[string]any{"id": id, "version": first.Version}))
	if len(old.Versions) != 2 || old.Versions[0].File != "notes" || old.Text == nil || !strings.Contains(*old.Text, "Met Sam") {
		t.Fatalf("history = %+v", old)
	}
	restore := map[string]any{"id": id, "version": first.Version, "expected_revision": first.Revision}
	if got := failureOf(t, callTool(t, session, "restore_application_version", restore)); got.Code != mcp.Refused {
		t.Errorf("restore at a stale revision = %+v, want refused", got)
	}
	restore["expected_revision"] = second.Revision
	decode[map[string]any](t, callTool(t, session, "restore_application_version", restore))
	if got := read(t, path); got != original {
		t.Errorf("restored notes = %q, want %q", got, original)
	}
	if log := fmt.Sprint(activity(t, root)); !strings.Contains(log, "edit_notes") || strings.Contains(log, "rewrite") {
		t.Errorf("activity log = %s, want edit_notes and no text", log)
	}
}

func TestEditNotesMakesAMissingFileAndRefusesALink(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/fern"
	path := inJobs(root, id, "notes.md")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	made := decode[notesOut](t, editNotes(t, session, id, "A new note.", ""))
	if made.Version != 0 || read(t, path) != "A new note.\n" {
		t.Fatalf("result = %+v, notes = %q", made, read(t, path))
	}
	kept := decode[notesOut](t, editNotes(t, session, id, "Another.", made.Revision))
	outside := filepath.Join(t.TempDir(), "outside.md")
	write(t, outside, "Elsewhere.\n")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	link(t, outside, path)
	for tool, args := range map[string]map[string]any{
		"edit_notes":                  {"id": id, "text": "x", "expected_revision": kept.Revision},
		"restore_application_version": {"id": id, "version": kept.Version, "expected_revision": kept.Revision},
	} {
		if result := callTool(t, session, tool, args); !result.IsError {
			t.Errorf("%s wrote through a link", tool)
		}
	}
	if read(t, outside) != "Elsewhere.\n" {
		t.Error("the linked file changed")
	}
}

// Nothing is replaced when the copy of it cannot be kept.
func TestNoEditWithoutAKeptCopy(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/docs-written"
	path := inJobs(root, id, "notes.md")
	write(t, path, "Keep me.\n")
	revision := decode[notesOut](t, callTool(t, session, "read_application_file", map[string]any{"id": id, "file": "notes"})).Revision
	app := getApp(t, session, id)
	text := recordText(t, root, id)
	if err := os.RemoveAll(filepath.Join(root, ".versions")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".versions"), "not a folder")
	for tool, args := range map[string]map[string]any{
		"edit_notes":         {"id": id, "text": "Gone.", "expected_revision": revision},
		"edit_application":   {"id": id, "expected_revision": app.Revision, "fields": map[string]any{"title": "Gone"}},
		"update_application": {"id": id, "fields": map[string]any{"title": "Gone"}},
		"set_interest":       {"id": id, "expected_revision": app.Revision, "interest": "Low"},
	} {
		if result := callTool(t, session, tool, args); !result.IsError {
			t.Errorf("%s went on without a copy", tool)
		}
	}
	if read(t, path) != "Keep me.\n" || recordText(t, root, id) != text || getApp(t, session, id).Interest != app.Interest {
		t.Error("something was replaced")
	}
}

func TestApplicationEditToolAnnotations(t *testing.T) {
	t.Parallel()
	session, _ := workspaceCopy(t)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, destructive := range map[string]bool{
		"edit_application": true, "set_interest": true, "edit_notes": true,
		"restore_application_version": true, "application_history": false,
	} {
		i := slices.IndexFunc(listed.Tools, func(tool *sdk.Tool) bool { return tool.Name == name })
		if i < 0 {
			t.Errorf("%s is not listed", name)
			continue
		}
		a := listed.Tools[i].Annotations
		if destructive && (a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint) || !destructive && !a.ReadOnlyHint {
			t.Errorf("%s annotations = %+v, want destructive %v", name, a, destructive)
		}
	}
}

// Trusted links are the Owner's alone (ADR-0022): no edit of an Application adds one.
func TestApplicationEditsNeverTrustALink(t *testing.T) {
	session, owner := linkWorkspace(t)
	const id = "SWE/acme"
	clientAddsLink(t, session) // in the Profile, so only trust decides whether a build fetches it
	got := failureOf(t, callTool(t, session, "edit_application", map[string]any{
		"id": id, "expected_revision": getApp(t, session, id).Revision,
		"fields": map[string]any{"trusted_links": clientLink},
	}))
	if got.Code != mcp.Refused {
		t.Errorf("editing trusted_links = %+v, want refused", got)
	}
	editApp(t, session, id, map[string]any{"url": clientLink, "contacts": []any{map[string]any{"name": "Sam", "url": clientLink}}})
	decode[applicationEditOut](t, callTool(t, session, "set_interest", map[string]any{
		"id": id, "expected_revision": getApp(t, session, id).Revision, "interest": "High",
	}))
	decode[notesOut](t, editNotes(t, session, id, clientLink, ""))
	for _, v := range history(t, session, id).Versions {
		decode[map[string]any](t, restoreApp(t, session, id, v.Version))
	}
	links, set, err := owner.TrustedLinks()
	if err != nil || set || len(links) != 0 {
		t.Fatalf("trusted links = %q, set %v, %v", links, set, err)
	}
	wantLines(t, gateLines(t, session), untrustedLine(clientLink))
}

// One kept version that cannot be read is marked, and the others still restore.
func TestADamagedVersionDoesNotHideTheOthers(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/lead-contract"
	original := getApp(t, session, id).Meta["title"]
	first := editApp(t, session, id, map[string]any{"title": "Second"}).Version
	kept, err := filepath.Glob(filepath.Join(root, ".versions", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	second := editApp(t, session, id, map[string]any{"title": "Third"}).Version
	all, err := filepath.Glob(filepath.Join(root, ".versions", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	damaged := 0
	for _, file := range all {
		if slices.Contains(kept, file) {
			continue
		}
		damaged++
		if err := os.Chmod(file, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if damaged != 1 {
		t.Fatalf("damaged %d snapshots, want 1", damaged)
	}
	versions := history(t, session, id).Versions
	if len(versions) != 2 || !versions[0].Damaged || versions[1].Damaged || versions[1].Values["title"] != original {
		t.Fatalf("history = %+v, want only the newest marked damaged", versions)
	}
	if got := restoreApp(t, session, id, second); !got.IsError {
		t.Error("a damaged version was restored")
	}
	decode[map[string]any](t, restoreApp(t, session, id, first))
	if got := getApp(t, session, id).Meta["title"]; got != original {
		t.Errorf("title = %v, want %v", got, original)
	}
}

// A version that holds a key no edit may write is not a way to write it.
func TestRestoreRefusesAKeyNoEditMayWrite(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/lead-contract"
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, s)
	defer func() { _ = s.Close() }()
	version, err := s.EditApplication(filepath.Join(root, "jobs", filepath.FromSlash(id)),
		store.ApplicationEdit{Fields: map[string]string{"filter_overruled": "true"}}, "test")
	if err != nil || version == 0 {
		t.Fatalf("version = %d, %v", version, err)
	}
	before := recordText(t, root, id)
	if got := failureOf(t, restoreApp(t, session, id, version)); got.Code != mcp.Refused {
		t.Errorf("restore = %+v, want refused", got)
	}
	if recordText(t, root, id) != before {
		t.Error("a refused restore changed the record")
	}
}
