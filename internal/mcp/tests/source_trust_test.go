package mcp_test

// Only the Owner confirms a Source. A client can read the label, and can move a confirmed
// Source to Check again by changing it, but nothing it calls gives a confirmation.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

type trustRow struct {
	Name, Label    string
	ConfirmedOn    string `json:"confirmed_on"`
	LastSearched   string `json:"last_searched"`
	LastSuccessful string `json:"last_successful_search"`
	JobsFound      *int   `json:"jobs_found"`
	JobsReported   *int   `json:"jobs_reported"`
	SiteTotal      *int   `json:"site_total"`
	Problem        string
	Boards         []struct {
		Target         string
		LastSearched   string `json:"last_searched"`
		LastSuccessful string `json:"last_successful_search"`
		JobsFound      *int   `json:"jobs_found"`
		Problem        string
	}
}

func trustOf(t *testing.T, session *sdk.ClientSession, name string) trustRow {
	t.Helper()
	out := decode[struct{ Sources []trustRow }](t, callTool(t, session, "list_sources", args{}))
	i := slices.IndexFunc(out.Sources, func(r trustRow) bool { return r.Name == name })
	if i < 0 {
		t.Fatalf("no Source %q in %+v", name, out.Sources)
	}
	return out.Sources[i]
}

const siteA, siteB = "https://a.example.test/jobs", "https://b.example.test/jobs"

