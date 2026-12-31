package mcp_test

// check_rules and apply_rules over the Search rules check --apply it replaced, and
// profile_drift over the drift cases (its URL check is not ported).

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type ruleRow struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Reasons []struct {
		Reason  string `json:"reason"`
		Certain bool   `json:"certain"`
	} `json:"reasons"`
}

type checkRulesOut struct {
	WouldDismiss []ruleRow `json:"would_dismiss"`
	Drafts       []ruleRow `json:"drafts"`
	Borderline   []ruleRow `json:"borderline"`
}

type ruleResult struct {
	ID        string   `json:"id"`
	Dismissed bool     `json:"dismissed"`
	Reason    string   `json:"reason"`
	Note      string   `json:"note"`
	Code      mcp.Code `json:"code"`
	Message   string   `json:"message"`
}

type applyRulesOut struct {
	Dismissed []string     `json:"dismissed"`
	Results   []ruleResult `json:"results"`
}

type driftOut struct {
	Stale []struct {
		ID       string   `json:"id"`
		Document string   `json:"document"`
		Reasons  []string `json:"reasons"`
	} `json:"stale"`
}

// The old label is past a 30-day limit whatever today is.
const oldAd = "posted_label: \"Posted 30+ Days Ago\"\n"

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// putApplication writes jobs/SWE/<name> with extra meta.yml keys, at status, and returns
// its meta.yml path.
func putApplication(t *testing.T, root, name, keys, status string) string {
	t.Helper()
	meta := filepath.Join(root, "jobs", "SWE", name, "meta.yml")
	if _, err := os.Stat(filepath.Join(root, "workspace.json")); err != nil {
		put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	}
	put(t, meta, "schema: 1\ntitle: Engineer\ncompany: "+name+"\ntrack: SWE\n"+keys+
		"status_log:\n  - {status: "+status+", at: 2026-11-01}\n")
	return meta
}

func rulesSession(t *testing.T, root string) *sdk.ClientSession {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return newSession(t, s, "")
}

