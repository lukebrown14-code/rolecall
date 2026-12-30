package mcp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestRecordFeedback(t *testing.T) {
	s := fixtureStore(t)
	session := connect(t, mcp.Tools(s, defaultDays, mcp.WithVersion("1.2.3")))
	path := filepath.Join(s.Root(), store.FeedbackFile)

	for _, note := range []string{"The submit step\nis unclear", "See https://example.test/a?q=secret"} {
		if result := callTool(t, session, "record_feedback", map[string]any{"note": note}); result.IsError {
			t.Fatalf("record_feedback(%q) failed: %v", note, result.Content)
		}
	}
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	if len(lines) != 2 ||
		!strings.HasSuffix(lines[0], " · 1.2.3 · The submit step is unclear") ||
		!strings.HasSuffix(lines[1], " · See https://example.test") {
		t.Errorf("feedback file = %q", text)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		if info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", info.Mode().Perm())
		}
	})

	for _, note := range []string{" ", strings.Repeat("x", store.FeedbackNoteLimit+1)} {
		if got := failureOf(t, callTool(t, session, "record_feedback", map[string]any{"note": note})); got.Code != mcp.Refused {
			t.Errorf("code = %v, want refused", got.Code)
		}
	}
	if err := os.Truncate(path, 256<<10); err != nil {
		t.Fatal(err)
	}
	if got := failureOf(t, callTool(t, session, "record_feedback", map[string]any{"note": "more"})); got.Code != mcp.Refused {
		t.Errorf("full file: code = %v, want refused", got.Code)
	}
}
