package store_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// schemaExample is the form-answers.yml example in SCHEMA.md, so the example and the
// reader cannot drift apart.
func schemaExample(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../docs/reference/SCHEMA.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(b), "### `form-answers.yml`")
	if !ok {
		t.Fatal("SCHEMA.md has no form-answers.yml section")
	}
	m := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindStringSubmatch(section)
	if m == nil {
		t.Fatal("the form-answers.yml section has no example")
	}
	return m[1]
}

func writeFormAnswers(t *testing.T, s *store.Store, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.Root(), "profile", "form-answers.yml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func parseAnswers(t *testing.T, text string) store.FormAnswers {
	t.Helper()
	got, err := store.ParseFormAnswers(text)
	if err != nil {
		t.Fatalf("ParseFormAnswers(%q): %v", text, err)
	}
	return got
}

func TestTheSchemaExampleReadsWhole(t *testing.T) {
	got := parseAnswers(t, schemaExample(t))

	if len(got.Warnings) != 0 {
		t.Errorf("warnings = %v", got.Warnings)
	}
	var keys []string
	for k := range got.Answers {
		keys = append(keys, k)
	}
	want := []string{"schema", "flexible_work", "unknown_policy", "identity", "address", "phone", "links", "work_rights", "declarations", "consents"}
	if len(keys) != len(want) {
		t.Errorf("answers = %v, want the keys %v", got.Answers, want)
	}
	for _, k := range want {
		if _, ok := got.Answers[k]; !ok {
			t.Errorf("answers lack %s", k)
		}
	}
	if got.Answers["address"].(map[string]any)["postcode"] != "4000" {
		t.Errorf("address = %v", got.Answers["address"])
	}
	if got.Answers["phone"].(map[string]any)["compact"] != "+61400000000" {
		t.Errorf("phone = %v", got.Answers["phone"])
	}
	if got.Answers["work_rights"].(map[string]any)["needs_sponsorship"] != true {
		t.Errorf("needs_sponsorship = %#v, want the bool true", got.Answers["work_rights"])
	}
	if want := map[string]any{"default": "No", "background_check_consent": "Yes"}; !reflect.DeepEqual(got.Answers["declarations"], want) {
		t.Errorf("declarations = %v", got.Answers["declarations"])
	}
}

func TestBlankAnswersAndCommentsAreUnknown(t *testing.T) {
	got := parseAnswers(t, "# mine\n\nidentity:\n  title:\n  legal_first: Alex  # as on the passport\n"+
		"address: {city: \"\", state: QLD}\ndiversity:\nflexible_work:\n")

	want := map[string]any{
		"schema":         1,
		"unknown_policy": "ask",
		"identity":       map[string]any{"legal_first": "Alex"},
		"address":        map[string]any{"state": "QLD"},
	}
	if len(got.Warnings) != 0 || !reflect.DeepEqual(got.Answers, want) {
		t.Errorf("got %v, warnings %v; want %v and none", got.Answers, got.Warnings, want)
	}
}

func TestAnUnknownKeyIsWarnedAboutNamingItsLineAndLeftOut(t *testing.T) {
	got := parseAnswers(t, "identity: {legal_frist: Alex}\nhobbies:\n  first: chess\nnickname: Al\n"+
		"diversity: {veteran: \"No\"}\n")

	want := []store.FormAnswersWarning{
		{Line: 1, Message: "unknown key identity.legal_frist ignored"},
		{Line: 3, Message: "unknown key hobbies.first ignored"},
		{Line: 4, Message: "unknown key nickname ignored"},
	}
	if !reflect.DeepEqual(got.Warnings, want) {
		t.Errorf("warnings = %v, want %v", got.Warnings, want)
	}
	wantAnswers := map[string]any{"schema": 1, "unknown_policy": "ask", "diversity": map[string]any{"veteran": "No"}}
	if !reflect.DeepEqual(got.Answers, wantAnswers) {
		t.Errorf("answers = %v, want %v", got.Answers, wantAnswers)
	}
}

func TestNeedsSponsorshipBecomesABoolean(t *testing.T) {
	for text, want := range map[string]bool{
		"work_rights: {needs_sponsorship: true}\n":      true,
		"work_rights:\n  needs_sponsorship: false\n":    false,
		"work_rights: {needs_sponsorship: \"false\"}\n": false,
	} {
		got := parseAnswers(t, text).Answers["work_rights"].(map[string]any)["needs_sponsorship"]
		if got != want {
			t.Errorf("%q: needs_sponsorship = %#v, want %v", text, got, want)
		}
	}
}

func TestConsentsTakeAcceptOrDecline(t *testing.T) {
	got := parseAnswers(t, "consents: {privacy_statement: accept, marketing_opt_ins: decline}\n")
	if want := map[string]any{"privacy_statement": "accept", "marketing_opt_ins": "decline"}; !reflect.DeepEqual(got.Answers["consents"], want) {
		t.Errorf("consents = %v", got.Answers["consents"])
	}
}

func TestABrokenLineFailsNamingItButNotTheAnswer(t *testing.T) {
	for _, c := range []struct {
		text string
		line int
	}{
		{"schema: 2\n", 1},
		{"unknown_policy: guess\n", 1},
		{"consents: {privacy_statement: yes}\n", 1},
		{"consents:\n  marketing_opt_ins: Accept\n", 2},
		{"work_rights:\n  needs_sponsorship: maybe\n", 2},
		{"identity: Alex\n", 1},
		{"  title: Mx\n", 1},
		{"identity:\n    title: Mx\n", 2},
		{"identity:\n  title: Mx\n  title: Dr\n", 3},
		{"phone: {display: '+61 400 000 000'}\n", 1},
		{"address:\n  street: {number: 1}\n", 2},
		{"links: {linkedin: x,\n", 1},
	} {
		t.Run(fmt.Sprintf("%q", c.text), func(t *testing.T) {
			s := fixtureProfileStore(t)
			writeFormAnswers(t, s, c.text)

			got, err := s.FormAnswers()

			var bad *store.FormAnswersError
			if !errors.As(err, &bad) || bad.Line != c.line {
				t.Fatalf("err = %v, want a *FormAnswersError at line %d", err, c.line)
			}
			if want := fmt.Sprintf("profile/form-answers.yml:%d: ", c.line); !strings.HasPrefix(err.Error(), want) {
				t.Errorf("err = %q, want it to start %q", err, want)
			}
			for _, secret := range []string{"400 000 000", "Alex", "maybe", "guess", "Accept", "Mx"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("err = %q quotes the file's text %q", err, secret)
				}
			}
			if got.Answers != nil {
				t.Errorf("answers = %v, want none from a file that cannot be read", got.Answers)
			}
		})
	}
}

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
