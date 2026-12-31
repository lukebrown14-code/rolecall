package mcp_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

type profileFileOut struct {
	File     string `json:"file"`
	Exists   bool   `json:"exists"`
	Revision string `json:"revision"`
	Text     string `json:"text"`
	Sections []struct {
		Index   int    `json:"index"`
		Heading string `json:"heading"`
	} `json:"sections"`
}

type profileWriteOut struct {
	Version  int64  `json:"version"`
	Revision string `json:"revision"`
	Changed  bool   `json:"changed"`
}

type profileChangeOut struct {
	Record  int64 `json:"record"`
	Version int64 `json:"version"`
}

type profileHistoryOut struct {
	Versions []struct {
		Version int64  `json:"version"`
		Record  int64  `json:"record"`
		Actor   string `json:"actor"`
		Removed bool   `json:"removed"`
		Text    string `json:"text"`
	} `json:"versions"`
	Text string `json:"text"`
}

// The bullet the Owner asks a client to remove, and the section it is under.
const (
	wrongBullet       = "- Moved the team's CI from Jenkins to GitHub Actions.\n"
	experienceHeading = "Experience"
)

func profileSession(t *testing.T) (*sdk.ClientSession, *store.Store) {
	t.Helper()
	s := fixtureStore(t)
	return newSession(t, s, pluginDir(t)), s
}

func readProfile(t *testing.T, session *sdk.ClientSession, file string) profileFileOut {
	t.Helper()
	return decode[profileFileOut](t, callTool(t, session, "read_profile_file", map[string]any{"file": file}))
}

// sectionBody is the text under heading in text, up to the next `## ` heading.
func sectionBody(t *testing.T, text, heading string) string {
	t.Helper()
	_, rest, ok := strings.Cut("\n"+text, "\n## "+heading+"\n")
	if !ok {
		t.Fatalf("no section %q", heading)
	}
	body, _, _ := strings.Cut(rest, "\n## ")
	return body
}

func sectionIndex(t *testing.T, read profileFileOut, heading string) int {
	t.Helper()
	i := slices.IndexFunc(read.Sections, func(s struct {
		Index   int    `json:"index"`
		Heading string `json:"heading"`
	}) bool {
		return s.Heading == heading
	})
	if i < 0 {
		t.Fatalf("sections %+v have no %q", read.Sections, heading)
	}
	return read.Sections[i].Index
}

// The Owner asks a client to remove one wrong bullet: whether it sends the section or the
// whole file back without it, only that line changes, and the Profile's history says the
// client made the change.
func TestRemovingOneBulletChangesOnlyThatText(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"replace_profile_section", "replace_profile_file"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			session, s := profileSession(t)
			before := readProfile(t, session, "master-profile.md")
			if !strings.Contains(before.Text, wrongBullet) {
				t.Fatalf("fixture has no %q", wrongBullet)
			}
			args := map[string]any{"file": "master-profile.md", "revision": before.Revision}
			if tool == "replace_profile_section" {
				args["section"] = sectionIndex(t, before, experienceHeading)
				args["heading"] = experienceHeading
				args["body"] = strings.Replace(sectionBody(t, before.Text, experienceHeading), wrongBullet, "", 1)
			} else {
				args["text"] = strings.Replace(before.Text, wrongBullet, "", 1)
			}
			wrote := decode[profileWriteOut](t, callTool(t, session, tool, args))
			after := readProfile(t, session, "master-profile.md")
			if want := strings.Replace(before.Text, wrongBullet, "", 1); after.Text != want {
				t.Errorf("file =\n%s\nwant only the bullet gone:\n%s", after.Text, want)
			}
			if !wrote.Changed || wrote.Revision != after.Revision || wrote.Revision == before.Revision {
				t.Errorf("result = %+v, file revision %s", wrote, after.Revision)
			}
			history, err := s.ProfileHistory("document")
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(history, func(v store.ProfileVersion) bool { return v.Document == "master-profile.md" })
			if i < 0 || history[i].Actor != "Harness" {
				t.Fatalf("newest master-profile.md version = %+v, want the Harness's", history[i])
			}
			record := toolRecord(t, s.Root(), tool)
			if record["outcome"] != "ok" || record["file"] != "master-profile.md" || record["version"] != fmt.Sprint(history[i].ID) || strings.Contains(fmt.Sprint(record), "Jenkins") {
				t.Errorf("activity record = %+v, want ok, the file and version %d, and no file text", record, history[i].ID)
			}
			if wrote.Version != history[i].ID {
				t.Errorf("result version = %d, want %d", wrote.Version, history[i].ID)
			}
		})
	}
}

