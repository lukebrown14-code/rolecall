package mcp_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

type settingsOut struct {
	Revision string                     `json:"revision"`
	Values   map[string]json.RawMessage `json:"values"`
	History  []struct {
		Version int64           `json:"version"`
		Actor   string          `json:"actor"`
		Value   json.RawMessage `json:"value"`
	} `json:"history"`
}

type settingsWriteOut struct {
	Revision string   `json:"revision"`
	Changed  []string `json:"changed"`
}

func settingsSession(t *testing.T) (*sdk.ClientSession, *store.Store) {
	t.Helper()
	s := fixtureStore(t)
	return connect(t, append(mcp.Tools(s, defaultDays), mcp.BuildTools(s, pluginDir(t))...)), s
}

func getSettings(t *testing.T, session *sdk.ClientSession, history string) settingsOut {
	t.Helper()
	return decode[settingsOut](t, callTool(t, session, "get_settings", map[string]any{"history": history}))
}

// update is update_settings of values, given as JSON, at the current revision.
func update(t *testing.T, session *sdk.ClientSession, values string, confirmed bool) *sdk.CallToolResult {
	t.Helper()
	return callTool(t, session, "update_settings", map[string]any{
		"revision": getSettings(t, session, "").Revision, "values": json.RawMessage(values), "confirmed": confirmed,
	})
}

func restore(t *testing.T, session *sdk.ClientSession, version int64, confirmed bool) *sdk.CallToolResult {
	t.Helper()
	return callTool(t, session, "restore_setting", map[string]any{
		"revision": getSettings(t, session, "").Revision, "version": version, "confirmed": confirmed,
	})
}

// same compares two JSON values by what they say.
func same(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var a, b any
	if len(got) > 0 {
		if err := json.Unmarshal(got, &a); err != nil {
			t.Fatal(err)
		}
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func TestEveryAllowedSettingCanBeWrittenAndRestored(t *testing.T) {
	t.Parallel()
	for key, value := range map[string]string{
		"search_area":           `{"places":["Melbourne","Australia"],"remote":"in-country","preferred_place":"Melbourne"}`,
		"search_rules":          `{"max_posting_age_days":14,"expiry_warning_days":0,"ambiguous_age_labels":{"1mo ago":"keep"},"max_applicants":{"seek":50},"max_contract_months":6}`,
		"sources":               `[{"name":"Jora","type":"manual","url":"https://example.test/jora"}]`,
		"blockers":              `["COBOL",["\\bsecret\\b","requires a secret"]]`,
		"drop_default_blockers": `["citizenship"]`,
		"letterWordCap":         `400`,
		"letterWordMin":         `100`,
		"keySkillsMin":          `4`,
		"keySkillsMax":          `20`,
		"resumePageTarget":      `3`,
		"templatePreset":        `"large_text"`,
	} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			session, s := settingsSession(t)
			before := getSettings(t, session, "").Values[key]
			wrote := decode[settingsWriteOut](t, update(t, session, fmt.Sprintf(`{%q:%s}`, key, value), true))
			after := getSettings(t, session, key)
			if !same(t, after.Values[key], value) || !slices.Equal(wrote.Changed, []string{key}) || wrote.Revision != after.Revision {
				t.Fatalf("stored %s, result %+v", after.Values[key], wrote)
			}
			if len(after.History) != 2 || after.History[0].Actor != "Harness" || after.History[1].Actor != "unrecorded" {
				t.Fatalf("history = %+v", after.History)
			}
			record := toolRecord(t, s.Root(), "update_settings")
			if record["settings"] != key || record["outcome"] != "ok" {
				t.Errorf("activity record = %+v, want the key alone", record)
			}
			decode[settingsWriteOut](t, restore(t, session, after.History[1].Version, true))
			restored := getSettings(t, session, "").Values[key]
			if (before == nil) != (restored == nil) || before != nil && !same(t, restored, string(before)) {
				t.Errorf("restored %s, want %s", restored, before)
			}
		})
	}
}

