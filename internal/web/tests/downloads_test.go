package web_test

import (
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

type downloadEnv struct {
	signed
	root       string
	home       string
	configPath string
	downloads  string
	host       *fakeHost
}

func startDownloads(t *testing.T, root string, downloadsLine string, host *fakeHost) *downloadEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	cfgPath := config.Path(home)
	if err := config.Ensure(cfgPath); err != nil {
		t.Fatal(err)
	}
	body := "# downloads test config\nworkspace = " + strconv.Quote(root) + "\nfollow_up_days = 14\n" + downloadsLine + "notes = \"keep me\"\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := []web.Option{
		web.WithClock(func() time.Time { return listNow }),
		web.WithWatchWindow(10 * time.Millisecond),
		web.WithMachine(web.Machine{
			Path: cfgPath,
			Read: func() (config.Config, error) { return config.Load(home, root) },
		}),
	}
	if host != nil {
		opts = append(opts, web.WithHost(host))
	}
	r := startIn(t, root, opts...)
	s := signed{r, r.signIn()}
	cfg, _ := config.Load(home, root)
	return &downloadEnv{
		signed:     s,
		root:       root,
		home:       home,
		configPath: cfgPath,
		downloads:  cfg.Downloads,
		host:       host,
	}
}

func (e *downloadEnv) configText() string {
	e.t.Helper()
	b, err := os.ReadFile(e.configPath)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *downloadEnv) postStatus(target string, values url.Values) (*http.Response, string) {
	e.t.Helper()
	if !strings.HasPrefix(target, e.base) {
		target = e.base + target
	}
	return e.post(target, "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
}

func TestSettingsDownloadsRowWithAndWithoutHost(t *testing.T) {
	root := workspaceWith(t)

	// Without a host (browser mode): Downloads row is hidden and pick endpoint returns 404.
	browser := startDownloads(t, root, "", nil)
	page := browser.get("/settings?group=This%20machine", "")
	if strings.Contains(page, "<strong>Downloads</strong>") || strings.Contains(page, "Choose folder") {
		t.Errorf("browser mode drew Downloads row:\n%s", page)
	}
	if res, _ := browser.postStatus("/settings/downloads/pick", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("POST /settings/downloads/pick without host: status %d, want 404", res.StatusCode)
	}

	// With a host and unset downloads: shows OS default (~/Downloads) with default origin.
	chosenDir := filepath.Join(t.TempDir(), "My Downloads")
	if err := os.MkdirAll(chosenDir, 0o700); err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{
		picks: []folderPick{
			{ok: false}, // cancelled
			{path: chosenDir, ok: true},
			{err: errors.New("dialog unavailable")},
		},
	}
	native := startDownloads(t, root, "", h)
	page = native.get("/settings?group=This%20machine", "")
	defaultDir := filepath.Join(native.home, "Downloads")
	row := between(t, page, "<strong>Downloads</strong>", "</div>\n</div>")
	if !strings.Contains(row, "<span>"+defaultDir+"</span>") || !strings.Contains(row, "<small>default</small>") {
		t.Errorf("unset Downloads row = %s, want %s from default", row, defaultDir)
	}
	pickURL := address(t, row, "hx-post", "/settings/downloads/pick")
	if !strings.Contains(row, "Choose folder…") {
		t.Errorf("Downloads row lacks Choose folder button: %s", row)
	}

	// Cancelling leaves config.toml untouched.
	before := native.configText()
	res, body := native.postStatus(pickURL, nil)
	if res.StatusCode != http.StatusNoContent || body != "" {
		t.Errorf("cancel pick: status %d body %q, want 204 empty", res.StatusCode, body)
	}
	if native.configText() != before {
		t.Error("cancelled folder pick modified config.toml")
	}

	// Choosing a folder patches config.toml without dropping comments or unknown keys.
	res, body = native.postStatus(pickURL, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "Saved Downloads: "+chosenDir) {
		t.Fatalf("pick folder: status %d body %s", res.StatusCode, body)
	}
	cfg := native.configText()
	for _, want := range []string{"# downloads test config", `downloads = ` + strconv.Quote(chosenDir), `notes = "keep me"`, "follow_up_days = 14"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config.toml missing %q:\n%s", want, cfg)
		}
	}
	if len(h.pickCalls) < 2 || h.pickCalls[0].initial != defaultDir || h.pickCalls[1].initial != defaultDir {
		t.Errorf("pickCalls = %#v, want initial %q", h.pickCalls, defaultDir)
	}
	// Reloaded Settings row shows the chosen folder from config.toml.
	updatedRow := between(t, native.get("/settings?group=This%20machine", ""), "<strong>Downloads</strong>", "</div>\n</div>")
	if !strings.Contains(updatedRow, "<span>"+chosenDir+"</span>") || !strings.Contains(updatedRow, "<small>config.toml</small>") {
		t.Errorf("updated Downloads row = %s", updatedRow)
	}

	// Picker error leaves config.toml untouched and reports a clear message.
	beforeErr := native.configText()
	res, errBody := native.postStatus(pickURL, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(errBody, "Could not choose folder") {
		t.Errorf("picker error answer: status %d body %s", res.StatusCode, errBody)
	}
	if native.configText() != beforeErr {
		t.Error("failed folder pick modified config.toml")
	}
}

func TestDownloadEveryFileKindAndReveal(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", `title: Platform Engineer
company: Fern Systems
track: SWE
status_log:
  - {status: Applied, at: 2026-10-03T01:00:00Z}
`, map[string]string{
		"attached/resume/Sam résumé.txt":      "attached-resume-bytes",
		"out/Sam Resume Fern.pdf":             "%PDF-app-built",
		"sent/manifest.yml":                   "schema: 1\nat: 2026-10-03T01:00:00Z\n",
		"sent/attached/resume/Sam résumé.txt": "sent-attached-bytes",
		"sent/resume.md":                      "# sent markdown\n",
	}})
	writeFile(t, filepath.Join(root, "profile", "master-profile.md"), contactMaster)
	writeFile(t, filepath.Join(root, "cv", "general.md"), "# Sam\n")
	writeFile(t, filepath.Join(root, "cv", "out", "general", "Sam General CV.pdf"), "%PDF-cv-built")
	writeFile(t, filepath.Join(root, "cv", "attached", "General CV.txt"), "cv-attached-bytes")

	dlDir := t.TempDir()
	h := &fakeHost{}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", h)

	// Record pane renders POST buttons (not <a download>) when a host is present.
	recordPage := pane(t, env.get("/pipeline", ""))
	if strings.Contains(recordPage, " download ") || strings.Contains(recordPage, " download>") {
		t.Errorf("native host record still renders browser download links:\n%s", recordPage)
	}
	_, allFiles := env.fetch(address(t, recordPage, "hx-get", "/files/all"))
	if strings.Contains(allFiles, " download>") {
		t.Errorf("native host inventory dialog still renders browser download links:\n%s", allFiles)
	}
	profileCV := env.get("/profile?cv=general", "")
	if strings.Contains(profileCV, " download ") || strings.Contains(profileCV, " download>") {
		t.Errorf("native host Profile still renders browser download links:\n%s", profileCV)
	}

	// Collect one POST target for each of the 5 file kinds from the rendered HTML.
	findPost := func(doc, substr string) string {
		t.Helper()
		for _, a := range addresses(doc, "hx-post", "/download") {
			if strings.Contains(a, substr) {
				return a
			}
		}
		t.Fatalf("no hx-post matching %q in:\n%s", substr, doc)
		return ""
	}

	cases := []struct {
		kind     string
		target   string
		wantName string
		wantBody string
	}{
		{"app built PDF", findPost(allFiles, "kind=pdf"), "Sam Resume Fern.pdf", "%PDF-app-built"},
		{"app attached", findPost(recordPage, "kind=attached"), "Sam résumé.txt", "attached-resume-bytes"},
		{"app sent file", findPost(allFiles, "file=sent%2Fresume.md"), "resume.md", "# sent markdown\n"},
		{"profile CV PDF", findPost(profileCV, "kind=pdf"), "Sam General CV.pdf", "%PDF-cv-built"},
		{"profile CV attached", findPost(profileCV, "kind=attached"), "General CV.txt", "cv-attached-bytes"},
	}

	for i, tc := range cases {
		res, out := env.postStatus(tc.target, nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tc.kind, res.StatusCode, out)
		}
		if !strings.Contains(html.UnescapeString(out), "Saved "+tc.wantName) {
			t.Errorf("%s toast = %s, want Saved %s", tc.kind, out, tc.wantName)
		}
		savedPath := filepath.Join(dlDir, tc.wantName)
		gotBytes, err := os.ReadFile(savedPath)
		if err != nil {
			t.Fatalf("%s: file not written at %s: %v", tc.kind, savedPath, err)
		}
		if string(gotBytes) != tc.wantBody {
			t.Errorf("%s: bytes = %q, want %q", tc.kind, string(gotBytes), tc.wantBody)
		}
		// Toast offers Reveal and clicking it calls fakeHost.Reveal with the saved path.
		revealURL := address(t, out, "hx-post", "/files/reveal")
		revRes, _ := env.postStatus(revealURL, nil)
		if revRes.StatusCode != http.StatusNoContent {
			t.Errorf("%s reveal status = %d, want 204", tc.kind, revRes.StatusCode)
		}
		if len(h.reveals) != i+1 || !slices.Equal(h.reveals[i], []string{savedPath}) {
			t.Errorf("%s reveals = %#v, want last [%q]", tc.kind, h.reveals, savedPath)
		}
	}
}

func TestDownloadUnsetUsesDefaultDownloadsFolder(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/Sam Resume.pdf": "%PDF-default",
	}})
	h := &fakeHost{}
	env := startDownloads(t, root, "", h)
	// Create the OS default ~/Downloads directory in the test's fake home.
	defaultDir := filepath.Join(env.home, "Downloads")
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	res, out := env.postStatus("/files/download?app=SWE%2Ffern&kind=pdf&name=Sam+Resume.pdf", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(out, "Saved Sam Resume.pdf") {
		t.Fatalf("default downloads copy: status %d body %s", res.StatusCode, out)
	}
	got, err := os.ReadFile(filepath.Join(defaultDir, "Sam Resume.pdf"))
	if err != nil || string(got) != "%PDF-default" {
		t.Fatalf("default downloads file = %q (%v)", got, err)
	}
}

func TestDownloadNameClashSkipAndReplace(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/Sam Resume.pdf": "%PDF-new-version",
	}})
	writeFile(t, filepath.Join(root, "profile", "master-profile.md"), contactMaster)
	writeFile(t, filepath.Join(root, "cv", "general.md"), "# Sam\n")
	writeFile(t, filepath.Join(root, "cv", "out", "general", "Sam CV.pdf"), "%PDF-cv-new")

	dlDir := t.TempDir()
	existingApp := filepath.Join(dlDir, "Sam Resume.pdf")
	if err := os.WriteFile(existingApp, []byte("EXISTING-OLD"), 0o600); err != nil {
		t.Fatal(err)
	}
	existingCV := filepath.Join(dlDir, "Sam CV.pdf")
	if err := os.WriteFile(existingCV, []byte("EXISTING-CV-OLD"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := &fakeHost{}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", h)

	// First attempt hits a clash and prompts Skip or Replace without touching existing file.
	res, clash := env.postStatus("/files/download?app=SWE%2Ffern&kind=pdf&name=Sam+Resume.pdf", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clash status %d: %s", res.StatusCode, clash)
	}
	for _, want := range []string{"File already exists", "Sam Resume.pdf", `value="skip"`, "Skip", `value="replace"`, "Replace"} {
		if !strings.Contains(clash, want) {
			t.Errorf("clash dialog missing %q:\n%s", want, clash)
		}
	}
	assertNoInlineMarkup(t, "clash dialog", clash)
	if b, _ := os.ReadFile(existingApp); string(b) != "EXISTING-OLD" {
		t.Fatalf("clash prompt modified existing file: %q", b)
	}

	actionURL := address(t, clash, "hx-post", "/files/download")

	// Choosing Skip keeps the existing file untouched and offers Reveal.
	res, skipped := env.postStatus(actionURL, url.Values{"action": {"skip"}})
	if res.StatusCode != http.StatusOK || !strings.Contains(skipped, "Skipped Sam Resume.pdf") {
		t.Fatalf("skip response: status %d body %s", res.StatusCode, skipped)
	}
	if b, _ := os.ReadFile(existingApp); string(b) != "EXISTING-OLD" {
		t.Fatalf("skip modified existing file: %q", b)
	}
	env.postStatus(address(t, skipped, "hx-post", "/files/reveal"), nil)
	if len(h.reveals) != 1 || !slices.Equal(h.reveals[0], []string{existingApp}) {
		t.Errorf("reveal after skip = %#v", h.reveals)
	}

	// Choosing Replace atomically overwrites with new bytes and offers Reveal.
	res, replaced := env.postStatus(actionURL, url.Values{"action": {"replace"}})
	if res.StatusCode != http.StatusOK || !strings.Contains(replaced, "Replaced Sam Resume.pdf") {
		t.Fatalf("replace response: status %d body %s", res.StatusCode, replaced)
	}
	if b, _ := os.ReadFile(existingApp); string(b) != "%PDF-new-version" {
		t.Fatalf("replace content = %q, want %%PDF-new-version", b)
	}
	assertNoInlineMarkup(t, "replaced toast", replaced)
	env.postStatus(address(t, replaced, "hx-post", "/files/reveal"), nil)
	if len(h.reveals) != 2 || !slices.Equal(h.reveals[1], []string{existingApp}) {
		t.Errorf("reveal after replace = %#v", h.reveals)
	}

	// Profile CV clash works the same way.
	res, cvClash := env.postStatus("/profile/cv/download?kind=pdf&cv=general", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(cvClash, "File already exists") {
		t.Fatalf("CV clash response: status %d body %s", res.StatusCode, cvClash)
	}
	cvAction := address(t, cvClash, "hx-post", "/profile/cv/download")
	res, cvReplaced := env.postStatus(cvAction, url.Values{"action": {"replace"}})
	if res.StatusCode != http.StatusOK || !strings.Contains(cvReplaced, "Replaced Sam CV.pdf") {
		t.Fatalf("CV replace response: status %d body %s", res.StatusCode, cvReplaced)
	}
	if b, _ := os.ReadFile(existingCV); string(b) != "%PDF-cv-new" {
		t.Fatalf("CV replace content = %q, want %%PDF-cv-new", b)
	}
}

func TestDownloadMissingAndUnwritableFolder(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/Sam Resume.pdf": "%PDF-data",
	}})

	// Missing Downloads folder shows error dialog with Choose folder… and recovers cleanly.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	replacementDir := t.TempDir()
	h := &fakeHost{picks: []folderPick{{path: replacementDir, ok: true}}}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(missingDir)+"\n", h)

	res, errDialog := env.postStatus("/files/download?app=SWE%2Ffern&kind=pdf&name=Sam+Resume.pdf", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("missing folder status %d: %s", res.StatusCode, errDialog)
	}
	for _, want := range []string{"Can’t save to Downloads", "does not exist", missingDir, "Choose folder…", "Open Settings"} {
		if !strings.Contains(errDialog, want) {
			t.Errorf("missing folder dialog lacks %q:\n%s", want, errDialog)
		}
	}
	assertNoInlineMarkup(t, "missing folder dialog", errDialog)
	if _, statErr := os.Stat(missingDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Error("missing Downloads folder was silently created")
	}

	// Picking a new folder directly from the error dialog updates config.toml and lets Download succeed.
	pickFromDialog := address(t, errDialog, "hx-post", "/settings/downloads/pick")
	res, picked := env.postStatus(pickFromDialog, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(picked, "Saved Downloads: "+replacementDir) {
		t.Fatalf("pick from error dialog: status %d body %s", res.StatusCode, picked)
	}
	res, saved := env.postStatus("/files/download?app=SWE%2Ffern&kind=pdf&name=Sam+Resume.pdf", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(saved, "Saved Sam Resume.pdf") {
		t.Fatalf("download after picking folder: status %d body %s", res.StatusCode, saved)
	}
	if b, err := os.ReadFile(filepath.Join(replacementDir, "Sam Resume.pdf")); err != nil || string(b) != "%PDF-data" {
		t.Fatalf("saved file after recovery = %q (%v)", b, err)
	}

	// Path pointing to a regular file instead of a folder reports an error with Choose folder….
	notADir := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	envNotDir := startDownloads(t, root, "downloads = "+strconv.Quote(notADir)+"\n", &fakeHost{})
	res, notDirDialog := envNotDir.postStatus("/files/download?app=SWE%2Ffern&kind=pdf&name=Sam+Resume.pdf", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(notDirDialog, "not a folder") || !strings.Contains(notDirDialog, "Choose folder…") {
		t.Errorf("not-a-dir dialog: status %d body %s", res.StatusCode, notDirDialog)
	}

	// Unwritable Downloads folder reports an error with Choose folder… and leaves zero partial files.
	if os.Geteuid() != 0 {
		roDir := t.TempDir()
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) })

		envRO := startDownloads(t, root, "downloads = "+strconv.Quote(roDir)+"\n", &fakeHost{})
		res, roDialog := envRO.postStatus("/files/download?app=SWE%2Ffern&kind=pdf&name=Sam+Resume.pdf", nil)
		if res.StatusCode != http.StatusOK || !strings.Contains(roDialog, "not writable") || !strings.Contains(roDialog, "Choose folder…") {
			t.Errorf("unwritable folder dialog: status %d body %s", res.StatusCode, roDialog)
		}
		if names := files(t, roDir); len(names) != 0 {
			t.Errorf("unwritable folder left files: %v", names)
		}
	}
}

func TestDownloadAndRevealRejectForgedInputsAndPreserveBrowserMode(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/Sam Resume.pdf": "%PDF-safe",
		"notes.md":           "private",
	}})
	dlDir := t.TempDir()
	h := &fakeHost{}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", h)

	// Unlisted or traversal targets return 404 and write nothing to Downloads.
	for _, target := range []string{
		"/files/download?app=SWE%2Ffern&kind=pdf&name=..%2Fnotes.md",
		"/files/download?app=SWE%2Ffern&kind=pdf&name=notes.md",
		"/files/download?app=SWE%2Ffern&kind=sent&file=sent%2Fmanifest.yml",
		"/files/download?app=..%2F..&kind=pdf&name=Sam+Resume.pdf",
		"/profile/cv/download?kind=pdf&cv=..%2Fgeneral",
	} {
		if res, _ := env.postStatus(target, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s: status %d, want 404", target, res.StatusCode)
		}
	}
	if names := files(t, dlDir); len(names) != 0 {
		t.Errorf("refused downloads wrote files: %v", names)
	}

	// Forged or unregistered reveal tokens are rejected and never call host.Reveal.
	for _, tok := range []string{"", "forged-token", "/etc/passwd", filepath.Join(dlDir, "Sam Resume.pdf")} {
		res, _ := env.postStatus("/files/reveal?token="+url.QueryEscape(tok), nil)
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("POST /files/reveal?token=%q: status %d, want 404", tok, res.StatusCode)
		}
	}
	if len(h.reveals) != 0 {
		t.Errorf("forged tokens invoked Reveal: %#v", h.reveals)
	}

	// Without a host (browser mode), POST download & reveal return 404 while GET sends attachment.
	browser := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", nil)
	if res, _ := browser.postStatus("/files/download?app=SWE%2Ffern&kind=pdf&name=Sam+Resume.pdf", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("browser POST /files/download status = %d, want 404", res.StatusCode)
	}
	if res, _ := browser.postStatus("/profile/cv/download?kind=attached", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("browser POST /profile/cv/download status = %d, want 404", res.StatusCode)
	}
	if res, _ := browser.postStatus("/files/reveal?token=abc", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("browser POST /files/reveal status = %d, want 404", res.StatusCode)
	}
	res, content := browser.fetch(browser.base + "/files/download?app=SWE%2Ffern&kind=pdf&name=Sam+Resume.pdf")
	assertDownload(t, res, "Sam Resume.pdf", "%PDF-safe", content)
}

func assertNoInlineMarkup(t *testing.T, label, markup string) {
	t.Helper()
	inline := regexp.MustCompile(`(?i)<[^>]*\s(style|on[a-z]+)\s*=|<style|<script|javascript:`)
	if found := inline.FindString(markup); found != "" {
		t.Errorf("%s contains CSP-forbidden inline script or style: %s", label, found)
	}
}
