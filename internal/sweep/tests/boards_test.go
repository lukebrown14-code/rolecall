// Package sweep_test holds the public-API tests for internal/sweep. Every fixture is
// inline and every fetch is a stub or an httptest server, so no test reaches the real
// network and no real job board is called. The payloads are the recorded responses the
// Plugin's Python tests use (plugin/tests/test_sweep.py).
package sweep_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

func getterReturning(body string) sweep.Getter {
	return func(string) (string, error) { return body, nil }
}

// repeatReader yields 'x' until it has written left bytes, so a test can serve a body
// larger than any cap without holding it in memory.
type repeatReader struct {
	left int64
}

func (r *repeatReader) Read(p []byte) (int, error) {
	if r.left <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.left {
		n = r.left
	}
	for i := int64(0); i < n; i++ {
		p[i] = 'x'
	}
	r.left -= n
	return int(n), nil
}

// A per-ad fetch keeps the ordinary page limit: a page just over 2 MB is cut there, not
// read up to the board cap.
func TestGetQuietReadsAnAdPageBounded(t *testing.T) {
	t.Parallel()
	const adBytes = 3_000_000 // just over MaxBytes, well under BoardMaxBytes
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.Copy(w, &repeatReader{left: adBytes})
	}))
	defer server.Close()
	web := openTestServer(server)
	body := web.GetQuiet(t.Context(), server.URL+"/ad", time.Minute)
	if int64(len(body)) != sweep.MaxBytes {
		t.Fatalf("read %d bytes, want it cut at the %d-byte ad limit", len(body), sweep.MaxBytes)
	}
}

// A board API feed over the 2 MB ad guard loads as valid JSON and yields postings, instead
// of being cut off and misread as bad JSON. It goes through GetBoard, so a feed of several
// MB is read in full and a posting comes back through the Sweep collector.
func TestGetBoardReadsALargeFeed(t *testing.T) {
	t.Parallel()
	var payload strings.Builder
	payload.WriteString(`{"jobs":[`)
	for i := 0; i < 3000; i++ {
		if i > 0 {
			payload.WriteByte(',')
		}
		fmt.Fprintf(&payload,
			`{"title":"Fictional Engineer %d","company_name":"Acme","location":{"name":"Brisbane"},"content":"%s"}`,
			i, strings.Repeat("x", 700))
	}
	payload.WriteString(`]}`)
	if int64(payload.Len()) <= sweep.MaxBytes {
		t.Fatalf("test payload is %d bytes; want over %d", payload.Len(), sweep.MaxBytes)
	}
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, payload.String()), nil
	})
	get := func(url string) (string, error) { return web.GetBoard(t.Context(), url, time.Minute) }
	jobs, err := sweep.FromGreenhouse("acme", get)
	var short *sweep.IncompleteError
	if !errors.As(err, &short) || short.Missing != 3000-sweep.MaxPostings {
		t.Fatalf("err = %v, want one naming the jobs past the cap", err)
	}
	if len(jobs) != sweep.MaxPostings {
		t.Fatalf("got %d jobs, want %d", len(jobs), sweep.MaxPostings)
	}
	if jobs[0].Title != "Fictional Engineer 0" {
		t.Fatalf("title = %q", jobs[0].Title)
	}
}

// A board feed past the board cap fails naming the 10 MB limit, not as bad JSON.
func TestGetBoardRefusesAnOverLargeFeed(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.Copy(w, &repeatReader{left: sweep.BoardMaxBytes + 1})
	}))
	defer server.Close()
	web := openTestServer(server)
	_, err := web.GetBoard(t.Context(), server.URL+"/feed", time.Minute)
	if err == nil || !strings.Contains(err.Error(), "10 MB") || !strings.Contains(err.Error(), "larger") {
		t.Fatalf("err = %v, want a too-large message naming the 10 MB limit", err)
	}
}

