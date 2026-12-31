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
	t.Parallel()
	s, err := store.OpenWorkspace(formAnswersRoot(t, "identity: {legal_first: \xff\xfe}\n"))
	if err == nil {
		_ = s.Close()
	}
	t.Cleanup(func() { _ = s.Close() })

	if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), "profile/form-answers.yml: ") {
		t.Errorf("err = %v, want one naming the path", err)
	}
}

func TestAByteOrderMarkIsNotPartOfTheFirstKey(t *testing.T) {
	t.Parallel()
	s := openWorkspace(t, formAnswersRoot(t, "\ufeffschema: 1\nidentity: {legal_first: Alex}\n"))

	got, err := s.FormAnswers()

	if err != nil || len(got.Warnings) != 0 || got.Answers["identity"].(map[string]any)["legal_first"] != "Alex" {
		t.Errorf("got %v, %v, want Alex and no problem", got, err)
	}
}

func TestAMissingFormAnswersFileIsNotExist(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)

	if _, err := s.FormAnswers(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want os.ErrNotExist", err)
	}
}

func TestFormAnswersRefusesALinkOutsideTheWorkspace(t *testing.T) {
	t.Parallel()
	root := formAnswersRoot(t, "")
	outside := filepath.Join(t.TempDir(), "theirs.yml")
	if err := os.WriteFile(outside, []byte("schema: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "profile", "form-answers.yml")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("cannot make a symlink here:", err)
	}

	s, err := store.OpenWorkspace(root)
	if err == nil {
		_ = s.Close()
	}
	t.Cleanup(func() { _ = s.Close() })
	if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), "profile/form-answers.yml") {
		t.Errorf("err = %v, want the open to refuse the link, naming the file", err)
	}
}
