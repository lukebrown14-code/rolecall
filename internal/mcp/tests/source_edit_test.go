package mcp_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// editedSources has keys Rolecall does not know and characters a re-encoding would rewrite.
const editedSources = `[{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["cultureamp","buildkite"],"my_key":{"b":2,"a":1.50}},` +
	`{"name":"Jora","type":"manual","url":"https://example.test/jobs?a=1&b=<2>","colour":"blue"},` +
	`{"name":"lever","type":"api","platform":"lever","targets":["orbit"],"enabled":false}]`

func sourceSession(t *testing.T) (*sdk.ClientSession, *store.Store) {
	t.Helper()
	session, s := settingsSession(t)
	must(t, s.SetSourcesRaw(json.RawMessage(editedSources)))
	return session, s
}

// stored is each Source as its stored bytes, by name, and the names in order.
func stored(t *testing.T, s *store.Store) (map[string]string, []string) {
	t.Helper()
	raw, err := s.SourcesRaw()
	must(t, err)
	var list []json.RawMessage
	must(t, json.Unmarshal(raw, &list))
	entries, names := map[string]string{}, []string{}
	for _, item := range list {
		var src struct {
			Name string `json:"name"`
		}
		must(t, json.Unmarshal(item, &src))
		entries[src.Name], names = string(item), append(names, src.Name)
	}
	return entries, names
}

func editSource(t *testing.T, session *sdk.ClientSession, in args) *sdk.CallToolResult {
	t.Helper()
	if _, ok := in["revision"]; !ok {
		in["revision"] = getSettings(t, session, "").Revision
	}
	return callTool(t, session, "edit_source", in)
}

type editSourceOut struct {
	Changed     []string `json:"changed"`
	DeletedItem int64    `json:"deleted_item"`
}

func TestEditingOneSourceLeavesTheOthersAsTheyWere(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		in    args
		names []string
		edits string // the one Source that may differ
		want  string // what it then holds, "" when it is gone
	}{
		"add": {
			in:    args{"action": "add", "name": "Fernboard", "confirmed": true, "fields": args{"type": "manual", "url": "https://example.test/fern"}},
			names: []string{"greenhouse", "Jora", "lever", "Fernboard"}, edits: "Fernboard",
			want: `{"name":"Fernboard","type":"manual","url":"https://example.test/fern"}`,
		},
		"update": {
			in:    args{"action": "update", "name": "Jora", "confirmed": true, "fields": args{"notes": "weekly", "url": nil}},
			names: []string{"greenhouse", "Jora", "lever"}, edits: "Jora",
			want: `{"name":"Jora","type":"manual","colour":"blue","notes":"weekly"}`,
		},
		"add and remove a target": {
			in:    args{"action": "update", "name": "greenhouse", "confirmed": true, "add_targets": []string{"fern"}, "remove_targets": []string{"buildkite"}},
			names: []string{"greenhouse", "Jora", "lever"}, edits: "greenhouse",
			want: `{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["cultureamp","fern"],"my_key":{"b":2,"a":1.50}}`,
		},
		"disable without confirmed": {
			in:    args{"action": "update", "name": "greenhouse", "fields": args{"enabled": false}},
			names: []string{"greenhouse", "Jora", "lever"}, edits: "greenhouse",
			want: `{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["cultureamp","buildkite"],"my_key":{"b":2,"a":1.50},"enabled":false}`,
		},
		"remove without confirmed": {
			in:    args{"action": "remove", "name": "Jora"},
			names: []string{"greenhouse", "lever"}, edits: "Jora",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session, s := sourceSession(t)
			before, _ := stored(t, s)
			out := decode[editSourceOut](t, editSource(t, session, c.in))
			after, names := stored(t, s)
			if !slices.Equal(names, c.names) || !slices.Equal(out.Changed, []string{"sources"}) {
				t.Fatalf("names = %v, result %+v", names, out)
			}
			for _, source := range names {
				if source != c.edits && after[source] != before[source] {
					t.Errorf("%s = %s, was %s", source, after[source], before[source])
				}
			}
			if after[c.edits] != c.want {
				t.Errorf("%s = %s, want %s", c.edits, after[c.edits], c.want)
			}
			if record := toolRecord(t, s.Root(), "edit_source"); record["settings"] != "sources" {
				t.Errorf("activity record = %+v", record)
			}
		})
	}
}