// quietOf turns a getter into the "" on failure quiet fetch the collectors take.
func quietOf(get sweep.Getter) sweep.Quiet {
	return func(url string) string {
		body, err := get(url)
		if err != nil {
			return ""
		}
		return body
	}
}

func TestGreenhouseCompanyFallback(t *testing.T) {
	t.Parallel()
	// plugin/tests/test_sweep.py::test_greenhouse_company_fallback
	payload := `{"jobs": [{"title": "Dev", "location": {"name": "Brisbane, Australia"},` +
		` "absolute_url": "u", "content": ""}]}`
	jobs, err := sweep.FromGreenhouse("octopusdeploy", getterReturning(payload))
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].Company != "Octopusdeploy" {
		t.Fatalf("jobs = %+v", jobs)
	}
}

func TestGreenhouseReadsEveryField(t *testing.T) {
	t.Parallel()
	payload := `{"jobs": [{
		"title": "Senior Engineer",
		"company_name": "Acme",
		"location": {"name": "Brisbane, Australia"},
		"absolute_url": "https://boards.greenhouse.io/acme/jobs/1",
		"application_deadline": "2031-01-31",
		"first_published": "2026-01-02T03:04:05Z",
		"content": "<p>Hello &amp; welcome</p><script>bad()</script>"
	}]}`
	jobs, err := sweep.FromGreenhouse("acme", getterReturning(payload))
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	got := jobs[0]
	want := sweep.Candidate{
		Title:    "Senior Engineer",
		Company:  "Acme",
		Location: "Brisbane, Australia",
		URL:      "https://boards.greenhouse.io/acme/jobs/1",
		Closes:   "2031-01-31",
		Posted:   "2026-01-02",
		Content:  "Hello & welcome",
		Source:   "greenhouse:acme",
	}
	if got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestGreenhouseFallsBackToUpdatedAt(t *testing.T) {
	t.Parallel()
	payload := `{"jobs": [{"title": "Dev", "updated_at": 1700000000000, "content": ""}]}`
	jobs, err := sweep.FromGreenhouse("acme", getterReturning(payload))
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Posted != "2023-11-14" {
		t.Fatalf("posted = %q", jobs[0].Posted)
	}
}

func TestAshbyCompanyIsReadable(t *testing.T) {
	t.Parallel()
	// plugin/tests/test_sweep.py::test_ashby_company_is_readable
	payload := `{"jobs": [{"title": "Dev", "location": "Sydney", "jobUrl": "u",` +
		` "descriptionHtml": "<p>x</p>"}]}`
	jobs, err := sweep.FromAshby("relevance-ai", getterReturning(payload))
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Company != "Relevance Ai" || jobs[0].Content != "x" {
		t.Fatalf("jobs = %+v", jobs)
	}
}

func TestAshbyFallsBackToPlainDescription(t *testing.T) {
	t.Parallel()
	payload := `{"jobs": [{"title": "Dev", "descriptionHtml": "", "descriptionPlain": "plain text"}]}`
	jobs, err := sweep.FromAshby("acme", getterReturning(payload))
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Content != "plain text" {
		t.Fatalf("content = %q", jobs[0].Content)
	}
}

func TestBadJSONIsAFailure(t *testing.T) {
	t.Parallel()
	// plugin/tests/test_sweep.py::test_bad_json_is_failed
	_, err := sweep.FromAshby("x", getterReturning("<html>not json"))
	if err == nil || !strings.Contains(err.Error(), "bad JSON") {
		t.Fatalf("err = %v", err)
	}
}

func TestEmptyGreenhouseBoardIsOK(t *testing.T) {
	t.Parallel()
	// plugin/tests/test_sweep.py::test_empty_board_is_ok_zero
	jobs, err := sweep.FromGreenhouse("quiet", getterReturning(`{"jobs": []}`))
	if err != nil || len(jobs) != 0 {
		t.Fatalf("jobs = %+v, err = %v", jobs, err)
	}
}

func TestLeverErrorObjectIsAFailure(t *testing.T) {
	t.Parallel()
	// plugin/tests/test_sweep.py::test_lever_error_object_is_failure
	_, err := sweep.FromLever("ghost", getterReturning(`{"ok":false,"error":"Document not found"}`))
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v", err)
	}
}

