package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestAFormAnswersFileThatIsNotUTF8IsRefusedNamingThePath(t *testing.T) {
	s := fixtureProfileStore(t)
	writeFormAnswers(t, s, "identity: {legal_first: \xff\xfe}\n")

	_, err := s.FormAnswers()

	var bad *store.FormAnswersError
	if !errors.As(err, &bad) || bad.Line != 0 || !strings.HasPrefix(err.Error(), "profile/form-answers.yml: ") {
		t.Errorf("err = %v, want one naming the path", err)
	}
}

func TestAByteOrderMarkIsNotPartOfTheFirstKey(t *testing.T) {
	s := fixtureProfileStore(t)
	writeFormAnswers(t, s, "\ufeffschema: 1\nidentity: {legal_first: Alex}\n")

	got, err := s.FormAnswers()

	if err != nil || len(got.Warnings) != 0 || got.Answers["identity"].(map[string]any)["legal_first"] != "Alex" {
		t.Errorf("got %v, %v, want Alex and no problem", got, err)
	}
}

func TestAMissingFormAnswersFileIsNotExist(t *testing.T) {
	s := fixtureProfileStore(t)

	if _, err := s.FormAnswers(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want os.ErrNotExist", err)
	}
}

func TestFormAnswersRefusesALinkOutsideTheWorkspace(t *testing.T) {
	s := fixtureProfileStore(t)
	outside := filepath.Join(t.TempDir(), "theirs.yml")
	if err := os.WriteFile(outside, []byte("schema: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.Root(), "profile", "form-answers.yml")); err != nil {
		t.Skip("cannot make a symlink here:", err)
	}

	if _, err := s.FormAnswers(); !errors.Is(err, store.ErrOutsideWorkspace) {
		t.Errorf("err = %v, want ErrOutsideWorkspace", err)
	}
}
