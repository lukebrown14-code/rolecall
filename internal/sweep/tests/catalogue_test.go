package sweep_test

// The role catalogue (jobs/roles.json): how a title matches a Track, and what a bad
// catalogue does. These are the cases of plugin/tests/test_sweep.py's catalogue tests,
// through a whole run.

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// leverBoard is a Workspace with one lever board, so a run fetches one recorded page.
const leverBoard = `{"tracks":["SWE","Analyst"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// catalogueWorkspace is openWorkspace with an optional jobs/roles.json.
func catalogueWorkspace(t *testing.T, settings, catalogue string) (*store.Store, string) {
	t.Helper()
	files := map[string]string{}
	if catalogue != "" {
		files["jobs/roles.json"] = catalogue
	}
	return openWorkspaceWith(t, settings, files)
}

// serveLever answers every fetch with one lever posting per title.
func serveLever(titles ...string) sweep.Fetcher {
	var jobs []string
	for i, title := range titles {
		jobs = append(jobs, fmt.Sprintf(`{"text":%q,"hostedUrl":"https://jobs.example.test/%d"}`, title, i))
	}
	return serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, "["+strings.Join(jobs, ",")+"]"), nil
	})
}

func titlesOf(roles []sweep.Role) []string {
	var out []string
	for _, role := range roles {
		out = append(out, role.Title)
	}
	return out
}

func roleNamed(roles []sweep.Role, title string) *sweep.Role {
	for i := range roles {
		if roles[i].Title == title {
			return &roles[i]
		}
	}
	return nil
}

func TestRunMatchesTitlesThroughTheCatalogue(t *testing.T) {
	t.Parallel()
	s, _ := catalogueWorkspace(t, leverBoard, `{"version":1,"roles":[
		{"id":"implementation","category":"Consulting","track":"Analyst","priority":"primary",
		 "titles":["Implementation Consultant"],"search_terms":["implementation consultant","sdet"],
		 "evidence":"e","gaps":"g"}]}`)
	web := serveLever("Senior Implementation-Consultant", "SDET", "SDETastic", "Software Engineer")

	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	kept := titlesOf(result.ToAssess)
	if len(kept) != 2 || !slices.Contains(kept, "Senior Implementation-Consultant") || !slices.Contains(kept, "SDET") {
		t.Fatalf("kept %q", kept)
	}
	first := roleNamed(result.ToAssess, "Senior Implementation-Consultant")
	if first == nil || !slices.Equal(first.Tracks, []string{"Analyst"}) || len(first.Matches) != 1 ||
		first.Matches[0].ID != "implementation" || first.Matches[0].Term != "implementation consultant" ||
		first.Matches[0].Priority != "primary" || first.Matches[0].Track != "Analyst" {
		t.Errorf("first = %+v", first)
	}
}

func TestRunWithoutACatalogueUsesBuiltInTitles(t *testing.T) {
	t.Parallel()
	s, _ := catalogueWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`, "")
	web := serveLever("Senior Software Engineer", "Chef")

	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if kept := titlesOf(result.ToAssess); !slices.Equal(kept, []string{"Senior Software Engineer"}) ||
		!slices.Equal(result.ToAssess[0].Tracks, []string{"SWE"}) {
		t.Errorf("kept %q", kept)
	}
}

func TestRunMatchesAWorkspaceDefinedTrack(t *testing.T) {
	t.Parallel()
	s, _ := catalogueWorkspace(t, `{"tracks":["Consulting"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`,
		`{"version":1,"roles":[
		{"id":"implementation","category":"Consulting","track":"Consulting","priority":"primary",
		 "titles":["Implementation Consultant"],"search_terms":["implementation consultant"],
		 "evidence":"e","gaps":"g"}]}`)
	web := serveLever("Implementation Consultant")

	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ToAssess) != 1 || !slices.Equal(result.ToAssess[0].Tracks, []string{"Consulting"}) {
		t.Errorf("kept %+v", result.ToAssess)
	}
}

func TestRunRefusesABadCatalogue(t *testing.T) {
	t.Parallel()
	role := `{"id":"implementation","category":"Consulting","track":"Analyst","priority":"primary",
		"titles":["Implementation Consultant"],"search_terms":["implementation consultant"],
		"evidence":"e","gaps":"g"}`
	for name, catalogue := range map[string]string{
		"not JSON":           `{broken`,
		"version":            `{"version":2,"roles":[` + role + `]}`,
		"empty roles":        `{"version":1,"roles":[]}`,
		"search_terms":       `{"version":1,"roles":[{"id":"x","category":"c","track":"Analyst","priority":"primary","titles":["t"],"search_terms":"consultant","evidence":"e","gaps":"g"}]}`,
		"unknown track":      `{"version":1,"roles":[{"id":"x","category":"c","track":"Unknown","priority":"primary","titles":["t"],"search_terms":["t"],"evidence":"e","gaps":"g"}]}`,
		"duplicate id":       `{"version":1,"roles":[` + role + `,` + role + `]}`,
		"additional_sources": `{"version":1,"roles":[` + role + `],"additional_sources":{"unsupported":["board"]}}`,
	} {
		// The import checks the catalogue too, so a bad one may stop the Workspace from opening.
		s, _, err := tryWorkspace(t, leverBoard, map[string]string{"jobs/roles.json": catalogue})
		if err == nil {
			web := serveLever() // nothing may be fetched
			_, err = web.Run(t.Context(), s, sweep.Request{})
			_ = s.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "roles.json") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