// A write at a revision the file no longer holds is refused and changes nothing, so a
// client cannot overwrite an edit it never read.
func TestProfileWritesRefuseAStaleRevision(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	read := readProfile(t, session, "master-profile.md")
	first := map[string]any{"file": "master-profile.md", "revision": read.Revision, "text": read.Text + "\nOne more line.\n"}
	decode[profileWriteOut](t, callTool(t, session, "replace_profile_file", first))
	current := readProfile(t, session, "master-profile.md")
	for tool, args := range map[string]map[string]any{
		"replace_profile_file": {"file": "master-profile.md", "revision": read.Revision, "text": "# Replaced\n"},
		"replace_profile_section": {
			"file": "master-profile.md", "revision": read.Revision,
			"section": sectionIndex(t, read, experienceHeading), "heading": experienceHeading, "body": "- Replaced\n",
		},
	} {
		got := failureOf(t, callTool(t, session, tool, args))
		if got.Code != mcp.Refused || !strings.Contains(got.Message, "changed since it was read") {
			t.Errorf("%s at a stale revision = %+v, want refused", tool, got)
		}
	}
	if after := readProfile(t, session, "master-profile.md"); after.Text != current.Text {
		t.Error("a stale write changed the file")
	}
}

// The tools take only the four Profile files, by name, and refuse what would wipe a file
// or write a section the client did not mean.
func TestProfileWritesRefuseWhatIsNotAllowed(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	read := readProfile(t, session, "master-profile.md")
	experience := sectionIndex(t, read, experienceHeading)
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		code mcp.Code
	}{
		"form answers":   {"read_profile_file", map[string]any{"file": "form-answers.yml"}, mcp.Invalid},
		"a path":         {"replace_profile_file", map[string]any{"file": "../workspace.json", "revision": "", "text": "{}"}, mcp.Invalid},
		"an empty file":  {"replace_profile_file", map[string]any{"file": "master-profile.md", "revision": read.Revision, "text": " \n"}, mcp.Invalid},
		"wrong heading":  {"replace_profile_section", map[string]any{"file": "master-profile.md", "revision": read.Revision, "section": experience, "heading": "Summary", "body": "x"}, mcp.Invalid},
		"no section":     {"replace_profile_section", map[string]any{"file": "master-profile.md", "revision": read.Revision, "section": 99, "heading": experienceHeading, "body": "x"}, mcp.Invalid},
		"a private fact": {"restore_profile_version", map[string]any{"file": "private", "was": 1, "version": 1}, mcp.Invalid},
	} {
		got := failureOf(t, callTool(t, session, tc.tool, tc.args))
		if got.Code != tc.code {
			t.Errorf("%s: %s = %+v, want %s", name, tc.tool, got, tc.code)
		}
	}
	if after := readProfile(t, session, "master-profile.md"); after.Text != read.Text {
		t.Error("a refused write changed the file")
	}
}

// Every Profile tool that replaces or removes is marked destructive, so the client asks the
// Owner first; the reads are read-only.
func TestProfileToolAnnotations(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"read_profile_file": false, "profile_history": false,
		"replace_profile_file": true, "replace_profile_section": true, "retire_evidence": true, "restore_profile_version": true,
	}
	for name, destructive := range want {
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

// A replaced file comes back from its history, as the client's change, and a restore at a
// version that is no longer the newest, or of another file, is refused.
func TestRestoreProfileFileVersion(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	original := readProfile(t, session, "master-profile.md")
	decode[profileWriteOut](t, callTool(t, session, "replace_profile_file", map[string]any{
		"file": "master-profile.md", "revision": original.Revision, "text": "# Replaced by mistake\n",
	}))
	history := decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{"file": "master-profile.md"}))
	if len(history.Versions) < 2 || history.Versions[0].Actor != "Harness" {
		t.Fatalf("history = %+v, want the client's version first", history.Versions)
	}
	newest, earlier := history.Versions[0].Version, history.Versions[1].Version
	old := decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{"file": "master-profile.md", "version": earlier}))
	if old.Text != original.Text {
		t.Fatalf("version %d text = %q, want the original", earlier, old.Text)
	}
	projects := decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{"file": "projects.md"}))
	for name, args := range map[string]map[string]any{
		"stale was":    {"file": "master-profile.md", "was": earlier, "version": earlier},
		"another file": {"file": "projects.md", "was": newest, "version": earlier},
		"not earlier":  {"file": "master-profile.md", "was": newest, "version": projects.Versions[0].Version},
	} {
		if got := failureOf(t, callTool(t, session, "restore_profile_version", args)); got.Code != mcp.Refused {
			t.Errorf("%s: restore = %+v, want refused", name, got)
		}
	}
	decode[profileChangeOut](t, callTool(t, session, "restore_profile_version", map[string]any{"file": "master-profile.md", "was": newest, "version": earlier}))
	if after := readProfile(t, session, "master-profile.md"); after.Text != original.Text {
		t.Errorf("restored file = %q, want the original", after.Text)
	}
	history = decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{"file": "master-profile.md"}))
	if history.Versions[0].Actor != "Harness" || history.Versions[1].Version != newest {
		t.Errorf("history after restore = %+v, want the restore as the client's, keeping the replaced version", history.Versions)
	}
}

