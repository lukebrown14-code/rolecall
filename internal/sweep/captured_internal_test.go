package sweep

import (
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestSiftReportsOneCopyOfTheSameAdText(t *testing.T) {
	root := t.TempDir()
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ad := strings.Repeat("Design and maintain the payment platform. ", 6)
	jobs := []Candidate{
		{Company: "Acme", Title: "Software Engineer", URL: "https://jobs.example.test/ad/1", Content: ad},
		{Company: "Example Board", Title: "Backend Engineer", URL: "https://board.example.test/ad/2", Content: strings.ToUpper(ad)},
	}
	view, err := viewOf(s)
	if err != nil {
		t.Fatal(err)
	}
	out := Result{Tracks: []string{"SWE"}}
	if err := sift(&out, jobs, view, nil, s.DuplicateCheck(), nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(out.ToAssess) != 1 || out.ToAssess[0].URL != jobs[0].URL {
		t.Errorf("offered %+v, want only the first copy", out.ToAssess)
	}
}