func TestLeverReadsEveryField(t *testing.T) {
	t.Parallel()
	payload := `[{"text": "Engineer", "categories": {"location": "Sydney"},` +
		` "hostedUrl": "https://jobs.lever.co/acme/9", "createdAt": "2026-02-03",` +
		` "descriptionPlain": "<p>Build</p>"}]`
	jobs, err := sweep.FromLever("acme", getterReturning(payload))
	if err != nil {
		t.Fatal(err)
	}
	want := sweep.Candidate{
		Title:    "Engineer",
		Company:  "Acme",
		Location: "Sydney",
		URL:      "https://jobs.lever.co/acme/9",
		Posted:   "2026-02-03",
		Content:  "Build",
		Source:   "lever:acme",
	}
	if len(jobs) != 1 || jobs[0] != want {
		t.Fatalf("got %+v\nwant %+v", jobs, want)
	}
}

func TestSmartRecruitersGetsContentForBlockerScan(t *testing.T) {
	t.Parallel()
	// plugin/tests/test_sweep.py::test_smartrecruiters_gets_content_for_blocker_scan
	listing := `{"content": [
		{"id": "1", "name": "Software Engineer", "company": {"name": "Wise Co"},
		 "location": {"city": "Brisbane", "country": "au"}},
		{"id": "2", "name": "Chef", "location": {}}
	]}`
	detail := `{"jobAd": {"sections": {"jobDescription": {"text": "<p>Must hold NV1 clearance.</p>"}}}}`
	var calls []string
	get := func(url string) (string, error) {
		calls = append(calls, url)
		if strings.HasSuffix(url, "/1") {
			return detail, nil
		}
		return listing, nil
	}
	wantsContent := func(title string) bool { return title == "Software Engineer" }
	jobs, err := sweep.FromSmartRecruiters("wise", get, quietOf(get), wantsContent)
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Company != "Wise Co" || jobs[0].Location != "Brisbane, AU" {
		t.Fatalf("jobs[0] = %+v", jobs[0])
	}
	if !strings.Contains(jobs[0].Content, "NV1") {
		t.Fatalf("content = %q", jobs[0].Content)
	}
	if jobs[1].Content != "" {
		t.Fatalf("chef content = %q", jobs[1].Content)
	}
	for _, u := range calls {
		if strings.HasSuffix(u, "/2") {
			t.Fatalf("fetched the ad body of an off-track posting: %v", calls)
		}
	}
}