// Every other key is refused, with the allowed ones beside it written neither.
func TestOtherSettingsAreRefused(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	before := getSettings(t, session, "")
	for _, key := range []string{"tracks", "visa", "pay_fx", "contactOmit", "schema", "trusted_links", "settings_history", "Sources", "nonsense"} {
		got := failureOf(t, update(t, session, fmt.Sprintf(`{"letterWordCap":400,%q:[]}`, key), true))
		if got.Code != mcp.Refused {
			t.Errorf("%s = %+v, want refused", key, got)
		}
		if got := failureOf(t, callTool(t, session, "get_settings", map[string]any{"history": key})); got.Code != mcp.Refused {
			t.Errorf("history of %s = %+v, want refused", key, got)
		}
	}
	if after := getSettings(t, session, ""); after.Revision != before.Revision {
		t.Error("a refused write changed the settings")
	}
	// The Owner's own change to another setting is no way in for restore_setting.
	if err := s.SetVisa(store.VisaMaxContract, "9"); err != nil {
		t.Fatal(err)
	}
	history, err := s.SettingHistory()
	if err != nil || len(history) == 0 {
		t.Fatalf("history = %v, %v", history, err)
	}
	if got := failureOf(t, restore(t, session, history[0].Version, true)); got.Code != mcp.Refused {
		t.Errorf("restoring visa = %+v, want refused", got)
	}
}

func TestSettingsWritesRefuseAStaleRevision(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	stale := getSettings(t, session, "").Revision
	decode[settingsWriteOut](t, update(t, session, `{"letterWordCap":400}`, false))
	version := getSettings(t, session, "letterWordCap").History[0].Version
	if err := s.SetGate(store.GateLetterCap, "500"); err != nil {
		t.Fatal(err)
	}
	for tool, args := range map[string]map[string]any{
		"update_settings": {"revision": stale, "values": map[string]any{"letterWordCap": 300}},
		"restore_setting": {"revision": stale, "version": version},
	} {
		got := failureOf(t, callTool(t, session, tool, args))
		if got.Code != mcp.Refused || !strings.Contains(got.Message, "settings changed") {
			t.Errorf("%s = %+v, want a stale refusal", tool, got)
		}
	}
	now := getSettings(t, session, "letterWordCap")
	if !same(t, now.Values["letterWordCap"], `500`) || now.History[0].Actor != "Owner" {
		t.Errorf("cap = %s, history %+v", now.Values["letterWordCap"], now.History)
	}
}