// trustSession serves the whole table over a Workspace with the hand-search Sources Board,
// which the Owner has confirmed, and Other, which they have not.
func trustSession(t *testing.T) (*sdk.ClientSession, *store.Store) {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"],"sources":[
		{"name":"Board","type":"browser","url":"`+siteA+`"},
		{"name":"Other","type":"browser","url":"`+siteB+`"}]}`)
	owner, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	served, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = served.Close() })
	setModes(t, owner, store.GuardrailAllow, store.Guardrails...)
	session := connect(t, slices.Concat(mcp.Tools(served, defaultDays), mcp.BuildTools(served, pluginDir(t)), mcp.SweepTools(served, pluginDir(t))))
	confirmBoard(t, owner, "Board")
	return session, owner
}

func confirmBoard(t *testing.T, owner *store.Store, name string) {
	t.Helper()
	listing, err := sweep.ListSources(owner)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(listing.Sources, func(s sweep.ListedSource) bool { return s.Name == name })
	if err := owner.ConfirmSource(listing.Sources[i].RegistrySource, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func wantLabel(t *testing.T, session *sdk.ClientSession, name, label string) {
	t.Helper()
	if got := trustOf(t, session, name); got.Label != label {
		t.Errorf("%s is %q, want %q", name, got.Label, label)
	}
}

func TestNoToolCanConfirmASource(t *testing.T) {
	t.Parallel()
	session, owner := trustSession(t)
	stored := func() map[string]store.SourceConfirmation {
		t.Helper()
		out, err := owner.SourceConfirmations()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := stored()
	wantLabel(t, session, "Board", sweep.LabelConfirmed)
	wantLabel(t, session, "Other", sweep.LabelUnconfirmed)
	if got := trustOf(t, session, "Board").ConfirmedOn; got != time.Now().Format(time.DateOnly) {
		t.Errorf("confirmed_on = %q", got)
	}

	// It is no setting: neither shown nor written.
	raw, err := json.Marshal(callTool(t, session, "get_settings", args{"history": ""}))
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"source_confirmations", "source_reads"} {
		if strings.Contains(string(raw), hidden) {
			t.Errorf("get_settings shows %s", hidden)
		}
		for _, value := range []any{args{"other": before["board"]}, nil} {
			refusedWith(t, session, "update_settings", args{"revision": getSettings(t, session, "").Revision, "confirmed": true, "values": args{hidden: value}}, mcp.Refused)
		}
	}
	// A Source takes no field that says it is confirmed.
	revision := func() string { return getSettings(t, session, "").Revision }
	for _, field := range []string{"confirmed", "confirmed_on", "label"} {
		if result := callTool(t, session, "edit_source", args{"revision": revision(), "confirmed": true, "action": "update", "name": "Other", "fields": args{field: "2026-01-01"}}); !result.IsError {
			t.Errorf("edit_source took %s", field)
		}
		if result := update(t, session, `{"sources":[{"name":"Board","type":"browser","url":"`+siteA+`"},{"name":"Other","type":"browser","url":"`+siteB+`","`+field+`":"2026-01-01"}]}`, true); !result.IsError {
			t.Errorf("update_settings took %s", field)
		}
	}
	// Recording a search confirms nothing.
	decode[recordOut](t, callTool(t, session, "record_manual_search", args{"results": []any{
		args{"source": "Other", "query": "engineer", "status": "searched", "count": 1, "results_url": siteB + "?q=engineer"}}}))
	wantLabel(t, session, "Other", sweep.LabelUnconfirmed)

	// Giving Other the confirmed Board's own address does not copy the confirmation.
	if result := update(t, session, `{"sources":[{"name":"Other","type":"browser","url":"`+siteA+`"},{"name":"Third","type":"browser","url":"`+siteA+`"}]}`, true); result.IsError {
		t.Fatal(errorText(t, result))
	}
	wantLabel(t, session, "Other", sweep.LabelUnconfirmed)
	wantLabel(t, session, "Third", sweep.LabelUnconfirmed)

	after := stored()
	if len(after) != len(before) || after["board"] != before["board"] {
		t.Errorf("confirmations = %+v, want %+v", after, before)
	}
}

// Every way a client can change a Source's address moves it to Check again, and no way of
// putting the old address back brings the confirmation back: only the Owner does.
func TestAClientCannotBringAConfirmationBack(t *testing.T) {
	t.Parallel()
	edit := func(in args) func(*testing.T, *sdk.ClientSession) int64 {
		return func(t *testing.T, session *sdk.ClientSession) int64 {
			t.Helper()
			in["revision"], in["confirmed"], in["name"] = getSettings(t, session, "").Revision, true, "Board"
			return decode[struct {
				DeletedItem int64 `json:"deleted_item"`
			}](t, callTool(t, session, "edit_source", in)).DeletedItem
		}
	}
	remove := edit(args{"action": "remove"})
	t.Run("edit_source", func(t *testing.T) {
		for _, fields := range []args{{"url": siteB}, {"search_url": siteA + "?where={location}"}, {"type": "manual"}} {
			session, _ := trustSession(t)
			edit(args{"action": "update", "fields": fields})(t, session)
			wantLabel(t, session, "Board", sweep.LabelCheckAgain)
			back := args{"url": siteA, "search_url": nil, "type": "browser"}
			edit(args{"action": "update", "fields": back})(t, session)
			wantLabel(t, session, "Board", sweep.LabelCheckAgain)
		}
	})
	t.Run("restore_setting", func(t *testing.T) {
		session, _ := trustSession(t)
		edit(args{"action": "update", "fields": args{"url": siteB}})(t, session)
		history := getSettings(t, session, "sources").History
		i := slices.IndexFunc(history, func(v struct {
			Version int64           `json:"version"`
			Actor   string          `json:"actor"`
			Value   json.RawMessage `json:"value"`
		}) bool {
			return !strings.Contains(string(v.Value), `"Board","type":"browser","url":"`+siteB)
		})
		if result := restore(t, session, history[i].Version, true); result.IsError {
			t.Fatal(errorText(t, result))
		}
		wantLabel(t, session, "Board", sweep.LabelCheckAgain)
	})
	t.Run("restore_deleted_item", func(t *testing.T) {
		session, _ := trustSession(t)
		item := remove(t, session)
		edit(args{"action": "add", "fields": args{"type": "browser", "url": siteB}})(t, session)
		wantLabel(t, session, "Board", sweep.LabelCheckAgain)
		remove(t, session)
		decode[store.DeletedItem](t, callTool(t, session, "restore_deleted_item", args{"deleted_item": item, "confirmed": true}))
		wantLabel(t, session, "Board", sweep.LabelCheckAgain)
	})
	t.Run("after Jobs are missing", func(t *testing.T) {
		session, owner := trustSession(t)
		item := remove(t, session)
		if err := owner.UnconfirmSource("Board"); err != nil {
			t.Fatal(err)
		}
		decode[store.DeletedItem](t, callTool(t, session, "restore_deleted_item", args{"deleted_item": item, "confirmed": true}))
		wantLabel(t, session, "Board", sweep.LabelUnconfirmed)
	})
	t.Run("the Owner can", func(t *testing.T) {
		session, owner := trustSession(t)
		edit(args{"action": "update", "fields": args{"url": siteB}})(t, session)
		confirmBoard(t, owner, "Board")
		wantLabel(t, session, "Board", sweep.LabelConfirmed)
	})
}