func TestARefusedSourceEditChangesNothing(t *testing.T) {
	t.Parallel()
	session, s := sourceSession(t)
	before := contents(t, s.Root())
	manual := args{"type": "manual"}
	for name, c := range map[string]struct {
		in   args
		code mcp.Code
	}{
		"stale":                {args{"revision": "old", "action": "remove", "name": "Jora"}, mcp.Refused},
		"unconfirmed add":      {args{"action": "add", "name": "Fern", "fields": manual}, mcp.Refused},
		"unconfirmed target":   {args{"action": "update", "name": "greenhouse", "add_targets": []string{"fern"}}, mcp.Refused},
		"unconfirmed untarget": {args{"action": "update", "name": "greenhouse", "remove_targets": []string{"buildkite"}}, mcp.Refused},
		"unconfirmed enable":   {args{"action": "update", "name": "lever", "fields": args{"enabled": true}}, mcp.Refused},
		"no such Source":       {args{"action": "remove", "name": "jora"}, mcp.NotFound},
		"name taken":           {args{"action": "add", "name": "JORA", "confirmed": true, "fields": manual}, mcp.Invalid},
		"no such target":       {args{"action": "update", "name": "greenhouse", "confirmed": true, "remove_targets": []string{"nobody"}}, mcp.Invalid},
		"targets of manual":    {args{"action": "update", "name": "Jora", "confirmed": true, "add_targets": []string{"fern"}}, mcp.Invalid},
		"bad target":           {args{"action": "update", "name": "greenhouse", "confirmed": true, "add_targets": []string{"a,b"}}, mcp.Invalid},
		"rename":               {args{"action": "update", "name": "Jora", "confirmed": true, "fields": args{"name": "Other"}}, mcp.Invalid},
		"unknown field":        {args{"action": "update", "name": "Jora", "confirmed": true, "fields": args{"colour": nil}}, mcp.Invalid},
		"no type":              {args{"action": "add", "name": "Fern", "confirmed": true}, mcp.Invalid},
		"empty update":         {args{"action": "update", "name": "Jora"}, mcp.Invalid},
		"unknown action":       {args{"action": "replace", "name": "Jora"}, mcp.Invalid},
	} {
		if got := failureOf(t, editSource(t, session, c.in)); got.Code != c.code {
			t.Errorf("%s = %+v, want %s", name, got, c.code)
		}
	}
	after := contents(t, s.Root())
	for path, data := range before {
		if after[path] != data {
			t.Errorf("a refused edit changed %s", path)
		}
	}
}

// With no `sources` key the default Sources apply, and a list of one would drop them all.
func TestASourceIsNotAddedInPlaceOfTheDefaults(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	decode[settingsWriteOut](t, update(t, session, `{"sources":null}`, true))
	got := failureOf(t, editSource(t, session, args{"action": "add", "name": "Fern", "confirmed": true, "fields": args{"type": "manual"}}))
	if got.Code != mcp.Invalid || !strings.Contains(got.Message, "default Sources") {
		t.Errorf("add = %+v", got)
	}
	if raw, err := s.SourcesRaw(); err != nil || raw != nil {
		t.Errorf("sources = %s, %v", raw, err)
	}
}

func TestARemovedSourceCanBePutBack(t *testing.T) {
	t.Parallel()
	session, s := sourceSession(t)
	before, order := stored(t, s)
	item := decode[editSourceOut](t, editSource(t, session, args{"action": "remove", "name": "Jora"})).DeletedItem
	items := decode[deletedItemsOut](t, callTool(t, session, "list_deleted_items", args{})).Items
	if len(items) == 0 || items[0].ID != item || items[0].Kind != store.DeletedSource || items[0].Name != "Jora" {
		t.Fatalf("items = %+v, deleted_item %d", items, item)
	}
	// A later change to another Source is not undone by the restore.
	decode[editSourceOut](t, editSource(t, session, args{"action": "update", "name": "lever", "confirmed": true, "add_targets": []string{"fern"}}))
	lever, _ := stored(t, s)

	refusedWith(t, session, "restore_deleted_item", args{"deleted_item": item}, mcp.Refused)
	if result := callTool(t, session, "restore_deleted_item", args{"deleted_item": item, "confirmed": true}); result.IsError {
		t.Fatal(errorText(t, result))
	}
	after, names := stored(t, s)
	if !slices.Equal(names, order) || after["Jora"] != before["Jora"] || after["lever"] != lever["lever"] {
		t.Errorf("after restore %v: %v", names, after)
	}
	got := failureOf(t, callTool(t, session, "restore_deleted_item", args{"deleted_item": item, "confirmed": true}))
	if got.Code != mcp.Refused || !strings.Contains(got.Message, "is listed") {
		t.Errorf("second restore = %+v", got)
	}
}

