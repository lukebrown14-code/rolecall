package store_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// fixtureProfileStore copies the shared fixture Workspace so a test can rewrite
// or remove the Profile without touching the checked-in files.
func fixtureProfileStore(t *testing.T) *store.Store {
	t.Helper()
	root := testenv.ImportedFixture(t, "../../../fixtures/workspace")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// writeMasterProfile replaces the Profile's master-profile.md with text, as an Owner's save
// does, and removeMasterProfile takes it away: the Profile is in the database.
func writeMasterProfile(t *testing.T, s *store.Store, text string) {
	t.Helper()
	putMasterProfile(t, s, []byte(text))
}

// setProfileFile writes another Profile file (projects.md, ...) as an Owner's save does.
func setProfileFile(t *testing.T, s *store.Store, name, text string) {
	t.Helper()
	cur, err := s.ReadProfileFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteProfileFile(name, text, cur.Revision()); err != nil {
		t.Fatal(err)
	}
}

func removeMasterProfile(t *testing.T, s *store.Store) {
	t.Helper()
	putMasterProfile(t, s, nil)
}

func putMasterProfile(t *testing.T, s *store.Store, text []byte) {
	t.Helper()
	cur, err := s.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutMasterProfileBack(text, cur.Revision()); err != nil {
		t.Fatal(err)
	}
}

// profileWithContactRows writes a Profile whose Contact holds just these rows.
func profileWithContactRows(t *testing.T, rows ...string) store.Profile {
	t.Helper()
	s := fixtureProfileStore(t)
	text := "# Master Profile\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n"
	for _, row := range rows {
		text += row + "\n"
	}
	writeMasterProfile(t, s, text)
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestProfileContactMatchesSharedExpectations keeps the Go reader and
// contact.py parsing the fixture Profile the same way.
func TestProfileContactMatchesSharedExpectations(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	got, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../../fixtures/profile-contact.json")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	if err = json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Contact, want) {
		t.Fatalf("contact = %v, want %v", got.Contact, want)
	}
	if len(got.Missing) != 0 {
		t.Fatalf("missing = %v, want none", got.Missing)
	}
}

func TestProfileStripsContactMarkupAndNotes(t *testing.T) {
	t.Parallel()
	p := profileWithContactRows(t,
		"| Name | **Sam Rivers** |",
		"| Email | `sam.rivers@example.test` |",
		"| Location | *Remote, AU* |",
		"| Work rights | Australian citizen *(no sponsorship needed)* |",
	)
	want := map[string]string{
		"Name":        "Sam Rivers",
		"Email":       "sam.rivers@example.test",
		"Location":    "Remote, AU",
		"Work rights": "Australian citizen",
	}
	if !reflect.DeepEqual(p.Contact, want) {
		t.Fatalf("contact = %v, want %v", p.Contact, want)
	}
}

func TestProfileReportsMissingRequiredFieldsInOrder(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		rows []string
		want []string
	}{
		{"name", []string{"| Email | sam@example.test |"}, []string{"Name"}},
		{"email", []string{"| Name | Sam Rivers |"}, []string{"Email"}},
		{"both", []string{"| Phone | +61 400 000 000 |"}, []string{"Name", "Email"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := profileWithContactRows(t, tc.rows...)
			if !reflect.DeepEqual(p.Missing, tc.want) {
				t.Fatalf("missing = %v, want %v", p.Missing, tc.want)
			}
		})
	}
}

func TestProfileWithoutContactSectionHasNoFields(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	writeMasterProfile(t, s, "# Master Profile\n\n## Experience\n\n### Acme\n")
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Contact) != 0 || !reflect.DeepEqual(p.Missing, []string{"Name", "Email"}) {
		t.Fatalf("%+v", p)
	}
}

func TestProfileWithoutFileHasNoFields(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	removeMasterProfile(t, s)
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Contact) != 0 || !reflect.DeepEqual(p.Missing, []string{"Name", "Email"}) {
		t.Fatalf("%+v", p)
	}
}