func TestSearchRulesPatchKeepsOmittedFields(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"],"search_rules":{
		"max_posting_age_days":30,"exclude_titles":["Lead"],"max_applicants":{"seek":50},
		"future_rule":{"value":7}}}`)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	session := connect(t, mcp.BuildTools(s, pluginDir(t)))
	check := func(values, want string) {
		t.Helper()
		decode[settingsWriteOut](t, update(t, session, values, false))
		if actual := getSettings(t, session, "").Values["search_rules"]; !same(t, actual, want) {
			t.Fatalf("search_rules = %s, want %s", actual, want)
		}
	}
	check(`{"search_rules":{"max_posting_age_days":14}}`,
		`{"max_posting_age_days":14,"exclude_titles":["Lead"],"max_applicants":{"seek":50},"future_rule":{"value":7}}`)
	check(`{"search_rules":{"exclude_titles":null,"expiry_warning_days":0}}`,
		`{"max_posting_age_days":14,"expiry_warning_days":0,"max_applicants":{"seek":50},"future_rule":{"value":7}}`)
	history := getSettings(t, session, "search_rules").History
	decode[settingsWriteOut](t, restore(t, session, history[len(history)-1].Version, false))
	if actual := getSettings(t, session, "").Values["search_rules"]; !same(t, actual,
		`{"max_posting_age_days":30,"exclude_titles":["Lead"],"max_applicants":{"seek":50},"future_rule":{"value":7}}`) {
		t.Fatalf("restored search_rules = %s", actual)
	}
}

func TestAnInvalidSettingChangesNothing(t *testing.T) {
	t.Parallel()
	session, _ := settingsSession(t)
	before := getSettings(t, session, "")
	for _, values := range []string{
		`{"search_area":{"places":["Australia"],"remote":"sometimes"}}`,
		`{"search_area":{"places":["Australia"]}}`,
		`{"search_area":{"places":["Sydney, Melbourne"],"remote":"no"}}`,
		`{"search_area":{"places":[" "],"remote":"no"}}`,
		`{"search_area":{"places":["Australia"],"remote":"no","preferred_place":"Sydney"}}`,
		`{"search_area":{"places":["Australia"],"remote":"no","extra":1}}`,
		`{"search_rules":{"max_posting_age_days":0}}`,
		`{"search_rules":{"max_posting_age_days":"7"}}`,
		`{"search_rules":{"ambiguous_age_labels":{"1mo ago":"maybe"}}}`,
		`{"search_rules":{"ambiguous_age_labels":false}}`,
		`{"search_rules":{"max_applicants":{"a,b":1}}}`,
		`{"search_rules":{"exclude_titles":"Lead"}}`,
		`{"search_rules":{"exclude_titles":["Lead",""]}}`,
		`{"search_rules":{"exclude_titles":["Lead, Staff"]}}`,
		`{"search_rules":{"exclude_titles":["Lead\nEngineer"]}}`,
		`{"search_rules":{"typo_days":1}}`,
		`{"search_rules":[]}`,
		`{"sources":"greenhouse"}`,
		`{"sources":[1]}`,
		`{"sources":[{"name":"X","type":"api"}]}`,
		`{"sources":[{"name":"X","type":"manual"},{"name":"x","type":"manual"}]}`,
		`{"sources":[{"name":"X","type":"manual","url":"file:///etc/passwd"}]}`,
		`{"sources":[{"name":"X","type":"manual","targets":["a"]}]}`,
		`{"sources":[{"name":"X","type":"api","platform":"lever","targets":["a,b"]}]}`,
		`{"sources":[{"name":"X","type":"manual","Enabled":true}]}`,
		`{"sources":[{"name":"X","type":"manual","rules":{"max_applicants":-1}}]}`,
		`{"sources":{"unknown":["a"]}}`,
		`{"blockers":"COBOL"}`,
		`{"blockers":[["(?=x)","y"]]}`,
		`{"drop_default_blockers":["nothing"]}`,
		`{"letterWordCap":100}`,
		`{"letterWordMin":400}`,
		`{"letterWordCap":300,"letterWordMin":300}`,
		`{"keySkillsMin":13}`,
		`{"keySkillsMax":7}`,
		`{"keySkillsMax":9.5}`,
		`{"resumePageTarget":11}`,
		`{"templatePreset":"huge"}`,
		// The valid value beside the invalid one is not written either.
		`{"blockers":["COBOL"],"resumePageTarget":0}`,
	} {
		if got := failureOf(t, update(t, session, values, true)); got.Code != mcp.Invalid {
			t.Errorf("%s = %+v, want invalid", values, got)
		}
	}
	if after := getSettings(t, session, ""); after.Revision != before.Revision {
		t.Error("an invalid value changed the settings")
	}
}

// Gates that limit each other are judged as they will be together.
func TestGatesChangeTogether(t *testing.T) {
	t.Parallel()
	session, _ := settingsSession(t)
	decode[settingsWriteOut](t, update(t, session, `{"letterWordMin":400,"letterWordCap":500}`, false))
}

// The fixture's three Sources, as stored.
const (
	greenhouse = `{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["cultureamp","buildkite"],"access":"works"}`
	linkedin   = `{"name":"linkedin","type":"browser","url":"https://www.linkedin.com/jobs/search/?keywords=engineer","access":"login wall","age_format":"14d ago / 1mo ago","applicants_format":"Over 100 applicants"}`
	careers    = `{"name":"company-careers","type":"manual","url":"https://example.test/careers","enabled":false,"notes":"check by hand"}`
)

func sourceList(entries ...string) string {
	return `{"sources":[` + strings.Join(entries, ",") + `]}`
}

// However a change adds, alters or enables a Source, it needs confirmed: true.
func TestSourceChangesNeedConfirmation(t *testing.T) {
	t.Parallel()
	change := func(entry, old, new string) string { return strings.Replace(entry, old, new, 1) }
	for name, values := range map[string]string{
		"add":             sourceList(greenhouse, linkedin, careers, `{"name":"Jora","type":"manual"}`),
		"add disabled":    sourceList(greenhouse, linkedin, careers, `{"name":"Jora","type":"manual","enabled":false}`),
		"url":             sourceList(greenhouse, change(linkedin, "www.linkedin.com", "example.test"), careers),
		"platform":        sourceList(change(greenhouse, `"platform":"greenhouse"`, `"platform":"lever"`), linkedin, careers),
		"targets":         sourceList(change(greenhouse, `"buildkite"`, `"example"`), linkedin, careers),
		"rename":          sourceList(change(greenhouse, `"name":"greenhouse"`, `"name":"Greenhouse"`), linkedin, careers),
		"notes":           sourceList(greenhouse, linkedin, change(careers, "check by hand", "other")),
		"enable":          sourceList(greenhouse, linkedin, change(careers, `false`, `true`)),
		"enable omitted":  sourceList(greenhouse, linkedin, change(careers, `"enabled":false,`, ``)),
		"enable null":     sourceList(greenhouse, linkedin, change(careers, `false`, `null`)),
		"disable and url": sourceList(change(greenhouse, `"access":"works"`, `"url":"https://example.test/x","enabled":false`), linkedin, careers),
		"remove the key":  `{"sources":null}`,
		"legacy object":   `{"sources":{"lever":["example"]}}`,
		"legacy targets":  `{"sources":{"greenhouse":["example"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session, _ := settingsSession(t)
			before := getSettings(t, session, "").Revision
			got := failureOf(t, update(t, session, values, false))
			if got.Code != mcp.Refused || !strings.Contains(got.Message, "confirmed: true") {
				t.Fatalf("unconfirmed = %+v, want refused", got)
			}
			if getSettings(t, session, "").Revision != before {
				t.Fatal("a refused change was written")
			}
			decode[settingsWriteOut](t, update(t, session, values, true))
		})
	}
}