func TestChangingASourcesRulesKeepsTheKeysItDoesNotKnow(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	must(t, s.SetSourcesRaw(json.RawMessage(`[{"name":"Jora","type":"manual","rules":{"max_applicants":100,"future":7,"max_posting_age_days":9}}]`)))
	for _, c := range []struct {
		rules any
		want  string
	}{
		{args{"max_applicants": 5}, `{"name":"Jora","type":"manual","rules":{"max_applicants":5,"future":7}}`},
		{nil, `{"name":"Jora","type":"manual","rules":{"future":7}}`},
		{args{"max_posting_age_days": 3}, `{"name":"Jora","type":"manual","rules":{"future":7,"max_posting_age_days":3}}`},
	} {
		decode[editSourceOut](t, editSource(t, session, args{"action": "update", "name": "Jora", "confirmed": true, "fields": args{"rules": c.rules}}))
		if after, _ := stored(t, s); after["Jora"] != c.want {
			t.Errorf("rules %v: %s, want %s", c.rules, after["Jora"], c.want)
		}
	}
	got := failureOf(t, editSource(t, session, args{"action": "update", "name": "Jora", "confirmed": true, "fields": args{"rules": args{"future": 8}}}))
	if got.Code != mcp.Invalid {
		t.Errorf("changing an unknown rule = %+v", got)
	}
}

// A Source the Sweep cannot read does not come back.
func TestRestoringASourceChecksItsSearchRules(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	must(t, s.SetSourcesRaw(json.RawMessage(`[{"name":"Jora","type":"manual","rules":{"max_applicants":-1}},{"name":"Fern","type":"manual"}]`)))
	item := decode[editSourceOut](t, editSource(t, session, args{"action": "remove", "name": "Jora"})).DeletedItem
	got := failureOf(t, callTool(t, session, "restore_deleted_item", args{"deleted_item": item, "confirmed": true}))
	if got.Code != mcp.Refused || !strings.Contains(got.Message, "max_applicants") {
		t.Errorf("restore = %+v", got)
	}
	if _, names := stored(t, s); !slices.Equal(names, []string{"Fern"}) {
		t.Errorf("sources = %v", names)
	}
	items := decode[deletedItemsOut](t, callTool(t, session, "list_deleted_items", args{})).Items
	if !slices.ContainsFunc(items, func(i store.DeletedItem) bool { return i.ID == item }) {
		t.Errorf("the deleted item is gone: %+v", items)
	}
}

// The older object form becomes the list, keeping every platform and board.
func TestEditingASourceOfTheOlderForm(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	must(t, s.SetSourcesRaw(json.RawMessage(`{"greenhouse":["canva"],"lever":["orbit"]}`)))
	decode[editSourceOut](t, editSource(t, session, args{"action": "update", "name": "lever", "confirmed": true, "add_targets": []string{"fern"}}))
	after, names := stored(t, s)
	if !slices.Equal(names, []string{"greenhouse", "lever"}) || !strings.Contains(after["greenhouse"], `"canva"`) || !strings.Contains(after["lever"], `["orbit","fern"]`) {
		t.Errorf("sources = %v: %v", names, after)
	}
}

func TestSourceEditsFollowTheSettingsGuardrail(t *testing.T) {
	t.Parallel()
	session, owner := guardedSession(t)
	must(t, owner.SetSourcesRaw(json.RawMessage(editedSources)))
	setModes(t, owner, store.GuardrailAllow, store.Guardrails...)
	item := decode[editSourceOut](t, editSource(t, session, args{"action": "remove", "name": "Jora"})).DeletedItem

	setModes(t, owner, store.GuardrailBlock, store.GuardrailSettings)
	blockedBy(t, session, owner.Root(), "edit_source", args{"revision": getSettings(t, session, "").Revision, "action": "remove", "name": "lever"}, store.GuardrailSettings)
	blockedBy(t, session, owner.Root(), "restore_deleted_item", args{"deleted_item": item, "confirmed": true}, store.GuardrailSettings)
}

func TestTheQuestionSaysWhatASourceEditChanges(t *testing.T) {
	t.Parallel()
	o := says("decline")
	session, desktop := askedSession(t, embedded, o)
	must(t, desktop.SetSourcesRaw(json.RawMessage(editedSources)))
	refusedFor(t, session, desktop.Root(), "edit_source", args{"revision": getSettings(t, session, "").Revision, "confirmed": true,
		"action": "update", "name": "greenhouse", "remove_targets": []string{"buildkite"}}, "declined")
	refusedFor(t, session, desktop.Root(), "edit_source", args{"revision": getSettings(t, session, "").Revision,
		"action": "remove", "name": "Jora"}, "declined")
	asked := o.questions()
	if !strings.Contains(asked[0], `the Source "greenhouse"`) || !strings.Contains(asked[0], `removes "buildkite"`) || strings.Contains(asked[0], "Jora") {
		t.Errorf("update question:\n%s", asked[0])
	}
	if !strings.Contains(asked[1], `- sources: removes "Jora"`) || strings.Contains(asked[1], "greenhouse") {
		t.Errorf("removal question:\n%s", asked[1])
	}
}