// Sections are the `##` headings in file order; the `#` title is not one of them.
func TestProfileSectionsFollowHeadingsInFileOrder(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if !p.Exists {
		t.Fatal("fixture Profile reads as missing")
	}
	var got []string
	for _, section := range p.Sections {
		got = append(got, section.Heading)
	}
	want := []string{"Contact", "Headlines (approved per track)", "Experience", "Key Skills keyword pool", "Summary", "Facts that are NOT available"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("headings = %v, want %v", got, want)
	}
	experience := p.Sections[2].Body
	if !strings.HasPrefix(experience, "### Acme — Brisbane, AU") {
		t.Fatalf("Experience body = %q", experience)
	}
	if strings.HasSuffix(experience, "\n") || strings.HasPrefix(experience, "\n") {
		t.Fatalf("Experience body keeps surrounding blank lines: %q", experience)
	}
}

// Section counts follow the rules in order: `###` entries, then table rows, then
// bullets, then a one-paragraph comma list. Prose has no count.
func TestProfileSectionCountsFollowTheRules(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	writeMasterProfile(t, s, "# Title\n\n"+
		"## Entries\n\n### One\n\n### Two\n\n"+
		"## Rows\n\n| Track | Headline |\n| :-- | :-- |\n| SWE | Engineer |\n| Platform | Platform Engineer |\n\n"+
		"## Bullets\n\n- one\n* two\n+ three\n\n"+
		"## Items\n\nPython, Go, Docker\n\n"+
		"## Prose\n\nOne, two.\n\nAnother, three.\n\n"+
		"## Precedence\n\n### One\n\n| A | B |\n| :-- | :-- |\n| x | y |\n\n- a bullet\n")
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		count int
		kind  string
	}{
		"Entries":    {2, "entries"},
		"Rows":       {2, "rows"},
		"Bullets":    {3, "bullets"},
		"Items":      {3, "items"},
		"Prose":      {0, ""},
		"Precedence": {1, "entries"},
	}
	if len(p.Sections) != len(want) {
		t.Fatalf("sections = %+v, want %d", p.Sections, len(want))
	}
	for _, section := range p.Sections {
		got, ok := want[section.Heading]
		if !ok {
			t.Fatalf("unexpected section %q", section.Heading)
		}
		if section.Count != got.count || section.Kind != got.kind {
			t.Fatalf("%s count = %d %q, want %d %q", section.Heading, section.Count, section.Kind, got.count, got.kind)
		}
	}
}

// A single paragraph with commas is prose unless it reads as a bare list: sentence
// punctuation or a colon marks a sentence, however many commas it holds.
func TestProfileCommaListRejectsProse(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		body string
	}{
		{"sentence", "Works with startups, banks, and consultancies."},
		{"question", "Python, Go, or Rust?"},
		{"exclamation", "Python, Go, and Rust!"},
		{"semicolon", "Python, Go; Docker, SQL"},
		{"colon", "Stack: Python, Go, Docker"},
		{"one item", "Python"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := fixtureProfileStore(t)
			writeMasterProfile(t, s, "# Title\n\n## Summary\n\n"+tc.body+"\n")
			p, err := s.Profile()
			if err != nil {
				t.Fatal(err)
			}
			if got := p.Sections[0]; got.Count != 0 || got.Kind != "" {
				t.Fatalf("%q counted as %d %q, want prose", tc.body, got.Count, got.Kind)
			}
		})
	}
}

// The fixture's Key Skills is a bare comma list, so it still counts all eight.
func TestProfileFixtureKeySkillsCountsEveryItem(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	for _, section := range p.Sections {
		if section.Heading == "Key Skills keyword pool" {
			if section.Count != 8 || section.Kind != "items" {
				t.Fatalf("Key Skills = %d %q, want 8 items", section.Count, section.Kind)
			}
			return
		}
	}
	t.Fatal("fixture has no Key Skills section")
}

