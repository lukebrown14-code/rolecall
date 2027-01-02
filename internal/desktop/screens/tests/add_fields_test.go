package screens_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The Desktop app's Add shows Location, Work arrangement and Cover letter requirement, as the design's
// Add does (DESIGN.md; SCHEMA.md → Who may change what, Desktop app).

// addMetaOf is the meta.yml of the one Application an Add made.
func addMetaOf(t *testing.T, root string) string {
	t.Helper()
	apps := createdApps(t, root)
	if len(apps) != 1 {
		t.Fatalf("created %d Applications, want 1", len(apps))
	}
	meta, err := another(t, root).ReadText(apps[0].Folder, "meta.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(meta)
}

func TestAddShowsLocationWorkArrangementAndCoverLetter(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	_, page := addDialog(t, r, cookie)
	for _, want := range []string{
		`<label for="add-location">Location</label>`, `name="location"`,
		`<label for="add-work_arrangement">Work arrangement</label>`, `name="work_arrangement"`,
		`<option value="" selected>not recorded</option>`, `<option value="on-site">On-site</option>`,
		`<option value="hybrid">Hybrid</option>`, `<option value="remote">Remote</option>`,
		`<option value="omitted" selected>Omitted (Resume only)</option>`, `<option value="required">Required by employer</option>`, `<option value="requested">Requested by Owner</option>`, `<option value="unclear">Unclear</option>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the Add dialog lacks %q", want)
		}
	}
	// Most Leads need none of these, so they wait behind "More details", closed.
	at := strings.Index(page, `<details class="dialog-more fold-line" id="add-more">`)
	if at < 0 {
		t.Fatal("the Add dialog has no closed More details")
	}
	before, more := page[:at], page[at:]
	for _, name := range []string{`name="location"`, `name="work_arrangement"`, `name="fit"`, `name="cover_letter_requirement"`, `name="jd"`} {
		if !strings.Contains(more, name) || strings.Contains(before, name) {
			t.Errorf("%s is not under More details", name)
		}
	}
	for _, name := range []string{`name="line"`, `name="company"`, `name="title"`, `name="closes"`, `name="track"`} {
		if !strings.Contains(before, name) {
			t.Errorf("%s is not in sight when the dialog opens", name)
		}
	}
}

func TestAddWritesLocationWorkArrangementAndCoverLetter(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("location", "  Melbourne, VIC ")
	form.Set("work_arrangement", "hybrid")
	form.Set("cover_letter_requirement", "required")
	answer := body(t, addPost(r, cookie, token, "/leads/add", form))
	if !strings.Contains(answer, "Added Lead · Cloud Engineer") || strings.Contains(answer, "could not be saved") {
		t.Errorf("answer = %q", answer)
	}
	meta := addMetaOf(t, root)
	for _, want := range []string{`location: "Melbourne, VIC"`, `work_arrangement: "hybrid"`, `cover_letter_requirement: "required"`, `title: "Cloud Engineer"`} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
}

func TestAddLeavesTheNewKeysOutWhenTheyAreEmpty(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("location", "")
	form.Set("work_arrangement", "")
	body(t, addPost(r, cookie, token, "/leads/add", form))
	meta := addMetaOf(t, root)
	if !strings.Contains(meta, `cover_letter_requirement: "omitted"`) {
		t.Fatalf("default requirement missing:\n%s", meta)
	}
	for _, key := range []string{"location:", "work_arrangement:"} {
		if strings.Contains(meta, key) {
			t.Errorf("an empty %s wrote a key:\n%s", key, meta)
		}
	}
}

func TestAddRefusesAWorkArrangementItDoesNotOffer(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("location", "Brisbane")
	form.Set("work_arrangement", "office")
	form.Set("cover_letter_requirement", "required")
	page := body(t, addPost(r, cookie, token, "/leads/add", form))
	if got := fieldError(page, "work_arrangement"); !strings.Contains(got, "Work arrangement is not one of the choices") {
		t.Errorf("error = %q", got)
	}
	if !strings.Contains(page, `id="add-work_arrangement"`) || !strings.Contains(page, `aria-invalid="true"`) {
		t.Errorf("the field is not marked: %q", page)
	}
	// Everything else typed comes back, so nothing is retyped.
	for _, want := range []string{`value="Brisbane"`, `value="Cloud Engineer"`, `<option value="required" selected>Required by employer</option>`} {
		if !strings.Contains(page, want) {
			t.Errorf("the refused form lost %q", want)
		}
	}
	if apps := createdApps(t, root); len(apps) != 0 {
		t.Errorf("a refused form created %d Applications", len(apps))
	}
}

func TestAddKeepsTheNewFieldsAcrossAFetchAndMarksThemAsADraft(t *testing.T) {
	t.Parallel()
	fetch := addStubFetch(func(req *http.Request) (*http.Response, error) {
		return stubPage(req, http.StatusOK, "text/html", adPage("Fetched Role", "Fetched Co", longAd, "")), nil
	})
	r, cookie, _ := addServer(t, addWS, fetch)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := url.Values{"url": {"https://example.test/jobs/9"}, "title": {""}, "company": {""}, "track": {"SWE"},
		"closes": {""}, "fit": {""}, "jd": {""}, "nonce": {nonce},
		"location": {"Perth"}, "work_arrangement": {"remote"}, "cover_letter_requirement": {"required"}}
	page := body(t, addPost(r, cookie, token, "/leads/add/fetch", form))
	for _, want := range []string{`value="Perth"`, `<option value="remote" selected>Remote</option>`, `<option value="required" selected>Required by employer</option>`, "data-draft"} {
		if !strings.Contains(page, want) {
			t.Errorf("the fetch redraw lost %q", want)
		}
	}
	// A changed requirement alone is a draft: Escape must ask before it is lost.
	only := url.Values{"url": {""}, "title": {""}, "company": {""}, "track": {"SWE"}, "closes": {""}, "fit": {""}, "jd": {""},
		"nonce": {nonce}, "cover_letter_requirement": {"required"}}
	if page := body(t, addPost(r, cookie, token, "/leads/add/fetch", only)); !strings.Contains(page, "data-draft") {
		t.Errorf("a changed Cover letter requirement is not a draft: %q", page)
	}
}

func TestAddWithTheDefaultRequirementIsNotADraftAndStaysAccepted(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := url.Values{"url": {""}, "title": {""}, "company": {""}, "track": {"SWE"}, "closes": {""}, "fit": {""}, "jd": {""},
		"nonce": {nonce}, "location": {""}, "work_arrangement": {""}}
	page := body(t, addPost(r, cookie, token, "/leads/add/fetch", form))
	if strings.Contains(page, "data-draft") || !strings.Contains(page, `<option value="omitted" selected>Omitted (Resume only)</option>`) {
		t.Errorf("an untouched form reads as typed: %q", page)
	}
}