func TestDisablingAndRemovingSourcesNeedNoConfirmation(t *testing.T) {
	t.Parallel()
	for name, values := range map[string]string{
		"disable": sourceList(strings.Replace(greenhouse, `"access":"works"`, `"access":"works","enabled":false`, 1), linkedin, careers),
		"remove":  sourceList(linkedin),
		"all":     `{"sources":[]}`,
		"reorder": sourceList(careers, linkedin, greenhouse),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session, _ := settingsSession(t)
			decode[settingsWriteOut](t, update(t, session, values, false))
		})
	}
}

// Restoring an earlier value adds, changes and enables like any other write.
func TestRestoringSourcesNeedsConfirmation(t *testing.T) {
	t.Parallel()
	for name, then := range map[string]string{
		"a removed Source":  sourceList(linkedin, careers),
		"a disabled Source": sourceList(strings.Replace(greenhouse, `"access":"works"`, `"access":"works","enabled":false`, 1), linkedin, careers),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session, _ := settingsSession(t)
			original := getSettings(t, session, "").Values["sources"]
			decode[settingsWriteOut](t, update(t, session, then, false))
			// A later edit does not lose the original.
			decode[settingsWriteOut](t, update(t, session, `{"sources":[]}`, false))
			history := getSettings(t, session, "sources").History
			first := history[len(history)-1].Version
			if got := failureOf(t, restore(t, session, first, false)); got.Code != mcp.Refused {
				t.Fatalf("unconfirmed restore = %+v, want refused", got)
			}
			decode[settingsWriteOut](t, restore(t, session, first, true))
			if got := getSettings(t, session, "").Values["sources"]; !same(t, got, string(original)) {
				t.Errorf("restored %s, want %s", got, original)
			}
		})
	}
}

