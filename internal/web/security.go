package web

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	tokenParam = "t"
	// postTokenHeader carries the page's token on a POST. The layout makes htmx send it. A
	// page on another origin cannot set it: the browser asks this server first (CORS), and
	// this server never agrees.
	postTokenHeader = "X-Rolecall-Token"
	maxBodyBytes    = 1 << 20

	browserFileName = "open-rolecall.html"
	browserFileMode = 0o600
)

// contentPolicy lets a page load only this server's own files, run no inline script or
// style, and appear in no frame.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
	"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

const (
	wrongHost    = "This address is not rolecall's. Open the link rolecall printed in the terminal."
	wrongPath    = "There is nothing at this address. Open the link rolecall printed in the terminal."
	wrongMethod  = "rolecall answers GET and POST only."
	wrongToken   = "This link does not work, or was already used. Open the link rolecall printed in the terminal."
	notSignedIn  = "Open the link rolecall printed in the terminal. It starts with http://127.0.0.1 and ends with a token."
	wrongOrigin  = "Refused: this change was not sent by a rolecall page."
	stalePageMsg = "Refused: this page is from another run of rolecall. Reload it and try again."
)

// gate decides which requests reach the Desktop app. It holds one run's secrets, in
// memory only, so nothing it gave out works once the process ends.
//
// What it defends against:
//   - A web page open in the Owner's browser: cross-site requests, DNS rebinding, framing.
//   - Another user of this machine, who can connect to the port and read the arguments of
//     running programs. No secret is ever an argument: the program that opens the browser
//     gets the address of a private file that holds a link (browserFile).
//   - A server another user runs on another port of 127.0.0.1. Browsers do not keep
//     cookies apart by port, and SameSite counts every port as one site, so the cookie's
//     Path is this run's random one: a browser sends the cookie nowhere else, and the
//     Referrer-Policy tells no other origin the path.
//
// What it cannot: anything that runs as the Owner can read the Owner's files, terminal
// and browser.
type gate struct {
	host       string // "127.0.0.1:PORT", the only Host answered
	base       string // "/RANDOM", which every address starts with; tells nothing of the token
	token      string // in the printed link; the session and postToken derive from it
	session    string // the cookie's value
	postToken  string // in each page, sent back with a POST
	cookieName string

	mu          sync.Mutex
	browser     browserLink
	windowToken string // single-use in-memory token for the native desktop window
}

// browserLink is what the program that opens the browser was given: a token that works
// once, and the private folder of the page that holds it. Zero when there is none.
type browserLink struct{ token, folder string }

// movePage takes the browser on to the address it is drawn with. It needs no script, so
// it works in a file and under contentPolicy, and a browser that moves on at once keeps no
// history entry for it. The link is for a browser set not to move on by itself.
var movePage = template.Must(template.ParseFS(templateFiles, "templates/move.html"))

func newGate(host string) *gate {
	token := rand.Text()
	// The port keeps two runs open at once from overwriting each other's cookie.
	_, port, _ := net.SplitHostPort(host)
	return &gate{
		host:       host,
		base:       "/" + rand.Text(),
		token:      token,
		session:    derive(token, "session"),
		postToken:  derive(token, "post"),
		cookieName: "rolecall-" + port,
	}
}

// derive makes a secret that is checked against the token but does not reveal it, so a
// leaked cookie or page gives away neither the link nor the other secrets.
func derive(token, use string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(use))
	return hex.EncodeToString(mac.Sum(nil))
}

// link is the address that signs a browser in with token.
func (g *gate) link(token string) string {
	u := url.URL{Scheme: "http", Host: g.host, Path: g.base + "/", RawQuery: url.Values{tokenParam: {token}}.Encode()}
	return u.String()
}

// browserFile writes a page only the Owner can read, which moves on to a link with a token
// of its own. The page goes when its token is used, and in dropLinks.
func (g *gate) browserFile() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dropBrowserLocked()
	token := rand.Text()
	var content bytes.Buffer
	if err := movePage.Execute(&content, g.link(token)); err != nil {
		return "", err
	}
	folder, err := os.MkdirTemp("", "rolecall-") // only the Owner can enter it
	if err != nil {
		return "", err
	}
	g.browser = browserLink{token: token, folder: folder}
	file := filepath.Join(folder, browserFileName)
	if err := os.WriteFile(file, content.Bytes(), browserFileMode); err != nil {
		g.dropBrowserLocked()
		return "", err
	}
	return file, nil
}

