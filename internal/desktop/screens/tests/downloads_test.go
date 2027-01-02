package screens_test

import (
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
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
	var opts []screens.Option
	if host != nil {
		opts = append(opts, screens.WithHost(host))
	}
	e := startDownloadsAt(t, root, downloadsLine, opts)
	e.host = host
	return e
}

// startDownloadsWith is startDownloads with a host that does something of its own.
func startDownloadsWith(t *testing.T, root string, host screens.Host) *downloadEnv {
	t.Helper()
	return startDownloadsAt(t, root, "", []screens.Option{screens.WithHost(host)})
}

func startDownloadsAt(t *testing.T, root, downloadsLine string, more []screens.Option) *downloadEnv {
	t.Helper()
	home := t.TempDir()
	cfgPath := config.Path(home)
	if err := config.Ensure(cfgPath); err != nil {
		t.Fatal(err)
	}
	body := "# downloads test config\nworkspace = " + strconv.Quote(root) + "\nfollow_up_days = 14\n" + downloadsLine + "notes = \"keep me\"\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := []screens.Option{
		screens.WithClock(func() time.Time { return listNow }),
		screens.WithWatchWindow(10 * time.Millisecond),
		screens.WithMachine(screens.Machine{
			Path: cfgPath,
			Read: func() (config.Config, error) { return config.Load(home, root) },
		}),
	}
	opts = append(opts, more...)
	r := startIn(t, root, opts...)
	s := signed{r, r.signIn()}
	cfg, _ := config.Load(home, root)
	return &downloadEnv{
		signed:     s,
		root:       root,
		home:       home,
		configPath: cfgPath,
		downloads:  cfg.Downloads,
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
	t.Parallel()
	root := workspaceWith(t)

	// Without a host (browser mode): Downloads row is hidden and pick endpoint returns 404.
	browser := startDownloads(t, root, "", nil)
	page := browser.get("/settings?page=folders-and-editor", "")
	if strings.Contains(page, "Save downloads to") || strings.Contains(page, "Choose folder") {
		t.Errorf("browser mode drew Downloads row:\n%s", page)
	}
	if res, _ := browser.postStatus("/settings/downloads/pick", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("POST /settings/downloads/pick without host: status %d, want 404", res.StatusCode)
	}

	// With a host and unset downloads: shows OS default (~/Downloads) with default origin.
	name := "My Downloads café"
	if runtime.GOOS != "windows" {
		name += "\n"
	}
	chosenDir := filepath.Join(t.TempDir(), name)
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
	page = native.get("/settings?page=folders-and-editor", "")
	defaultDir := filepath.Join(native.home, "Downloads")
	row := settingRow(t, page, "config-downloads")
	says(t, row, "Save downloads to", defaultDir)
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
	says(t, settingRow(t, native.get("/settings?page=folders-and-editor", ""), "config-downloads"), chosenDir)

	// Picker error leaves config.toml untouched and reports a clear message.
	beforeErr := native.configText()
	res, errBody := native.postStatus(pickURL, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(errBody, "Could not choose folder") {
		t.Errorf("picker error answer: status %d body %s", res.StatusCode, errBody)
	}
	if len(h.pickCalls) != 3 || h.pickCalls[2].initial != chosenDir {
		t.Errorf("pickCalls = %#v, want the next picker to start at %q", h.pickCalls, chosenDir)
	}
	if native.configText() != beforeErr {
		t.Error("failed folder pick modified config.toml")
	}
}

func TestDownloadEveryFileKindAndReveal(t *testing.T) {
	t.Parallel()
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
	recordPage := pane(t, env.get("/applications?app=SWE%2Ffern", ""))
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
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
	t.Run("unwritable folder", func(t *testing.T) {
		testenv.SkipOnWindows(t, "Windows ignores a folder's permissions, which this uses to refuse the file (#533)")
	})
}

func TestDownloadAndRevealRejectForgedInputsAndPreserveBrowserMode(t *testing.T) {
	t.Parallel()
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

func hiddenInputValue(t *testing.T, markup, name string) string {
	t.Helper()
	re := regexp.MustCompile(`<input[^>]*name="` + regexp.QuoteMeta(name) + `"[^>]*value="([^"]*)"`)
	m := re.FindStringSubmatch(markup)
	if len(m) < 2 {
		t.Fatalf("no hidden input %q in:\n%s", name, markup)
	}
	return html.UnescapeString(m[1])
}

func TestDownloadAllPDFsActionVisibility(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/with-pdfs", draftMeta, map[string]string{
			"out/Sam Cover Letter.pdf": "%PDF-letter",
			"out/Sam Resume.pdf":       "%PDF-resume",
		}},
		record{"SWE/no-pdfs", `title: Systems Engineer
company: Cedar Labs
track: SWE
status_log:
  - {status: Draft, at: 2026-10-03T01:00:00Z}
`, map[string]string{
			"resume.md": "# Sam\n",
		}},
	)
	dlDir := t.TempDir()

	// With a host: shown on a record with built PDFs, hidden on a record with no built PDFs.
	native := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", &fakeHost{})
	withPDFs := pane(t, native.get("/preparing?app=SWE%2Fwith-pdfs", ""))
	if !strings.Contains(withPDFs, "Download every PDF") {
		t.Errorf("native record with PDFs missing Download every PDF:\n%s", withPDFs)
	}
	dlAllURL := address(t, withPDFs, "hx-post", "/files/download-all")
	if !strings.Contains(dlAllURL, "app=SWE%2Fwith-pdfs") {
		t.Errorf("Download all PDFs URL = %q, want app=SWE%%2Fwith-pdfs", dlAllURL)
	}
	assertNoInlineMarkup(t, "record with Download all PDFs", withPDFs)
	_, withAll := native.fetch(address(t, withPDFs, "hx-get", "/files/all"))
	if !strings.Contains(withAll, "Download all PDFs") {
		t.Errorf("Files and inputs dialog with PDFs missing Download every PDF:\n%s", withAll)
	}

	noPDFs := pane(t, native.get("/preparing?app=SWE%2Fno-pdfs", ""))
	if strings.Contains(noPDFs, "Download all PDFs") || strings.Contains(noPDFs, "/files/download-all") {
		t.Errorf("record with no built PDFs showed Download all PDFs:\n%s", noPDFs)
	}
	_, noAll := native.fetch(address(t, noPDFs, "hx-get", "/files/all"))
	if strings.Contains(noAll, "Download all PDFs") || strings.Contains(noAll, "/files/download-all") {
		t.Errorf("Files and inputs dialog with no PDFs showed Download all PDFs:\n%s", noAll)
	}

	// Without a host (browser mode): hidden even when built PDFs exist, and POST routes return 404.
	browser := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", nil)
	browserPane := pane(t, browser.get("/preparing?app=SWE%2Fwith-pdfs", ""))
	if strings.Contains(browserPane, "Download all PDFs") || strings.Contains(browserPane, "/files/download-all") {
		t.Errorf("browser mode record showed Download all PDFs:\n%s", browserPane)
	}
	_, browserAll := browser.fetch(address(t, browserPane, "hx-get", "/files/all"))
	if strings.Contains(browserAll, "Download all PDFs") || strings.Contains(browserAll, "/files/download-all") {
		t.Errorf("browser mode Files and inputs showed Download all PDFs:\n%s", browserAll)
	}
	if res, _ := browser.postStatus("/files/download-all?app=SWE%2Fwith-pdfs", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("browser POST /files/download-all status = %d, want 404", res.StatusCode)
	}
	if res, _ := browser.postStatus("/files/download-all/step", url.Values{"batch": {"tok"}, "action": {"skip"}}); res.StatusCode != http.StatusNotFound {
		t.Errorf("browser POST /files/download-all/step status = %d, want 404", res.StatusCode)
	}
}