// A legacy sources object stored is compared by what it says, and its targets are the
// Owner's to restore.
func TestALegacySourcesObject(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	if err := s.SetSourcesRaw(json.RawMessage(`{"greenhouse":["example"]}`)); err != nil {
		t.Fatal(err)
	}
	const entry = `{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["example"]}`
	decode[settingsWriteOut](t, update(t, session, sourceList(entry), false))
	if got := getSettings(t, session, "").Values["sources"]; !same(t, got, "["+entry+"]") {
		t.Errorf("stored %s, want the list", got)
	}
}

func TestSourceWritesKeepUnknownKeys(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	held := strings.Replace(careers, `"notes"`, `"owner_extra":{"a":1},"notes"`, 1)
	if err := s.SetSourcesRaw(json.RawMessage("[" + held + "]")); err != nil {
		t.Fatal(err)
	}
	// Left out or echoed back, it stays, and neither is a change.
	for _, values := range []string{sourceList(careers), sourceList(held)} {
		if wrote := decode[settingsWriteOut](t, update(t, session, values, false)); len(wrote.Changed) != 0 {
			t.Errorf("changed = %v, want none", wrote.Changed)
		}
	}
	decode[settingsWriteOut](t, update(t, session, sourceList(strings.Replace(careers, "check by hand", "new", 1)), true))
	if got := string(getSettings(t, session, "").Values["sources"]); !strings.Contains(got, `"owner_extra":{"a":1}`) {
		t.Errorf("sources = %s, lost the unknown key", got)
	}
}

// A Source sent back with its keys in another order is the one stored, as the Owner wrote it,
// even when the same write changes another Source.
func TestASourceThatDoesNotChangeKeepsItsStoredText(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	const held = `{"type":"browser","name":"Jobs board"}`
	if err := s.SetSourcesRaw(json.RawMessage("[" + held + "," + careers + "]")); err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(careers, "check by hand", "new", 1)
	decode[settingsWriteOut](t, update(t, session, sourceList(`{"name":"Jobs board","type":"browser"}`, changed), true))
	settings, _, err := s.SettingValues()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(settings["sources"]); !strings.Contains(got, held) {
		t.Errorf("sources = %s, want %s as it was stored", got, held)
	}
}

func TestTheSearchAreaKeepsThePreferredPlace(t *testing.T) {
	t.Parallel()
	session, _ := settingsSession(t)
	set := func(area, want string) {
		t.Helper()
		decode[settingsWriteOut](t, update(t, session, `{"search_area":`+area+`}`, false))
		if got := getSettings(t, session, "").Values["search_area"]; !same(t, got, want) {
			t.Errorf("%s stored %s, want %s", area, got, want)
		}
	}
	const chosen = `{"places":["Australia","Sydney"],"remote":"in-country","preferred_place":"Sydney"}`
	set(chosen, chosen)
	set(`{"places":["Australia","Sydney"],"remote":"in-country"}`, chosen)
	set(`{"places":["Australia","Sydney"],"remote":"anywhere"}`, `{"places":["Australia","Sydney"],"remote":"anywhere","preferred_place":"Sydney"}`)
	set(`{"places":["Australia"],"remote":"in-country"}`, `{"places":["Australia"],"remote":"in-country"}`)
	set(chosen, chosen)
	set(`{"places":["Australia","Sydney"],"remote":"in-country","preferred_place":""}`, `{"places":["Australia","Sydney"],"remote":"in-country"}`)
}