func readAll(t *testing.T, root string) map[string]string {
	t.Helper()
	files := records(t, root)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && bookkeeping(d.Name()) {
			return fs.SkipDir
		}
		if err != nil || d.IsDir() || bookkeeping(d.Name()) {
			return err
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func rowIDs(rows []ruleRow) []string {
	ids := []string{}
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

// ruleWorkspace is one Application of each kind apply_rules tells apart.
func ruleWorkspace(t *testing.T) string {
	t.Helper()
	root := ruleFiles(t)
	breakRecord(t, root, "SWE/broken")
	return root
}

// ruleFiles is ruleWorkspace before it is imported, for a test that adds to it first.
func ruleFiles(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"],"search_rules":{"max_posting_age_days":30}}`)
	putApplication(t, root, "old", oldAd, "Lead")
	putApplication(t, root, "edge", "posted_label: \"1mo ago\"\n", "Lead")
	putApplication(t, root, "drafted", oldAd, "Draft")
	putApplication(t, root, "kept", oldAd+"filter_overruled: true\n", "Lead")
	putApplication(t, root, "sent", oldAd, "Applied")
	putApplication(t, root, "fresh", "posted_label: \"today\"\n", "Lead")
	putApplication(t, root, "broken", "", "Lead")
	return root
}

func TestRuleToolAnnotations(t *testing.T) {
	t.Parallel()
	session := fixtureSession(t)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, tool := range listed.Tools {
		a := tool.Annotations
		switch tool.Name {
		case "check_rules", "profile_drift":
			found++
			if !a.ReadOnlyHint {
				t.Errorf("%s is not readOnlyHint", tool.Name)
			}
		case "apply_rules":
			found++
			if a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint {
				t.Errorf("apply_rules annotations = %+v", a)
			}
		}
	}
	if found != 3 {
		t.Fatalf("found %d of the three tools", found)
	}
}

func TestCheckRulesSeparatesLeadsDraftsAndBorderline(t *testing.T) {
	t.Parallel()
	root := ruleWorkspace(t)
	session := rulesSession(t, root)
	before := readAll(t, root)

	for _, c := range []struct {
		includeDrafts bool
		would, drafts []string
	}{
		{false, []string{"SWE/old"}, []string{"SWE/drafted"}},
		{true, []string{"SWE/drafted", "SWE/old"}, []string{}},
	} {
		out := decode[checkRulesOut](t, callTool(t, session, "check_rules", map[string]any{"include_drafts": c.includeDrafts}))
		if !slices.Equal(rowIDs(out.WouldDismiss), c.would) || !slices.Equal(rowIDs(out.Drafts), c.drafts) ||
			!slices.Equal(rowIDs(out.Borderline), []string{"SWE/edge"}) {
			t.Fatalf("include_drafts %v: %+v", c.includeDrafts, out)
		}
		if r := out.Borderline[0].Reasons; len(r) != 1 || r[0].Reason != "expired" || r[0].Certain {
			t.Fatalf("borderline reasons = %+v", r)
		}
	}
	if !equalFiles(before, readAll(t, root)) {
		t.Fatal("check_rules wrote")
	}
}

func equalFiles(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for path, text := range a {
		if b[path] != text {
			return false
		}
	}
	return true
}

func TestTitleDismissalStoresAReasonV0112CanRead(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"],"search_rules":{"exclude_titles":["Engineer"]}}`)
	putApplication(t, root, "harness-lead", "added_by: agent\n", "Lead")
	session := rulesSession(t, root)
	const id = "SWE/harness-lead"
	got := decode[applyRulesOut](t, callTool(t, session, "apply_rules", map[string]any{"ids": []string{id}}))
	if !slices.Equal(got.Dismissed, []string{id}) || len(got.Results) != 1 || got.Results[0].Reason != "title" {
		t.Fatalf("apply_rules = %+v", got)
	}
	// v0.11.2 accepts blocker and reads the explanation from the existing filter_note field.
	meta := recordText(t, root, id)
	for _, want := range []string{`filter_reason: "blocker"`, `filter_note: "title contains Engineer"`, "status: Dismissed"} {
		if !strings.Contains(meta, want) {
			t.Errorf("stored record is missing %s:\n%s", want, meta)
		}
	}
}

func TestApplyRulesReportsEveryID(t *testing.T) {
	t.Parallel()
	root := ruleWorkspace(t)
	session := rulesSession(t, root)
	before := readAll(t, root)
	ids := []string{"SWE/old", "SWE/edge", "SWE/drafted", "SWE/kept", "SWE/sent", "SWE/fresh", "SWE/broken",
		"SWE/nobody", "../outside", "SWE/old"}

	out := decode[applyRulesOut](t, callTool(t, session, "apply_rules", map[string]any{"ids": ids}))

	if !slices.Equal(out.Dismissed, []string{"SWE/old"}) {
		t.Fatalf("dismissed = %q", out.Dismissed)
	}
	want := []struct {
		id   string
		code mcp.Code
		says string
	}{
		{"SWE/old", "", ""},
		{"SWE/edge", mcp.Refused, "borderline"},
		{"SWE/drafted", mcp.Refused, "include_drafts"},
		{"SWE/kept", mcp.Refused, "the Owner restored it"},
		{"SWE/sent", mcp.Refused, "Applied"},
		{"SWE/fresh", mcp.Refused, "no Search rule"},
		{"SWE/broken", mcp.Malformed, "SWE/broken: cannot be read"},
		{"SWE/nobody", mcp.NotFound, "does not exist"},
		{"../outside", mcp.Invalid, ".."},
	}
	if len(out.Results) != len(want) {
		t.Fatalf("results = %+v", out.Results)
	}
	for i, w := range want {
		r := out.Results[i]
		if r.ID != w.id || r.Code != w.code || r.Dismissed != (w.code == "") || !strings.Contains(r.Message, w.says) {
			t.Errorf("result %d = %+v, want %+v", i, r, w)
		}
		if strings.Contains(r.Message, secret) {
			t.Errorf("result %d quotes a file: %s", i, r.Message)
		}
		if strings.Contains(r.Message, root) {
			t.Errorf("result %d shows where the Workspace is: %s", i, r.Message)
		}
	}
	if r := out.Results[0]; r.Reason != "expired" || !strings.Contains(r.Note, "limit 30 days") {
		t.Fatalf("dismissed result = %+v", r)
	}
	after := readAll(t, root)
	old := "record " + filepath.Join(root, "jobs", "SWE", "old")
	if !strings.Contains(after[old], "filter_reason: \"expired\"\n") || !strings.Contains(after[old], "{status: Dismissed, at: ") {
		t.Fatalf("old meta.yml =\n%s", after[old])
	}
	delete(before, old)
	delete(after, old)
	if !equalFiles(before, after) {
		t.Fatal("apply_rules wrote to an Application it did not dismiss")
	}

	out = decode[applyRulesOut](t, callTool(t, session, "apply_rules",
		map[string]any{"ids": []string{"SWE/drafted", "SWE/kept", "SWE/old"}, "include_drafts": true}))
	if !slices.Equal(out.Dismissed, []string{"SWE/drafted"}) || out.Results[2].Code != mcp.Refused {
		t.Fatalf("with drafts = %+v", out)
	}
}

func TestApplyRulesCarriesOnPastAFailedWrite(t *testing.T) {
	t.Parallel()
	root := ruleFiles(t)
	putApplication(t, root, "other", oldAd, "Lead")
	// The database refuses any change to one record, as a full disk would.
	sqlExec(t, root, "CREATE TRIGGER disk_full BEFORE UPDATE ON applications WHEN OLD.folder='jobs/SWE/old' BEGIN SELECT RAISE(ABORT,'disk full'); END")

	out := decode[applyRulesOut](t, callTool(t, rulesSession(t, root), "apply_rules",
		map[string]any{"ids": []string{"SWE/old", "SWE/other"}}))

	if !slices.Equal(out.Dismissed, []string{"SWE/other"}) || out.Results[0].Code != mcp.ExternalFailed {
		t.Fatalf("out = %+v", out)
	}
}

func TestRuleToolFailures(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"],"blockers":[["(`+secret+`","label"]]}`)
	session := rulesSession(t, root)

	for tool, args := range map[string]map[string]any{"check_rules": {}, "apply_rules": {"ids": []string{"SWE/a"}}} {
		body := failureOf(t, callTool(t, session, tool, args))
		if body.Code != mcp.Malformed || !strings.Contains(body.Message, "rolecall.sqlite") || strings.Contains(body.Message, secret) {
			t.Errorf("%s = %+v", tool, body)
		}
	}
	if body := failureOf(t, callTool(t, session, "apply_rules", map[string]any{"ids": []string{}})); body.Code != mcp.Invalid {
		t.Errorf("no ids = %+v", body)
	}
}

const driftProfile = `# Master Profile

## Experience

### Acme — Sydney, AU

**Dates:** 2022 – 2025
**Canonical title:** Software Engineer

- Cut build time by 40%
- Built the payments service

## Metrics register

| Metric | Value |
| :-- | :-- |
| Build time | 40% |

## Facts that are NOT available

- No cloud certifications
`

func TestProfileDrift(t *testing.T) {
	t.Parallel()
	const cut = "- Cut build time by 40%\n"
	const rust = "I have shipped Rust services.\n"
	removed := strings.ReplaceAll(strings.ReplaceAll(driftProfile, "40%", ""), "by \n", "\n")
	noRust := strings.Replace(driftProfile, "- No cloud certifications", "- No Rust experience", 1)

	for _, c := range []struct {
		name, app, profile, status, document, text, says string
	}{
		{"a clean draft", "", driftProfile, "Draft", "resume.md", cut, ""},
		{"a removed metric", "", removed, "Lead", "resume.md", cut, "40%"},
		{"not yet unavailable", "", driftProfile, "Draft", "cover-letter.md", rust, ""},
		{"a fact moved to not available", "", noRust, "Draft", "cover-letter.md", rust, "Rust"},
		{"sent Applications are ignored", "", driftProfile, "Applied", "resume.md", "- Grew revenue by 900%\n", ""},
		{"an invented metric", "", driftProfile, "Draft", "resume.md", "- Grew revenue by 900%\n", "900%"},
		{"an employer's digits are its name", "4-Sight", driftProfile, "Draft", "cover-letter.md", "I want to join 4-Sight.\n", ""},
		{"an employer's digits do not excuse a claim", "4-Sight", driftProfile, "Draft", "cover-letter.md", "Made the build 4x faster at 4-Sight.\n", "4"},
		{"an empty document", "", driftProfile, "Draft", "resume.md", "  \n", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "profile", "master-profile.md"), c.profile)
			app := c.app
			if app == "" {
				app = "acme"
			}
			meta := putApplication(t, root, app, "", c.status)
			put(t, filepath.Join(filepath.Dir(meta), c.document), c.text)
			session := rulesSession(t, root)
			before := readAll(t, root)

			out := decode[driftOut](t, callTool(t, session, "profile_drift", map[string]any{}))

			if c.says == "" {
				if len(out.Stale) != 0 {
					t.Fatalf("stale = %+v", out.Stale)
				}
			} else if len(out.Stale) != 1 || out.Stale[0].ID != "SWE/"+app || out.Stale[0].Document != c.document ||
				!strings.Contains(out.Stale[0].Reasons[0], c.says) {
				t.Fatalf("stale = %+v, want %s naming %s", out.Stale, c.document, c.says)
			}
			if !equalFiles(before, readAll(t, root)) {
				t.Fatal("profile_drift wrote")
			}
		})
	}
}

func TestProfileDriftOfOneApplication(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, filepath.Join(root, "profile", "master-profile.md"), driftProfile)
	for name, status := range map[string]string{"one": "Draft", "two": "Draft", "sent": "Applied"} {
		meta := putApplication(t, root, name, "", status)
		put(t, filepath.Join(filepath.Dir(meta), "resume.md"), "- Grew revenue by 900%\n")
	}
	putApplication(t, root, "broken", "", "Lead")
	linked := putApplication(t, root, "linked", "", "Draft")
	breakRecord(t, root, "SWE/broken")
	// A symlinked Document is not the Harness's file. A Workspace holding one cannot be
	// imported, so it is made after the import.
	outside := filepath.Join(t.TempDir(), "elsewhere.md")
	put(t, outside, "- "+secret+" 900%\n")
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(linked), "resume.md")); err != nil {
		t.Fatal(err)
	}
	session := rulesSession(t, root)
	ask := func(id string) *sdk.CallToolResult {
		return callTool(t, session, "profile_drift", map[string]any{"id": id})
	}

	if out := decode[driftOut](t, ask("SWE/two")); len(out.Stale) != 1 || out.Stale[0].ID != "SWE/two" {
		t.Fatalf("stale = %+v", out.Stale)
	}
	if out := decode[driftOut](t, callTool(t, session, "profile_drift", map[string]any{})); len(out.Stale) != 2 {
		t.Fatalf("stale = %+v", out.Stale)
	}
	if out := decode[driftOut](t, ask("SWE/linked")); len(out.Stale) != 0 {
		t.Fatalf("a linked Document was read: %+v", out.Stale)
	}
	for id, code := range map[string]mcp.Code{
		"SWE/sent": mcp.Refused, "SWE/broken": mcp.Malformed, "SWE/nobody": mcp.NotFound, "../outside": mcp.Invalid,
	} {
		if body := failureOf(t, ask(id)); body.Code != code || strings.Contains(body.Message, secret) {
			t.Errorf("%s = %+v, want %s", id, body, code)
		}
	}
}