func TestSmartRecruitersKeepsSectionOrder(t *testing.T) {
	t.Parallel()
	listing := `{"content": [{"id": "1", "name": "Engineer", "location": {}}]}`
	detail := `{"jobAd": {"sections": {"z": {"text": "first"}, "a": {"text": "second"}}}}`
	get := func(url string) (string, error) {
		if strings.HasSuffix(url, "/1") {
			return detail, nil
		}
		return listing, nil
	}
	jobs, err := sweep.FromSmartRecruiters("wise", get, quietOf(get), func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Content != "first\n\nsecond" {
		t.Fatalf("content = %q", jobs[0].Content)
	}
}

func TestSmartRecruitersSurvivesABadDetail(t *testing.T) {
	t.Parallel()
	listing := `{"content": [{"id": "1", "name": "Engineer", "location": {}}]}`
	get := func(url string) (string, error) {
		if strings.HasSuffix(url, "/1") {
			return "not json", nil
		}
		return listing, nil
	}
	jobs, err := sweep.FromSmartRecruiters("wise", get, quietOf(get), func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Content != "" {
		t.Fatalf("content = %q", jobs[0].Content)
	}
}

func TestMichaelPageCompanyAndCap(t *testing.T) {
	t.Parallel()
	// plugin/tests/test_sweep.py::test_michael_page_company_and_cap
	var paths strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&paths, `<a href="/job-detail/dev-%02d/ref/jn-%02d">x</a>`, i, i)
	}
	var fetched []string
	get := func(url string) (string, error) {
		fetched = append(fetched, url)
		if strings.Contains(url, "/jobs/") {
			return paths.String(), nil
		}
		return "<p>Permanent role</p>", nil
	}
	jobs, err := sweep.FromMichaelPage(t.Context(), "https://www.michaelpage.com.au/jobs/technology", get, quietOf(get), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 30 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	if len(fetched) != 1+sweep.MPMaxAds {
		t.Fatalf("fetched %d urls", len(fetched))
	}
	for _, job := range jobs {
		if strings.Contains(job.Company, "via Michael Page") {
			t.Fatalf("company = %q", job.Company)
		}
	}
	if jobs[0].Location != "Technology" {
		t.Fatalf("location = %q", jobs[0].Location)
	}
	if jobs[len(jobs)-1].Content != "" {
		t.Fatalf("last content = %q", jobs[len(jobs)-1].Content)
	}
	if jobs[0].TypeHint != "Permanent" {
		t.Fatalf("type hint = %q", jobs[0].TypeHint)
	}
}

func TestMichaelPageDedupesAndSortsPaths(t *testing.T) {
	t.Parallel()
	page := `<a href="/job-detail/b/ref/2">x</a><a href="/job-detail/a/ref/1">y</a>` +
		`<a href="/job-detail/a/ref/1">z</a>`
	get := func(url string) (string, error) {
		if strings.Contains(url, "/jobs/") {
			return page, nil
		}
		return "", nil
	}
	jobs, err := sweep.FromMichaelPage(t.Context(), "https://www.michaelpage.com.au/jobs/technology", get, quietOf(get), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	if jobs[0].URL != "https://www.michaelpage.com.au/job-detail/a/ref/1" ||
		jobs[1].URL != "https://www.michaelpage.com.au/job-detail/b/ref/2" {
		t.Fatalf("order = %q, %q", jobs[0].URL, jobs[1].URL)
	}
}

func TestPlatformsRegistryCoversEveryPlatform(t *testing.T) {
	t.Parallel()
	platforms := sweep.Platforms(t.Context(), getterReturning("{}"), getterReturning("{}"), func(string) string { return "" }, func(string) bool { return false })
	if len(platforms) != 5 {
		t.Fatalf("got %d platforms", len(platforms))
	}
	byName := map[string]sweep.Platform{}
	for _, p := range platforms {
		byName[p.Name] = p
	}
	for _, name := range []string{"greenhouse", "ashby", "lever", "smartrecruiters", "michaelpage"} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("missing platform %q", name)
		}
	}
	if got := byName["greenhouse"].Defaults; strings.Join(got, ",") != "cultureamp,buildkite,eucalyptus,octopusdeploy" {
		t.Fatalf("greenhouse defaults = %v", got)
	}
	if got := byName["ashby"].Defaults; strings.Join(got, ",") != "upguard,airtasker,lorikeet,relevanceai" {
		t.Fatalf("ashby defaults = %v", got)
	}
	if got := byName["michaelpage"].Defaults; len(got) != 2 {
		t.Fatalf("michaelpage defaults = %v", got)
	}
	if byName["lever"].Defaults == nil || byName["smartrecruiters"].Defaults == nil {
		t.Fatal("lever and smartrecruiters defaults are nil; want empty lists")
	}
}

func TestPlatformsBindTheCollectors(t *testing.T) {
	t.Parallel()
	get := getterReturning(`{"jobs": [{"title": "Dev", "content": ""}]}`)
	platforms := sweep.Platforms(t.Context(), get, get, quietOf(get), func(string) bool { return false })
	var greenhouse sweep.Platform
	for _, p := range platforms {
		if p.Name == "greenhouse" {
			greenhouse = p
		}
	}
	jobs, err := greenhouse.Collect("acme")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %+v, err = %v", jobs, err)
	}
}