// When the Owner asks to remove a claim that is also a professional fact, the client
// retires the fact and Documents stop using it; restore_profile_version brings it back.
func TestRetiredEvidenceIsNoLongerUsedByDocuments(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	const claim = "Led 12 projects"
	added := decode[struct {
		Version int64 `json:"version"`
	}](t, callTool(t, session, "capture_evidence", map[string]any{"text": claim, "source": "Owner interview", "basis": "explicit"}))
	used := func() bool {
		t.Helper()
		facts, err := s.DocumentEvidence()
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(facts, claim)
	}
	if !used() {
		t.Fatal("a captured fact is not used by Documents")
	}
	retired := decode[profileChangeOut](t, callTool(t, session, "retire_evidence", map[string]any{"version": added.Version}))
	if used() {
		t.Error("a retired fact is still used by Documents")
	}
	if got := failureOf(t, callTool(t, session, "retire_evidence", map[string]any{"version": added.Version})); got.Code != mcp.Refused {
		t.Errorf("retiring at a stale version = %+v, want refused", got)
	}
	history := decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{}))
	if len(history.Versions) == 0 || history.Versions[0].Version != retired.Version || !history.Versions[0].Removed || history.Versions[0].Actor != "Harness" {
		t.Fatalf("history = %+v, want the client's retirement first", history.Versions)
	}
	decode[profileChangeOut](t, callTool(t, session, "restore_profile_version", map[string]any{"was": retired.Version, "version": added.Version}))
	if !used() {
		t.Error("a restored fact is not used by Documents")
	}
}

func TestCheckExperienceTotalsPreviewsDraftWithoutSaving(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	before := readProfile(t, session, "master-profile.md")
	draft := "## Experience\n\n### Studio\n**Dates:** 2020-01 – 2020-12\n\n## Experience totals\n\n### Design\n**Years:** 2\n**Roles:** Studio\n"
	got := decode[struct {
		Totals []store.ExperienceTotal `json:"totals"`
	}](t, callTool(t, session, "check_experience_totals", map[string]any{"text": draft}))
	if len(got.Totals) != 1 || !got.Totals[0].Warning || got.Totals[0].MaxMonths != 12 {
		t.Fatalf("unexpected draft check: %+v", got)
	}
	after := readProfile(t, session, "master-profile.md")
	if after.Revision != before.Revision {
		t.Fatal("checking a draft changed the Profile")
	}
}

func TestExperienceKeepSurvivesContactAndProfileRestore(t *testing.T) {
	t.Parallel()
	session, workspace := profileSession(t)
	const master = "## Experience\n\n### Studio\n**Dates:** 2020 – 2021\n\n## Summary\n\nDesigner with nine years of experience.\n"
	const file = "master-profile.md"
	before := readProfile(t, session, file)
	edit, err := workspace.ReplaceProfileDocument(file, master, before.Revision)
	if err != nil {
		t.Fatal(err)
	}
	versions, err := workspace.ProfileHistory("document")
	if err != nil {
		t.Fatal(err)
	}
	original := versions[slices.IndexFunc(versions, func(v store.ProfileVersion) bool { return v.Document == file })].ID
	now := time.Now()
	total := store.ExperienceTotals(master, now)[0]
	if err := workspace.KeepExperienceTotal(total.Key, edit.Revision(), now); err != nil {
		t.Fatal(err)
	}
	saved := readProfile(t, session, file)
	if _, _, err := workspace.SetProfileContact(map[string]string{"Name": "Alex"}, saved.Revision); err != nil {
		t.Fatal(err)
	}
	assertQuiet := func() {
		t.Helper()
		doc, err := workspace.ReadMasterProfile()
		if err != nil {
			t.Fatal(err)
		}
		if store.ExperienceTotals(string(doc.Bytes()), now)[0].Warning {
			t.Fatal("an edit outside the dates and figure brought back the warning")
		}
	}
	assertQuiet()
	versions, err = workspace.ProfileHistory("document")
	if err != nil {
		t.Fatal(err)
	}
	latest := versions[slices.IndexFunc(versions, func(v store.ProfileVersion) bool { return v.Document == file })].ID
	if err := workspace.ChangeProfileRecord(store.ProfileChange{Action: "restore", Kind: "document", Was: latest, Restore: original}); err != nil {
		t.Fatal(err)
	}
	assertQuiet()
}