func TestDownloadAllPDFsNoClashesAndReveal(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/Sam Cover Letter.pdf": "%PDF-letter-bytes",
		"out/Sam Resume.pdf":       "%PDF-resume-bytes",
	}})
	dlDir := t.TempDir()
	h := &fakeHost{}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", h)

	recordPage := pane(t, env.get("/preparing?app=SWE%2Ffern", ""))
	dlAllURL := address(t, recordPage, "hx-post", "/files/download-all")

	res, out := env.postStatus(dlAllURL, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("download all status %d: %s", res.StatusCode, out)
	}
	assertNoInlineMarkup(t, "download all toast", out)
	plain := html.UnescapeString(out)
	if !strings.Contains(plain, "Saved Sam Cover Letter.pdf, Sam Resume.pdf") {
		t.Errorf("toast = %q, want both PDF names", plain)
	}

	wantFiles := map[string]string{
		"Sam Cover Letter.pdf": "%PDF-letter-bytes",
		"Sam Resume.pdf":       "%PDF-resume-bytes",
	}
	for name, want := range wantFiles {
		got, err := os.ReadFile(filepath.Join(dlDir, name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q (%v), want %q", name, got, err, want)
		}
	}

	revealURL := address(t, out, "hx-post", "/files/reveal")
	revRes, _ := env.postStatus(revealURL, nil)
	if revRes.StatusCode != http.StatusNoContent {
		t.Fatalf("reveal status = %d, want 204", revRes.StatusCode)
	}
	wantPaths := []string{
		filepath.Join(dlDir, "Sam Cover Letter.pdf"),
		filepath.Join(dlDir, "Sam Resume.pdf"),
	}
	if len(h.reveals) != 1 || !slices.Equal(h.reveals[0], wantPaths) {
		t.Errorf("reveals = %#v, want [%v]", h.reveals, wantPaths)
	}
}