func TestDisplayName(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"relevance-ai":  "Relevance Ai",
		"octopusDeploy": "Octopusdeploy",
		"michael_page":  "Michael Page",
		"ACME":          "Acme",
	}
	for in, want := range cases {
		if got := sweep.DisplayName(in); got != want {
			t.Errorf("DisplayName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPostedDate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   any
		want string
	}{
		{nil, ""},
		{"", ""},
		{"2026-01-02T03:04:05Z", "2026-01-02"},
		{"2026-01-02", "2026-01-02"},
		{"not a date", ""},
		{float64(1_700_000_000_000), "2023-11-14"},
		{float64(1_700_000_000), "1970-01-20"},
		{true, ""},
	}
	for _, c := range cases {
		if got := sweep.PostedDate(c.in); got != c.want {
			t.Errorf("PostedDate(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPostedDateOutOfRange(t *testing.T) {
	t.Parallel()
	if got := sweep.PostedDate(float64(1e18)); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestStripHTML(t *testing.T) {
	t.Parallel()
	in := "<p>Hello &amp; welcome</p><script>bad()</script>&nbsp;world<br>bye &rsquo;now"
	want := "Hello & welcome\n world\nbye 'now"
	if got := sweep.StripHTML(in); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestClassifyAccess(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{200, "", "works"},
		{403, "", "403"},
		{403, "Attention Required! | Cloudflare", "cloudflare"},
		{429, "cf-ray", "cloudflare"},
		{503, "just a moment", "cloudflare"},
		{401, "", "login wall"},
		{200, "<title>Sign in</title>", "login wall"},
		{999, "", "login wall"},
		{500, "", "error"},
		{404, "", "error"},
	}
	for _, c := range cases {
		if got := sweep.ClassifyAccess(c.status, c.body); got != c.want {
			t.Errorf("ClassifyAccess(%d, %q) = %q, want %q", c.status, c.body, got, c.want)
		}
	}
}

func TestGetConvertsFetchErrorsToSourceErrors(t *testing.T) {
	t.Parallel()
	// A refused connection has no status: a SourceError with access "error".
	_, err := guarded.Get(t.Context(), "http://127.0.0.1:1/", time.Second)
	var sourceErr *sweep.SourceError
	if !errors.As(err, &sourceErr) || sourceErr.Access != "error" {
		t.Fatalf("err = %v", err)
	}
}

// A posting id that is a JSON number still makes the posting's own URL, and the ad body is
// fetched under it: without the id every posting got one URL and the Sweep kept the first.
func TestSmartRecruitersAcceptsNumericIds(t *testing.T) {
	t.Parallel()
	listing := `{"content": [
		{"id": 7430001, "name": "Software Engineer", "location": {}},
		{"id": 7430002, "name": "Platform Engineer", "location": {}}
	]}`
	detail := `{"jobAd": {"sections": {"jobDescription": {"text": "<p>Build things.</p>"}}}}`
	var calls []string
	get := func(url string) (string, error) {
		calls = append(calls, url)
		if strings.HasSuffix(url, "/7430002") {
			return detail, nil
		}
		return listing, nil
	}
	jobs, err := sweep.FromSmartRecruiters("wise", get, quietOf(get), func(title string) bool { return title == "Platform Engineer" })
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 ||
		jobs[0].URL != "https://jobs.smartrecruiters.com/wise/7430001" ||
		jobs[1].URL != "https://jobs.smartrecruiters.com/wise/7430002" {
		t.Fatalf("jobs = %+v", jobs)
	}
	if !strings.Contains(jobs[1].Content, "Build things.") {
		t.Errorf("content = %q, calls %v", jobs[1].Content, calls)
	}
}
