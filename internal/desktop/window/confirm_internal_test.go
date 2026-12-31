package window

import (
	"strings"
	"testing"
)

// The Owner sees every character of a long command, and can approve only at its end.
func TestEditorQuestionsShowTheWholeCommand(t *testing.T) {
	t.Parallel()
	for _, command := range []string{`"code"`, strings.Repeat("a", questionCharacters), `"code ` + strings.Repeat("x", 500) + ` --end"`} {
		questions, err := editorQuestions(command)
		if err != nil {
			t.Fatal(err)
		}
		var shown strings.Builder
		for i, q := range questions {
			last := i == len(questions)-1
			if (q.accept == "Approve") != last || strings.Contains(q.message, "Allow Rolecall to run") != last {
				t.Errorf("message %d of %d offers %q: %s", i+1, len(questions), q.accept, q.message)
			}
			for _, line := range strings.Split(q.detail, "\n") {
				if len(line) > lineCharacters {
					t.Errorf("line of %d characters: %q", len(line), line)
				}
				shown.WriteString(line)
			}
			if len(q.detail) > questionCharacters+questionCharacters/lineCharacters {
				t.Errorf("message %d shows %d characters", i+1, len(q.detail))
			}
		}
		if shown.String() != command {
			t.Errorf("shown %q\nwant  %q", shown.String(), command)
		}
	}
}

func TestEditorQuestionsRefuseUnquotedText(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"", "code\n--wait", "code \u202e", "code\x1b", "code\x7f"} {
		if _, err := editorQuestions(command); err == nil {
			t.Errorf("showed %q", command)
		}
	}
}
