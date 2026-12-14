package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"sync"
)

const (
	tokenParam = "t"
	// postTokenHeader carries the page's token on a POST. The layout makes htmx send it. A
	// page on another origin cannot set it: the browser asks this server first (CORS), and
	// this server never agrees.
	postTokenHeader = "X-Rolecall-Token"
	maxBodyBytes    = 1 << 20
)

// contentPolicy lets a page load only this server's own files, run no inline script or
// style, and appear in no frame.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
	"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

const (
	wrongHost    = "This address is not rolecall's. Open the link rolecall printed in the terminal."
	wrongMethod  = "rolecall answers GET and POST only."
	wrongToken   = "This link does not work, or was already used. Open the link rolecall printed in the terminal."
	notSignedIn  = "Open the link rolecall printed in the terminal. It starts with http://127.0.0.1 and ends with a token."
	wrongOrigin  = "Refused: this change was not sent by a rolecall page."
	stalePageMsg = "Refused: this page is from another run of rolecall. Reload it and try again."
)

// gate decides which requests reach the Desktop app. It holds one run's secrets, in
// memory only, so nothing it gave out works once the process ends.
//
// What it defends against: a web page open in the Owner's browser (cross-site requests,
// DNS rebinding, framing), and another user of this machine, who can connect to the port
// and read the arguments of running programs.
//
// What it cannot: browsers do not keep cookies apart by port, so a server another user
// runs on 127.0.0.1 receives the session cookie if the Owner visits it, and could then
// use it here until this run ends. SameSite does not help, since every port on 127.0.0.1
// is one site.
type gate struct {
	host       string // "127.0.0.1:PORT", the only Host answered
	token      string // in the printed link; the other secrets derive from it
	session    string // the cookie's value
	postToken  string // in each page, sent back with a POST
	cookieName string

	mu           sync.Mutex
	browserToken string // works once, then is empty
}

func newGate(host string) *gate {
	token := rand.Text()
	// The port keeps two runs open at once from overwriting each other's cookie.
	_, port, _ := net.SplitHostPort(host)
	return &gate{
		host:       host,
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

func (g *gate) newBrowserToken() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.browserToken = rand.Text()
	return g.browserToken
}

// useToken reports whether a link's token is good, and uses up the browser's.
func (g *gate) useToken(given string) bool {
	if sameSecret(given, g.token) {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.browserToken == "" || !sameSecret(given, g.browserToken) {
		return false
	}
	g.browserToken = ""
	return true
}

// sameSecret compares in constant time, so a wrong guess does not show how close it was.
func sameSecret(given, want string) bool {
	return subtle.ConstantTimeCompare([]byte(given), []byte(want)) == 1
}

// protect puts every check in front of next. Nothing, static files included, is served
// before the Host and the session are right.
func (g *gate) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header())
		if r.Host != g.host {
			http.Error(w, wrongHost, http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, HEAD, POST")
			http.Error(w, wrongMethod, http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.Query().Has(tokenParam) {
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
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// signIn swaps a link's token for the session cookie and redirects to the plain address,
// so the token does not stay in the address bar or the page's own history entry.
func (g *gate) signIn(w http.ResponseWriter, r *http.Request) {
	if !g.useToken(r.URL.Query().Get(tokenParam)) {
		http.Error(w, wrongToken, http.StatusUnauthorized)
		return
	}
	// Not Secure: this is plain HTTP on loopback, and Safari would drop the cookie. No
	// Domain and no expiry: it is for this host only, and the browser forgets it on exit.
	http.SetCookie(w, &http.Cookie{
		Name:     g.cookieName,
		Value:    g.session,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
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