// windowLink mints a single-use sign-in link in memory for the native desktop window,
// writing nothing to disk. Calling it again replaces any previous unused window token.
func (g *gate) windowLink() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	token := rand.Text()
	g.windowToken = token
	return g.link(token)
}

// dropLinks ends every single-use sign-in link: the browser file is removed and both
// single-use tokens stop working.
func (g *gate) dropLinks() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dropBrowserLocked()
	g.windowToken = ""
}

func (g *gate) dropBrowserLocked() {
	if g.browser.folder != "" {
		_ = os.RemoveAll(g.browser.folder) // if it stays, its token is worthless and only the Owner can read it
	}
	g.browser = browserLink{}
}

// useToken reports whether a link's token is good, and consumes any single-use token.
func (g *gate) useToken(given string) bool {
	if sameSecret(given, g.token) {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.windowToken != "" && sameSecret(given, g.windowToken) {
		g.windowToken = ""
		return true
	}
	if g.browser.token != "" && sameSecret(given, g.browser.token) {
		g.dropBrowserLocked()
		return true
	}
	return false
}

// sameSecret compares in constant time, so a wrong guess does not show how close it was.
func sameSecret(given, want string) bool {
	return subtle.ConstantTimeCompare([]byte(given), []byte(want)) == 1
}

// protect puts every check in front of next. Nothing, static files included, is served
// before the Host, the path and the session are right.
func (g *gate) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header())
		if r.Host != g.host {
			http.Error(w, wrongHost, http.StatusForbidden)
			return
		}
		if !g.inside(r.URL.Path) {
			http.Error(w, wrongPath, http.StatusNotFound)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, HEAD, POST")
			http.Error(w, wrongMethod, http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == g.base+"/" && r.URL.Query().Has(tokenParam) {
			g.signIn(w, r)
			return
		}
		if !g.signedIn(r) {
			http.Error(w, notSignedIn, http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			// A browser always names the origin of a POST, port included, so this also stops
			// a page from another server on 127.0.0.1, which the cookie's SameSite does not.
			if r.Header.Get("Origin") != "http://"+g.host {
				http.Error(w, wrongOrigin, http.StatusForbidden)
				return
			}
			if !sameSecret(r.Header.Get(postTokenHeader), g.postToken) {
				http.Error(w, stalePageMsg, http.StatusForbidden)
				return
			}
			limit := int64(maxBodyBytes)
			if r.URL.Path == g.base+onboardingImportPath || r.URL.Path == g.base+attachPath || r.URL.Path == g.base+profileCVAttachPath {
				limit = maxUploadBytes // the POSTs that carry a file
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

// inside reports whether a path is under this run's random one.
func (g *gate) inside(path string) bool {
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return sameSecret("/"+first, g.base)
}

// signIn swaps a link's token for the session cookie, and answers with a page that moves
// on to the plain address, so the token does not stay in the address bar or the tab's
// history. It is a page and not a redirect because a browser withholds a SameSite=Strict
// cookie from every step of a navigation that another site or a file began. The page
// begins a new one, from here.
func (g *gate) signIn(w http.ResponseWriter, r *http.Request) {
	if !g.useToken(r.URL.Query().Get(tokenParam)) {
		http.Error(w, wrongToken, http.StatusUnauthorized)
		return
	}
	var content bytes.Buffer
	if err := movePage.Execute(&content, g.base+"/"); err != nil {
		http.Error(w, cannotDraw, http.StatusInternalServerError)
		return
	}
	// Not Secure: this is plain HTTP on loopback, and Safari would drop the cookie. No
	// Domain and no expiry: it is for this host only, and the browser forgets it on exit.
	http.SetCookie(w, &http.Cookie{
		Name:     g.cookieName,
		Value:    g.session,
		Path:     g.base,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	// This page's own address holds the token, so the next request must not name it.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", htmlType)
	_, _ = content.WriteTo(w) // an error here means the browser has gone
}

// signedIn looks at every cookie of the name: another server on 127.0.0.1 can set one
// too, and that must not sign the Owner out.
func (g *gate) signedIn(r *http.Request) bool {
	for _, c := range r.CookiesNamed(g.cookieName) {
		if sameSecret(c.Value, g.session) {
			return true
		}
	}
	return false
}

func setSecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", contentPolicy)
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	// Other origins, other ports on 127.0.0.1 included, get no address, cannot load
	// anything from here, and keep no handle on a window they opened here.
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	// Pages hold the Owner's data, so the browser writes none of them to its disk cache.
	h.Set("Cache-Control", "no-store")
}