// A file with no `##` headings is one section holding the whole file.
func TestProfileWithoutHeadingsIsOneSection(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	writeMasterProfile(t, s, "Just prose.\n\nMore prose.\n")
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	want := []store.ProfileSection{{Heading: "Profile", Body: "Just prose.\n\nMore prose."}}
	if !reflect.DeepEqual(p.Sections, want) {
		t.Fatalf("sections = %+v, want %+v", p.Sections, want)
	}
}

// A missing Profile has no sections, and the Contact fields are still reported missing.
func TestProfileMissingFileHasNoSections(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	removeMasterProfile(t, s)
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if p.Exists || len(p.Sections) != 0 {
		t.Fatalf("%+v", p)
	}
}

// `###` is a subheading inside a section, not a section of its own.
func TestProfileSubheadingsAreNotSections(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	writeMasterProfile(t, s, "# Title\n\n## One\n\n### Nested\n\nbody\n\n## Two\n\nlast\n")
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	want := []store.ProfileSection{{Heading: "One", Body: "### Nested\n\nbody", Count: 1, Kind: "entries"}, {Heading: "Two", Body: "last"}}
	if !reflect.DeepEqual(p.Sections, want) {
		t.Fatalf("sections = %+v, want %+v", p.Sections, want)
	}
}

func TestProfileToleratesCRLFAndPipesInValues(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	writeMasterProfile(t, s, "## Contact\r\n\r\n| Field | Value |\r\n| :-- | :-- |\r\n"+
		"| Name | Sam Rivers |\r\n| Email | sam@example.test |\r\n| Note | one | two |\r\n")
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if p.Contact["Name"] != "Sam Rivers" || p.Contact["Note"] != "one | two" {
		t.Fatalf("contact = %v", p.Contact)
	}
}

// A new Workspace’s starter Profile has the Contact table and every expected
// section under its heading; the how-to comments are hints, not content, and filling the
// Contact later leaves them in place.
func TestStarterWorkspaceWritesAProfileSkeleton(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "ws")
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sections) != len(store.ProfileGuide)+1 || p.Sections[0].Heading != "Contact" {
		t.Fatalf("sections = %+v", p.Sections)
	}
	for i, g := range store.ProfileGuide {
		sec := p.Sections[i+1]
		if sec.Heading != g.Heading || sec.Body != "" || sec.Hint != g.How || sec.Count != 0 {
			t.Errorf("section %q = %+v", g.Heading, sec)
		}
	}
	if err := s.SetContact(map[string]string{"Name": "Alex Quinn", "Email": "alex@example.test"}); err != nil {
		t.Fatal(err)
	}
	doc, err := s.ReadMasterProfile()
	b := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| Name | Alex Quinn |", "## Summary", "<!-- " + store.ProfileGuide[3].How + " -->"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("profile lacks %q:\n%s", want, b)
		}
	}
	// A second init on the same folder never overwrites it.
	if err := store.InitializeStarterWorkspace(root); err == nil {
		t.Fatal("init over an existing Workspace should refuse")
	}
}

func TestProfileContactIgnoresHeadingsInsideExamples(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	example := "# Profile\n\n## Projects\n\n~~~\n## Contact\n| Name | Example |\n~~~\n\n"
	text := example + "## Contact\n\n| Name | Alex |\n| Email | alex@example.test |\n"
	writeMasterProfile(t, s, text)
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if p.Contact["Name"] != "Alex" || len(p.Sections) != 2 || !reflect.DeepEqual(p.Sections, store.ProfileSectionsOf(text)) {
		t.Fatalf("reader and editor disagree about sections or contacts: %+v", p)
	}
	if err := s.SetContact(map[string]string{"Name": "Sam"}); err != nil {
		t.Fatal(err)
	}
	got := readMasterProfile(t, s)
	fields, missing := store.ContactFields(got)
	if !strings.HasPrefix(got, example) || fields["Name"] != "Sam" || len(missing) != 0 {
		t.Fatalf("edit changed the example or lost contact fields: %q", got)
	}
}