func TestDownloadAllPDFsClashSkipAndReplace(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/A-Letter.pdf":    "%PDF-new-A",
		"out/B-Portfolio.pdf": "%PDF-new-B",
		"out/C-Resume.pdf":    "%PDF-new-C",
	}})
	dlDir := t.TempDir()
	writeFile(t, filepath.Join(dlDir, "A-Letter.pdf"), "EXISTING-A")
	writeFile(t, filepath.Join(dlDir, "C-Resume.pdf"), "EXISTING-C")

	h := &fakeHost{}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", h)

	// Starts and clashes on A-Letter.pdf (file 1 of 3).
	res, clash1 := env.postStatus("/files/download-all?app=SWE%2Ffern", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clash 1 status %d: %s", res.StatusCode, clash1)
	}
	assertNoInlineMarkup(t, "batch clash 1", clash1)
	for _, want := range []string{
		"File already exists", "A-Letter.pdf", "file 1 of 3",
		`value="stop"`, "Stop",
		`value="skip"`, "Skip",
		`value="replace_all"`, "Replace all",
		`value="replace"`, "Replace",
	} {
		if !strings.Contains(clash1, want) {
			t.Errorf("clash 1 missing %q:\n%s", want, clash1)
		}
	}
	if strings.Contains(clash1, ">Cancel<") {
		t.Errorf("batch clash dialog should use Stop instead of Cancel:\n%s", clash1)
	}
	stepURL1 := address(t, clash1, "hx-post", "/files/download-all/step")
	tok1 := hiddenInputValue(t, clash1, "batch")

	// Choose Skip: leaves A-Letter.pdf untouched, copies B-Portfolio.pdf, then clashes on C-Resume.pdf.
	res, clash2 := env.postStatus(stepURL1, url.Values{"batch": {tok1}, "action": {"skip"}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("skip step status %d: %s", res.StatusCode, clash2)
	}
	if !strings.Contains(clash2, "C-Resume.pdf") || !strings.Contains(clash2, "file 3 of 3") {
		t.Fatalf("expected clash on C-Resume.pdf (3 of 3), got:\n%s", clash2)
	}
	if b, _ := os.ReadFile(filepath.Join(dlDir, "A-Letter.pdf")); string(b) != "EXISTING-A" {
		t.Fatalf("skip modified A-Letter.pdf: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dlDir, "B-Portfolio.pdf")); string(b) != "%PDF-new-B" {
		t.Fatalf("B-Portfolio.pdf = %q, want %%PDF-new-B", b)
	}

	// Consumed token from step 1 cannot be replayed.
	if replay, _ := env.postStatus(stepURL1, url.Values{"batch": {tok1}, "action": {"replace"}}); replay.StatusCode != http.StatusNotFound {
		t.Errorf("replayed batch token status = %d, want 404", replay.StatusCode)
	}

	// Choose Replace on C-Resume.pdf: overwrites C-Resume.pdf and shows summary toast with Reveal.
	stepURL2 := address(t, clash2, "hx-post", "/files/download-all/step")
	tok2 := hiddenInputValue(t, clash2, "batch")
	res, done := env.postStatus(stepURL2, url.Values{"batch": {tok2}, "action": {"replace"}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("replace step status %d: %s", res.StatusCode, done)
	}
	assertNoInlineMarkup(t, "batch done toast", done)
	if b, _ := os.ReadFile(filepath.Join(dlDir, "C-Resume.pdf")); string(b) != "%PDF-new-C" {
		t.Fatalf("replace C-Resume.pdf = %q, want %%PDF-new-C", b)
	}
	plain := html.UnescapeString(done)
	for _, want := range []string{"Saved B-Portfolio.pdf", "Replaced C-Resume.pdf", "Skipped A-Letter.pdf"} {
		if !strings.Contains(plain, want) {
			t.Errorf("toast = %q, missing %q", plain, want)
		}
	}

	// Reveal receives only saved and replaced files (not skipped).
	revealURL := address(t, done, "hx-post", "/files/reveal")
	if revRes, _ := env.postStatus(revealURL, nil); revRes.StatusCode != http.StatusNoContent {
		t.Fatalf("reveal status = %d, want 204", revRes.StatusCode)
	}
	wantPaths := []string{
		filepath.Join(dlDir, "B-Portfolio.pdf"),
		filepath.Join(dlDir, "C-Resume.pdf"),
	}
	if len(h.reveals) != 1 || !slices.Equal(h.reveals[0], wantPaths) {
		t.Errorf("reveals = %#v, want [%v]", h.reveals, wantPaths)
	}
}

func TestDownloadAllPDFsClashReplaceAllIsBatchOnly(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/A.pdf": "%PDF-v2-A",
		"out/B.pdf": "%PDF-v2-B",
		"out/C.pdf": "%PDF-v2-C",
	}})
	dlDir := t.TempDir()
	writeFile(t, filepath.Join(dlDir, "A.pdf"), "OLD-A")
	writeFile(t, filepath.Join(dlDir, "B.pdf"), "OLD-B")
	writeFile(t, filepath.Join(dlDir, "C.pdf"), "OLD-C")

	h := &fakeHost{}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", h)

	// First batch clashes on A.pdf.
	res, clash := env.postStatus("/files/download-all?app=SWE%2Ffern", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(clash, "A.pdf") {
		t.Fatalf("first batch clash: status %d body %s", res.StatusCode, clash)
	}
	stepURL := address(t, clash, "hx-post", "/files/download-all/step")
	tok := hiddenInputValue(t, clash, "batch")

	// Replace all overwrites A.pdf, B.pdf and C.pdf in one step without prompting again.
	res, done := env.postStatus(stepURL, url.Values{"batch": {tok}, "action": {"replace_all"}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("replace_all status %d: %s", res.StatusCode, done)
	}
	plain := html.UnescapeString(done)
	if !strings.Contains(plain, "Replaced A.pdf, B.pdf, C.pdf") {
		t.Errorf("replace_all toast = %q, want Replaced A.pdf, B.pdf, C.pdf", plain)
	}
	for name, want := range map[string]string{"A.pdf": "%PDF-v2-A", "B.pdf": "%PDF-v2-B", "C.pdf": "%PDF-v2-C"} {
		if b, err := os.ReadFile(filepath.Join(dlDir, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q (%v), want %q", name, b, err, want)
		}
	}
	env.postStatus(address(t, done, "hx-post", "/files/reveal"), nil)
	wantAll := []string{
		filepath.Join(dlDir, "A.pdf"),
		filepath.Join(dlDir, "B.pdf"),
		filepath.Join(dlDir, "C.pdf"),
	}
	if len(h.reveals) != 1 || !slices.Equal(h.reveals[0], wantAll) {
		t.Errorf("reveal after replace_all = %#v, want [%v]", h.reveals, wantAll)
	}

	// A second Download all run afterwards MUST ask again on clash (batch-only scope).
	writeFile(t, filepath.Join(dlDir, "A.pdf"), "CUSTOM-AFTER")
	res, secondClash := env.postStatus("/files/download-all?app=SWE%2Ffern", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(secondClash, "File already exists") || !strings.Contains(secondClash, "A.pdf") {
		t.Fatalf("second Download all did not ask again after replace_all: status %d body %s", res.StatusCode, secondClash)
	}
	if b, _ := os.ReadFile(filepath.Join(dlDir, "A.pdf")); string(b) != "CUSTOM-AFTER" {
		t.Fatalf("second Download all silently overwrote A.pdf: %q", b)
	}
}

func TestDownloadAllPDFsClashStopKeepsEarlierCopies(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/A.pdf": "%PDF-A",
		"out/B.pdf": "%PDF-B",
		"out/C.pdf": "%PDF-C",
	}})
	dlDir := t.TempDir()
	writeFile(t, filepath.Join(dlDir, "B.pdf"), "EXISTING-B")

	h := &fakeHost{}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", h)

	// Copies A.pdf, then clashes on B.pdf.
	res, clash := env.postStatus("/files/download-all?app=SWE%2Ffern", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(clash, "B.pdf") {
		t.Fatalf("clash on B.pdf: status %d body %s", res.StatusCode, clash)
	}
	stepURL := address(t, clash, "hx-post", "/files/download-all/step")
	tok := hiddenInputValue(t, clash, "batch")

	// Stop keeps A.pdf, leaves B.pdf untouched, and does not copy C.pdf.
	res, stopped := env.postStatus(stepURL, url.Values{"batch": {tok}, "action": {"stop"}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("stop status %d: %s", res.StatusCode, stopped)
	}
	if b, err := os.ReadFile(filepath.Join(dlDir, "A.pdf")); err != nil || string(b) != "%PDF-A" {
		t.Errorf("A.pdf after stop = %q (%v), want %%PDF-A", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(dlDir, "B.pdf")); err != nil || string(b) != "EXISTING-B" {
		t.Errorf("B.pdf after stop = %q (%v), want EXISTING-B", b, err)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "C.pdf")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("C.pdf should not exist after stop, stat err = %v", err)
	}
	plain := html.UnescapeString(stopped)
	if !strings.Contains(plain, "Saved A.pdf") || !strings.Contains(plain, "Stopped") {
		t.Errorf("stop toast = %q, want Saved A.pdf and Stopped", plain)
	}
	env.postStatus(address(t, stopped, "hx-post", "/files/reveal"), nil)
	if len(h.reveals) != 1 || !slices.Equal(h.reveals[0], []string{filepath.Join(dlDir, "A.pdf")}) {
		t.Errorf("reveal after stop = %#v, want [A.pdf]", h.reveals)
	}

	// Stopping on the very first file (nothing copied yet) offers no Reveal button.
	res, clashFirst := env.postStatus("/files/download-all?app=SWE%2Ffern", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(clashFirst, "A.pdf") {
		t.Fatalf("first-file clash: status %d body %s", res.StatusCode, clashFirst)
	}
	tokFirst := hiddenInputValue(t, clashFirst, "batch")
	res, stoppedFirst := env.postStatus(address(t, clashFirst, "hx-post", "/files/download-all/step"), url.Values{"batch": {tokFirst}, "action": {"stop"}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("first-file stop status %d: %s", res.StatusCode, stoppedFirst)
	}
	if !strings.Contains(html.UnescapeString(stoppedFirst), "Stopped") || strings.Contains(stoppedFirst, "/files/reveal") {
		t.Errorf("first-file stop toast = %s, want Stopped with no Reveal", stoppedFirst)
	}
}

func TestDownloadAllPDFsErrorsAndForgedTokens(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{
		"out/A.pdf": "%PDF-A",
		"out/B.pdf": "%PDF-B",
		"out/C.pdf": "%PDF-C",
	}})

	// Missing Downloads folder reports error dialog and creates nothing.
	missingDir := filepath.Join(t.TempDir(), "missing")
	envMissing := startDownloads(t, root, "downloads = "+strconv.Quote(missingDir)+"\n", &fakeHost{})
	res, errDialog := envMissing.postStatus("/files/download-all?app=SWE%2Ffern", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(errDialog, "Can’t save to Downloads") || !strings.Contains(errDialog, "Choose folder…") {
		t.Fatalf("missing folder dialog: status %d body %s", res.StatusCode, errDialog)
	}
	assertNoInlineMarkup(t, "batch missing folder dialog", errDialog)
	if _, err := os.Stat(missingDir); !errors.Is(err, os.ErrNotExist) {
		t.Error("missing Downloads folder was created")
	}

	// Unwritable Downloads folder reports error dialog and leaves zero partial files.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		roDir := t.TempDir()
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) })

		envRO := startDownloads(t, root, "downloads = "+strconv.Quote(roDir)+"\n", &fakeHost{})
		res, roDialog := envRO.postStatus("/files/download-all?app=SWE%2Ffern", nil)
		if res.StatusCode != http.StatusOK || !strings.Contains(roDialog, "not writable") {
			t.Fatalf("unwritable folder dialog: status %d body %s", res.StatusCode, roDialog)
		}
		if names := files(t, roDir); len(names) != 0 {
			t.Errorf("unwritable folder left files: %v", names)
		}
	}
	t.Run("unwritable folder", func(t *testing.T) {
		testenv.SkipOnWindows(t, "Windows ignores a folder's permissions, which this uses to refuse the file (#533)")
	})

	// Mid-batch copy failure (source PDF replaced with a symlink after clash pause) leaves no partial file,
	// reports the error cleanly, keeps earlier copies with Reveal, and clears batch state.
	dlDir := t.TempDir()
	writeFile(t, filepath.Join(dlDir, "A.pdf"), "OLD-A")
	h := &fakeHost{}
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dlDir)+"\n", h)

	res, clash := env.postStatus("/files/download-all?app=SWE%2Ffern", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(clash, "A.pdf") {
		t.Fatalf("mid-batch setup clash: status %d body %s", res.StatusCode, clash)
	}
	stepURL := address(t, clash, "hx-post", "/files/download-all/step")
	tok := hiddenInputValue(t, clash, "batch")

	// Sabotage out/C.pdf by turning it into a symlink (OpenKept refuses links).
	cSrc := filepath.Join(root, "jobs", "SWE", "fern", "out", "C.pdf")
	if err := os.Remove(cSrc); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "jobs", "SWE", "fern", "meta.yml"), cSrc); err != nil {
		t.Fatal(err)
	}

	res, errToast := env.postStatus(stepURL, url.Values{"batch": {tok}, "action": {"replace"}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("mid-batch error status %d: %s", res.StatusCode, errToast)
	}
	plain := html.UnescapeString(errToast)
	if !strings.Contains(plain, "Could not save C.pdf") || !strings.Contains(plain, "Replaced A.pdf") || !strings.Contains(plain, "Saved B.pdf") {
		t.Errorf("mid-batch error toast = %q, want error for C.pdf plus saved/replaced summary", plain)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "C.pdf")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("failed C.pdf left a file behind: %v", err)
	}
	if gotFiles := files(t, dlDir); !slices.Equal(gotFiles, []string{"A.pdf", "B.pdf"}) {
		t.Errorf("Downloads files after mid-batch error = %v, want [A.pdf B.pdf]", gotFiles)
	}
	// Earlier saved files can still be revealed.
	env.postStatus(address(t, errToast, "hx-post", "/files/reveal"), nil)
	wantSaved := []string{filepath.Join(dlDir, "A.pdf"), filepath.Join(dlDir, "B.pdf")}
	if len(h.reveals) != 1 || !slices.Equal(h.reveals[0], wantSaved) {
		t.Errorf("reveal after mid-batch error = %#v, want [%v]", h.reveals, wantSaved)
	}

	// Forged/unknown batch tokens and invalid app IDs are rejected with 404.
	for _, forged := range []string{"", "forged-token", "../etc/passwd", tok} {
		res, _ := env.postStatus("/files/download-all/step", url.Values{"batch": {forged}, "action": {"skip"}})
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("POST /files/download-all/step batch=%q: status %d, want 404", forged, res.StatusCode)
		}
	}
	for _, badApp := range []string{"", "SWE/does-not-exist", "../outside"} {
		res, _ := env.postStatus("/files/download-all?app="+url.QueryEscape(badApp), nil)
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("POST /files/download-all?app=%q: status %d, want 404", badApp, res.StatusCode)
		}
	}

	// Invalid clash action on a live batch returns 400 and cleans up the batch.
	res, clashBadAction := env.postStatus("/files/download-all?app=SWE%2Ffern", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("bad-action setup clash: status %d", res.StatusCode)
	}
	badTok := hiddenInputValue(t, clashBadAction, "batch")
	if res, _ := env.postStatus("/files/download-all/step", url.Values{"batch": {badTok}, "action": {"bogus"}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid action status = %d, want 400", res.StatusCode)
	}
	if res, _ := env.postStatus("/files/download-all/step", url.Values{"batch": {badTok}, "action": {"skip"}}); res.StatusCode != http.StatusNotFound {
		t.Errorf("reusing token after invalid action status = %d, want 404", res.StatusCode)
	}
}