// A hand search keeps what passed the rules apart from what the site showed, a blocked one
// keeps the last success, and one recorded the older way claims nothing it did not say.
func TestListSourcesSaysWhenEachBoardWasSearched(t *testing.T) {
	t.Parallel()
	session, owner := trustSession(t)
	if got := trustOf(t, session, "Other"); got.LastSearched != "" || got.LastSuccessful != "" || got.JobsFound != nil {
		t.Errorf("never searched = %+v", got)
	}
	record := func(result args) trustRow {
		t.Helper()
		result["source"], result["query"] = "Other", "engineer"
		decode[recordOut](t, callTool(t, session, "record_manual_search", args{"results": []any{result}}))
		return trustOf(t, session, "Other")
	}
	today := time.Now().Format(time.DateOnly)
	// A file from before the count left out what did not pass the rules.
	older := filepath.Join(owner.Root(), "jobs", "manual-sweeps", "2020-01-01-older.json")
	if err := os.MkdirAll(filepath.Dir(older), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(older, []byte(`{"recorded_at":"2020-01-01T00:00:00Z","date":"2020-01-01","results":[{"source":"Other","query":"engineer","status":"searched","count":14}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	checkReported := func(got trustRow) {
		t.Helper()
		if got.Label != sweep.LabelUnconfirmed || got.JobsFound != nil || got.JobsReported == nil || *got.JobsReported != 14 || got.SiteTotal != nil {
			t.Errorf("ambiguous count = %+v, want only 14 jobs_reported and Unconfirmed", got)
		}
	}
	olderRow := trustOf(t, session, "Other")
	checkReported(olderRow)
	if olderRow.LastSuccessful != "2020-01-01" {
		t.Errorf("older search date = %q", olderRow.LastSuccessful)
	}
	replay := record(args{"status": "searched", "count": 14})
	checkReported(replay)
	if replay.LastSuccessful != today {
		t.Errorf("replayed search date = %q", replay.LastSuccessful)
	}
	checkFound := func(got trustRow, want int) {
		t.Helper()
		if got.Label != sweep.LabelUnconfirmed || got.JobsReported != nil || got.JobsFound == nil || *got.JobsFound != want || got.SiteTotal == nil || *got.SiteTotal != 14 {
			t.Errorf("full search = %+v, want %d jobs_found of 14 and Unconfirmed", got, want)
		}
	}
	link := siteB + "?q=engineer"
	checkFound(record(args{"status": "searched", "count": 0, "site_total": 14, "results_url": link, "jobs": []any{}}), 0)
	checkFound(record(args{"status": "searched", "count": 1, "site_total": 14, "results_url": link,
		"jobs": []any{args{"title": "Engineer", "company": "Fictional Labs", "url": siteB + "/1"}}}), 1)
	got := record(args{"status": "blocked", "note": "login wall"})
	if got.LastSuccessful != today || got.JobsFound == nil || *got.JobsFound != 1 || !strings.Contains(got.Problem, "login wall") {
		t.Errorf("after a blocked search = %+v, want the last success kept and the problem", got)
	}
}
