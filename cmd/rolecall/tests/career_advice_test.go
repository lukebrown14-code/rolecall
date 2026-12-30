package main_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCareerAdviceUsesSavedAdAndProfile(t *testing.T) {
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(plugin, "skills", "rolecall")
	skill := readAdviceTestFile(t, filepath.Join(skillDir, "SKILL.md"))
	if !strings.Contains(skill, "(references/career-advice.md)") {
		t.Fatal("the Rolecall skill does not route career advice")
	}
	guide := readAdviceTestFile(t, filepath.Join(skillDir, "references", "career-advice.md"))

	workspace := filepath.Join(t.TempDir(), "ws")
	// The full fixture also contains intentionally unsupported legacy metadata.
	const fixture = "../../../fixtures/workspace"
	for _, dir := range []string{"profile", "jobs/SWE/lead-contract"} {
		if err := os.CopyFS(filepath.Join(workspace, dir), os.DirFS(filepath.Join(fixture, dir))); err != nil {
			t.Fatal(err)
		}
	}
	settings := readAdviceTestFile(t, filepath.Join(fixture, "workspace.json"))
	if err := os.WriteFile(filepath.Join(workspace, "workspace.json"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	const adText = "Build Go command-line tools. Production Kubernetes operation is essential.\n"
	adFile := filepath.Join(workspace, "jobs", "SWE", "lead-contract", "jd.md")
	if err := os.WriteFile(adFile, []byte(adText), 0600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(buildRolecall(t), "mcp", "--dir", workspace)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir(), "ROLECALL_PLUGIN="+plugin)
	ctx := t.Context()
	session, err := sdk.NewClient(&sdk.Implementation{Name: "career-advice-test", Version: "0"}, nil).
		Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	profile, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: "rolecall://profile"})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Contents) != 1 || !strings.Contains(profile.Contents[0].Text, "Tide Tables") ||
		!strings.Contains(profile.Contents[0].Text, "Go, open source") {
		t.Fatalf("expected the Profile to supply the Go CLI evidence: %+v", profile.Contents)
	}
	call := func(name string, args map[string]any, out any) {
		t.Helper()
		result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError {
			t.Fatalf("%s: result %v, error %v", name, result, err)
		}
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	var listed struct {
		Applications []struct{ ID, Title string }
	}
	call("list_applications", map[string]any{"query": "Quokka Energy"}, &listed)
	if len(listed.Applications) != 1 || listed.Applications[0].Title != "Data Engineer" {
		t.Fatalf("expected the saved Data Engineer ad: %+v", listed)
	}
	id := listed.Applications[0].ID
	var details struct {
		Meta struct {
			Company        string
			JDCompleteness string `json:"jd_completeness"`
		}
	}
	call("get_application", map[string]any{"id": id}, &details)
	if details.Meta.Company != "Quokka Energy" || details.Meta.JDCompleteness != "full" {
		t.Fatalf("expected a full ad: %+v", details)
	}
	var ad struct{ Text string }
	call("read_application_file", map[string]any{"id": id, "file": "jd"}, &ad)
	if ad.Text != adText {
		t.Fatalf("expected the saved ad text, got %q", ad.Text)
	}

	// The worked scenario is a reviewable example, not a model invocation.
	for _, want := range []string{
		"Quokka Energy", "Data Engineer", "Tide Tables", "production Kubernetes",
		"not evidenced", "one saved ad", "read-only",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("career advice guide is missing %q from the synthetic scenario or its guardrails", want)
		}
	}
}

func readAdviceTestFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