func TestNativeSQLiteDownloads(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	ws := openProduction(t, root)
	folder := filepath.Join(root, "jobs", restartID)
	const draft = "# Experience\n\nBuilt tools.\n"
	if err := ws.KeepingPrevious(nil).WriteDocument(folder, "resume.md", []byte(draft)); err != nil {
		t.Fatal(err)
	}
	if err := ws.UpdateOnboarding(store.OnboardingChange{Action: "import", Name: "original.txt", Original: []byte("Original source"), Text: "Draft"}, "Owner"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	env := startDownloads(t, root, "downloads = "+strconv.Quote(dir)+"\n", &fakeHost{})
	const history = "/files/history?app=SWE%2Ffern&name=resume.md"
	for _, tc := range []struct{ page, route, filename, prefix string }{
		{history, "/files/version?", "resume.md", draft},
		{history, "/files/word?", "Fern Systems Engineer Resume.docx", "PK"},
		{"/profile?view=onboarding", "/profile/onboarding/source?", "original.txt", "Original source"},
		{"/settings?page=backup-and-export", "/settings/export", "rolecall-export.zip", "PK"},
	} {
		t.Run(tc.filename, func(t *testing.T) {
			action := address(t, env.get(tc.page, ""), "hx-post", tc.route)
			_, saved := env.postStatus(action, nil)
			says(t, saved, "Saved "+tc.filename)
			if !strings.HasPrefix(restartFile(t, dir, tc.filename), tc.prefix) {
				t.Fatalf("unexpected download content for %s", tc.filename)
			}
			_, clash := env.postStatus(action, nil)
			says(t, clash, "already exists", "Skip", "Replace")
		})
	}
}
