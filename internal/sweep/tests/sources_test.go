package sweep_test

// The Source plan and the registry, as plugin/tests/test_sweep.py tested them: which
// Sources a Sweep fetches, which are searched by hand, and what a bad entry does.

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestListSourcesPlansTheEnabledAPISources(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[
		{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["acme"]},
		{"name":"Old board","type":"api","platform":"lever","targets":["gone"],"enabled":false},
		{"name":"LinkedIn","type":"browser","url":"https://www.linkedin.example/jobs","access":"login wall"}]}`)

	listing, err := sweep.ListSources(s)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, src := range listing.Sources {
		got = append(got, fmt.Sprintf("%s:%s:%t", src.Name, src.Type, src.Fetched))
	}
	want := []string{"greenhouse:api:true", "Old board:api:false", "LinkedIn:browser:false"}
	if !slices.Equal(got, want) {
		t.Errorf("sources = %q, want %q", got, want)
	}
}

func TestListSourcesExtendsDefaultsFromTheCatalogue(t *testing.T) {
	t.Parallel()
	s, _ := catalogueWorkspace(t, `{"tracks":["SWE"]}`, `{"version":1,"roles":[
		{"id":"backend","category":"Engineering","track":"SWE","priority":"primary",
		 "titles":["Software Engineer"],"search_terms":["software engineer"],
		 "evidence":"e","gaps":"g"}],"additional_sources":{"greenhouse":["smartsheet","cultureamp"]}}`)

	listing, err := sweep.ListSources(s)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(listing.Sources, func(src sweep.ListedSource) bool { return src.Name == "greenhouse" })
	if i < 0 {
		t.Fatalf("no greenhouse Source: %+v", listing.Sources)
	}
	targets := listing.Sources[i].Targets
	seen := 0
	for _, target := range targets {
		if target == "cultureamp" {
			seen++
		}
	}
	if !slices.Contains(targets, "smartsheet") || seen != 1 {
		t.Errorf("greenhouse targets = %q", targets)
	}
}

func TestListSourcesHonoursTheLegacyObjectForm(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspace(t, `{"sources":{"lever":["made-up-co"]}}`)
	listing, err := sweep.ListSources(s)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(listing.Sources, func(src sweep.ListedSource) bool { return src.Name == "lever" })
	if i < 0 || !listing.Sources[i].Fetched || !slices.Equal(listing.Sources[i].Targets, []string{"made-up-co"}) {
		t.Errorf("sources = %+v", listing.Sources)
	}
}

func TestListSourcesTreatsANullRegistryFieldAsUnset(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"last_swept", "search_url", "access", "enabled", "rules", "url"} {
		s, _ := openWorkspace(t, `{"sources":[{"name":"jora","type":"manual","`+key+`":null}]}`)
		listing, err := sweep.ListSources(s)
		if err != nil {
			t.Errorf("%s: %v", key, err)
			continue
		}
		if len(listing.Sources) != 1 || listing.Sources[0].Name != "jora" {
			t.Errorf("%s: sources = %+v", key, listing.Sources)
		}
	}
}

func TestListSourcesNamesAnUnknownField(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspace(t, `{"sources":[{"name":"Jobs","type":"browser","acess":"403"}]}`)
	listing, err := sweep.ListSources(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Warnings) != 1 || !strings.Contains(listing.Warnings[0], "acess (Jobs)") {
		t.Errorf("warnings = %q", listing.Warnings)
	}
}

func TestListSourcesRefusesABadRegistryEntry(t *testing.T) {
	t.Parallel()
	for name, sources := range map[string]string{
		"type":     `[{"name":"x","type":"rss"}]`,
		"platform": `[{"name":"x","type":"api","platform":"nope","targets":[]}]`,
		"twice":    `[{"name":"x","type":"manual"},{"name":"X","type":"manual"}]`,
		"access":   `[{"name":"x","type":"manual","access":"blocked"}]`,
	} {
		// The import checks the registry, so a bad entry may stop the Workspace from opening.
		s, _, err := tryWorkspace(t, `{"sources":`+sources+`}`, nil)
		if err == nil {
			_, err = sweep.ListSources(s)
			_ = s.Close()
		}
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The Workspaces the repository ships read with no unknown Source field.
func TestShippedWorkspacesHaveNoUnknownSourceFields(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"../../../fixtures/workspace", "../../../examples/workspace"} {
		// A copy, since opening a Workspace imports it in place.
		root := t.TempDir()
		if err := testenv.PrepareSQLiteFixture(root, dir); err != nil {
			t.Fatal(err)
		}
		s, err := store.OpenWorkspace(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		listing, err := sweep.ListSources(s)
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			continue
		}
		if len(listing.Warnings) != 0 {
			t.Errorf("%s: warnings = %q", dir, listing.Warnings)
		}
	}
}
