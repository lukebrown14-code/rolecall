package screens

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPromptsForApplicationKeepsHostileIDAsOneJSONString(t *testing.T) {
	id := "SWE/role`\"line\nbreak"
	prompts := promptsForApplication(id)
	if len(prompts) != len(handoffTasks) {
		t.Fatalf("got %d prompts, want %d", len(prompts), len(handoffTasks))
	}
	for _, prompt := range prompts {
		if strings.ContainsAny(prompt.Text, "\r\n") {
			t.Fatalf("prompt spans multiple lines: %q", prompt.Text)
		}
		const marker = " for Application "
		_, encoded, ok := strings.Cut(prompt.Text, marker)
		if !ok {
			t.Fatalf("prompt has no Application ID: %q", prompt.Text)
		}
		var got string
		if err := json.Unmarshal([]byte(strings.TrimSuffix(encoded, ".")), &got); err != nil || got != id {
			t.Fatalf("prompt ID decoded to %q, err %v; want %q", got, err, id)
		}
	}
}

func TestCopyPromptKeepsAReadableTrackName(t *testing.T) {
	if got, want := quotedID("R&D <new>/acme"), `"R&D <new>/acme"`; got != want {
		t.Errorf("quotedID = %s, want %s", got, want)
	}
}
