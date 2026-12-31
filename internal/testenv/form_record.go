package testenv

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// ReviewedForm is the revision of the form record of the Application in folder, for an
// approval to name. It first saves a short finished one when there is none.
func ReviewedForm(t testing.TB, s *store.Store, folder string) int64 {
	t.Helper()
	if r, err := s.FormRecord(folder); err == nil {
		return r.Revision
	}
	// Attach what is prepared, as a client that filled the form would have.
	var files []string
	entries, err := filepath.Glob(filepath.Join(folder, ".submission-*", "out", "*.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range entries {
		document := store.AttachedResume
		if name := strings.ToLower(filepath.Base(path)); strings.Contains(name, "cover") {
			document = store.AttachedCoverLetter
		}
		files = append(files, document)
	}
	safe := false
	r, err := s.SaveFormRecord(folder, store.FormContent{URL: "https://jobs.example.test/apply",
		Questions: []store.FormQuestion{{Question: "Notice period", Answer: "Two weeks", Sensitive: &safe}}}, files, 0)
	if err != nil {
		t.Fatal(err)
	}
	return r.Revision
}
