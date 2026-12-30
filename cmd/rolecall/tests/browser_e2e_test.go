package main_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// pageToken is the POST token a signed-in page gives htmx.
var pageToken = regexp.MustCompile(`"X-Rolecall-Token":"([0-9a-f]{64})"`)

// Browser mode end to end, over real HTTP to the real binary: the printed link signs in
// once and loads the page, a write with the page's token is made, and one without it is
// refused and leaves nothing behind.
func TestBrowserModeSignsInOnceAndGuardsWrites(t *testing.T) {
	binary := buildRolecall(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--browser", "--no-open", "--dir", legacyWorkspace(t))
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	link, ok := strings.CutPrefix(strings.TrimSpace(line), "Rolecall is at ")
	if err != nil || !ok {
		t.Fatalf("browser mode printed %q: %v", line, err)
	}
	signIn, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	origin := signIn.Scheme + "://" + signIn.Host
	base := strings.TrimSuffix(signIn.Path, "/")

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Jar: jar}
	send := func(client *http.Client, method, target string, form url.Values, header map[string]string) (int, string) {
		t.Helper()
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequestWithContext(ctx, method, target, body)
		if err != nil {
			t.Fatal(err)
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, target, err)
		}
		defer func() { _ = res.Body.Close() }()
		text, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(text)
	}

	// The link answers with a page that moves the browser on to the plain address.
	if status, _ := send(browser, http.MethodGet, link, nil, nil); status != http.StatusOK {
		t.Fatalf("sign-in: status %d, want 200", status)
	}
	if status, _ := send(&http.Client{}, http.MethodGet, link, nil, nil); status != http.StatusUnauthorized {
		t.Errorf("the link used again: status %d, want 401", status)
	}
	if status, _ := send(&http.Client{}, http.MethodGet, origin+base+"/", nil, nil); status != http.StatusUnauthorized {
		t.Errorf("the page without the session cookie: status %d, want 401", status)
	}
	status, page := send(browser, http.MethodGet, origin+base+"/", nil, nil)
	match := pageToken.FindStringSubmatch(page)
	if status != http.StatusOK || match == nil {
		t.Fatalf("the page after sign-in: status %d, token found %v; want 200 and the signed-in page", status, match != nil)
	}

	addTrack := origin + base + "/settings/track/add"
	if status, _ := send(browser, http.MethodPost, addTrack, url.Values{"name": {"Forgery"}}, map[string]string{"Origin": origin}); status != http.StatusForbidden {
		t.Errorf("a write without the page's token: status %d, want 403", status)
	}
	status, _ = send(browser, http.MethodPost, addTrack, url.Values{"name": {"Robotics"}}, map[string]string{"Origin": origin, "X-Rolecall-Token": match[1]})
	if status != http.StatusOK {
		t.Errorf("a write with the page's token: status %d, want 200", status)
	}
	_, settings := send(browser, http.MethodGet, origin+base+"/settings", nil, nil)
	if !strings.Contains(settings, "Robotics") || strings.Contains(settings, "Forgery") {
		t.Errorf("Settings after both writes: Robotics shown %v, Forgery shown %v; want only the token's write made",
			strings.Contains(settings, "Robotics"), strings.Contains(settings, "Forgery"))
	}
}