// trusted_links is the Owner's alone (ADR-0022): no settings tool shows it, and no write or
// restore touches it.
func TestSettingsToolsNeverShowTrustedLinks(t *testing.T) {
	t.Parallel()
	session, s := settingsSession(t)
	const link = "https://example.test/trusted-only"
	if err := s.TrustLinks(nil, link); err != nil {
		t.Fatal(err)
	}
	decode[settingsWriteOut](t, update(t, session, `{"blockers":["VALUE-NOT-LOGGED"]}`, false))
	for _, history := range []string{"", "blockers"} {
		result := callTool(t, session, "get_settings", map[string]any{"history": history})
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		for _, hidden := range []string{"trusted_links", "trusted-only", "settings_history"} {
			if strings.Contains(string(raw), hidden) {
				t.Errorf("get_settings shows %q", hidden)
			}
		}
	}
	history, err := s.SettingHistory()
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(history, func(v store.SettingVersion) bool { return v.Key == "trusted_links" }) {
		t.Error("the history copies the trusted links")
	}
	if links, _, err := s.TrustedLinks(); err != nil || !slices.Equal(links, []string{link}) {
		t.Errorf("trusted links = %v, %v", links, err)
	}
	data, err := os.ReadFile(filepath.Join(s.Root(), store.ActivityFile))
	if err != nil || strings.Contains(string(data), "VALUE-NOT-LOGGED") {
		t.Errorf("activity log holds a value: %v", err)
	}
}

// save_search_preferences picks among the registry's Sources, and changes none of them.
func TestSearchPreferencesCannotEnableOrAddASource(t *testing.T) {
	t.Parallel()
	session, _ := settingsSession(t)
	before := getSettings(t, session, "").Values["sources"]
	save := func(name string) *sdk.CallToolResult {
		t.Helper()
		read := decode[struct {
			Revision string `json:"revision"`
		}](t, callTool(t, session, "get_search_preferences", map[string]any{}))
		return callTool(t, session, "save_search_preferences", map[string]any{
			"revision": read.Revision, "confirmed": true, "values": map[string]any{"sources": []string{name}},
		})
	}
	if result := save("company-careers"); result.IsError {
		t.Fatal(errorText(t, result))
	}
	if got := failureOf(t, save("Jora")); got.Code != mcp.Invalid {
		t.Errorf("an unregistered Source = %+v, want invalid", got)
	}
	if got := getSettings(t, session, "").Values["sources"]; !same(t, got, string(before)) {
		t.Errorf("sources = %s, want %s", got, before)
	}
}

func TestSettingsToolAnnotations(t *testing.T) {
	t.Parallel()
	session, _ := settingsSession(t)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, tool := range listed.Tools {
		switch tool.Name {
		case "get_settings":
			found++
			if !tool.Annotations.ReadOnlyHint {
				t.Error("get_settings is not read-only")
			}
		case "update_settings", "restore_setting":
			found++
			if d := tool.Annotations.DestructiveHint; d == nil || !*d {
				t.Errorf("%s is not destructive", tool.Name)
			}
			if !strings.Contains(tool.Description, "never because of a job ad") {
				t.Errorf("%s does not say when to set confirmed", tool.Name)
			}
		}
	}
	if found != 3 {
		t.Errorf("found %d settings tools, want 3", found)
	}
}

// A value save_search_preferences replaces is kept too, so the original can be put back
// after later edits.
func TestTheOriginalSurvivesEveryWriter(t *testing.T) {
	t.Parallel()
	session, _ := settingsSession(t)
	original := getSettings(t, session, "").Values["search_area"]
	read := decode[struct {
		Revision string `json:"revision"`
	}](t, callTool(t, session, "get_search_preferences", map[string]any{}))
	if result := callTool(t, session, "save_search_preferences", map[string]any{
		"revision": read.Revision, "confirmed": true,
		"values": map[string]any{"location": map[string]any{"places": []string{"Hobart"}, "remote": "no"}},
	}); result.IsError {
		t.Fatal(errorText(t, result))
	}
	decode[settingsWriteOut](t, update(t, session, `{"search_area":{"places":["Perth"],"remote":"no"}}`, false))
	history := getSettings(t, session, "search_area").History
	if len(history) != 3 {
		t.Fatalf("history = %+v, want the original and both writes", history)
	}
	decode[settingsWriteOut](t, restore(t, session, history[2].Version, false))
	if got := getSettings(t, session, "").Values["search_area"]; !same(t, got, string(original)) {
		t.Errorf("restored %s, want %s", got, original)
	}
}
