package web_test

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Desktop app's Add shows Location, Work arrangement and Resume only, as the design's
// Add does (DESIGN.md; SCHEMA.md → Who may change what, Desktop app).

// addMetaOf is the meta.yml of the one Application an Add made.
func addMetaOf(t *testing.T, root string) string {
	t.Helper()
	apps := createdApps(t, root)
	if len(apps) != 1 {
		t.Fatalf("created %d Applications, want 1", len(apps))
	}
	meta, err := os.ReadFile(filepath.Join(apps[0].Folder, "meta.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(meta)
}

func TestAddShowsLocationWorkArrangementAndResumeOnly(t *testing.T) {
	r, cookie, _ := addServer(t, addWS)
	_, page := addDialog(t, r, cookie)
	for _, want := range []string{
		`<label for="add-location">Location</label>`, `name="location"`,
		`<label for="add-work_arrangement">Work arrangement</label>`, `name="work_arrangement"`,
		`<option value="" selected>not recorded</option>`, `<option value="on-site">On-site</option>`,
		`<option value="hybrid">Hybrid</option>`, `<option value="remote">Remote</option>`,
		`<input type="checkbox" id="add-resume_only" name="resume_only" value="true">Resume only`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the Add dialog lacks %q", want)
		}
	}
	// The two sit in the Role fieldset, after the closing date, as the design draws them.
	role := page[strings.Index(page, "<legend>Role</legend>"):strings.Index(page, "</fieldset>")]
	order := []string{`name="track"`, `name="fit"`, `name="closes"`, `name="location"`, `name="work_arrangement"`}
	last := -1
	for _, name := range order {
		at := strings.Index(role, name)
		if at <= last {
			t.Errorf("%s is out of order in the Role fieldset", name)
		}
		last = at
	}
	if strings.Contains(role, `name="resume_only"`) {
		t.Errorf("Resume only is in the Role fieldset; the design puts it under the description")
	}
}

func TestAddWritesLocationWorkArrangementAndResumeOnly(t *testing.T) {
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("location", "  Melbourne, VIC ")
	form.Set("work_arrangement", "hybrid")
	form.Set("resume_only", "true")
	answer := body(t, addPost(r, cookie, token, "/leads/add", form))
	if !strings.Contains(answer, "Added Lead · Cloud Engineer") || strings.Contains(answer, "could not be saved") {
		t.Errorf("answer = %q", answer)
	}
	meta := addMetaOf(t, root)
	for _, want := range []string{`location: "Melbourne, VIC"`, `work_arrangement: "hybrid"`, `resume_only: "true"`, `title: "Cloud Engineer"`} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
}

func TestAddLeavesTheNewKeysOutWhenTheyAreEmpty(t *testing.T) {
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("location", "")
	form.Set("work_arrangement", "")
	body(t, addPost(r, cookie, token, "/leads/add", form)) // no resume_only: the box was not ticked
	meta := addMetaOf(t, root)
	for _, key := range []string{"location:", "work_arrangement:", "resume_only:"} {
		if strings.Contains(meta, key) {
			t.Errorf("an empty %s wrote a key:\n%s", key, meta)
		}
	}
}

func TestAddRefusesAWorkArrangementItDoesNotOffer(t *testing.T) {
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("location", "Brisbane")
	form.Set("work_arrangement", "office")
	form.Set("resume_only", "true")
	page := body(t, addPost(r, cookie, token, "/leads/add", form))
	if got := fieldError(page, "work_arrangement"); !strings.Contains(got, "Work arrangement is not one of the choices") {
		t.Errorf("error = %q", got)
	}
	if !strings.Contains(page, `id="add-work_arrangement"`) || !strings.Contains(page, `aria-invalid="true"`) {
		t.Errorf("the field is not marked: %q", page)
	}
	// Everything else typed comes back, so nothing is retyped.
	for _, want := range []string{`value="Brisbane"`, `value="Cloud Engineer"`, `name="resume_only" value="true" checked`} {
		if !strings.Contains(page, want) {
			t.Errorf("the refused form lost %q", want)
		}
	}
	if apps := createdApps(t, root); len(apps) != 0 {
		t.Errorf("a refused form created %d Applications", len(apps))
	}
}

func TestAddKeepsTheNewFieldsAcrossAFetchAndMarksThemAsADraft(t *testing.T) {
	addStubFetch(t, func(req *http.Request) (*http.Response, error) {
		return stubPage(req, http.StatusOK, "text/html", adPage("Fetched Role", "Fetched Co", longAd, "")), nil
	})
	r, cookie, _ := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := url.Values{"url": {"https://example.test/jobs/9"}, "title": {""}, "company": {""}, "track": {"SWE"},
		"closes": {""}, "fit": {""}, "jd": {""}, "nonce": {nonce},
		"location": {"Perth"}, "work_arrangement": {"remote"}, "resume_only": {"true"}}
	page := body(t, addPost(r, cookie, token, "/leads/add/fetch", form))
	for _, want := range []string{`value="Perth"`, `<option value="remote" selected>Remote</option>`, `name="resume_only" value="true" checked`, "data-draft"} {
		if !strings.Contains(page, want) {
			t.Errorf("the fetch redraw lost %q", want)
		}
	}
	// A ticked box alone is a draft: Escape must ask before it is lost.
	only := url.Values{"url": {""}, "title": {""}, "company": {""}, "track": {"SWE"}, "closes": {""}, "fit": {""}, "jd": {""},
		"nonce": {nonce}, "resume_only": {"true"}}
	if page := body(t, addPost(r, cookie, token, "/leads/add/fetch", only)); !strings.Contains(page, "data-draft") {
		t.Errorf("a ticked Resume only is not a draft: %q", page)
	}
}

func TestAddWithAnUntickedBoxIsNotADraftAndStaysAccepted(t *testing.T) {
	r, cookie, _ := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := url.Values{"url": {""}, "title": {""}, "company": {""}, "track": {"SWE"}, "closes": {""}, "fit": {""}, "jd": {""},
		"nonce": {nonce}, "location": {""}, "work_arrangement": {""}}
	page := body(t, addPost(r, cookie, token, "/leads/add/fetch", form))
	if strings.Contains(page, "data-draft") || regexp.MustCompile(`name="resume_only"[^>]*checked`).MatchString(page) {
		t.Errorf("an untouched form reads as typed: %q", page)
	}
}
