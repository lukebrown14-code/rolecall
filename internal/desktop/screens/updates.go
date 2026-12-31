package screens

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
)

const (
	releaseList     = "https://api.github.com/repos/lukebrown14-code/rolecall/releases?per_page=100"
	autoCheckKey    = "automatic_update_checks"
	lastCheckKey    = "last_automatic_update_check"
	checkInterval   = 24 * time.Hour
	updateTimeout   = 8 * time.Second
	maxReleaseSize  = 8 << 20
	releasePageSize = 100
)

// WithUpdates supplies the running version and enables the update controls. An empty
// endpoint uses GitHub. Screen tests pass a local fake release endpoint.
func WithUpdates(version, endpoint string) Option {
	return func(c *config) {
		c.updates = &updateChecks{version: version, endpoint: cmp.Or(endpoint, releaseList)}
	}
}

// UpdateInstaller is how this kind of install takes an update (ADR-0026).
type UpdateInstaller struct {
	// Keys are the public halves of the keys this project may sign a release with. One
	// signature from any of them is enough. Tests supply their own keys; installed copies
	// use the built-in keys when this list is empty.
	Keys []ed25519.PublicKey
	// File is the name of the release file this install takes.
	File string
	// Checked, when a test sets it, runs once for each update that passes its check: after the
	// last read that the check relies on, and before anything opens or reads the file again
	// for the installer. Every byte the update keeps in a file must be written and flushed
	// before it runs, and none written after. It is nil in production.
	//
	// Another program could change the file at this moment, so the tests change it here. They
	// cannot see all of this, so whoever writes or reviews the update (#554) must check that:
	//   - it is called at exactly this point, and not later;
	//   - no copy is made or finished after it, even one that is removed again at once;
	//   - no copy is kept where the tests do not look: outside the home, temporary, cache and
	//     Workspace folders, unless Linux shows it open, or in another program;
	//   - no copy is kept in a form they cannot read, such as compressed, encrypted or inside
	//     another file. They report a new file over 64 KiB that they do not recognise, but not
	//     a smaller one, nor one in or beside the Workspace;
	//   - no copy has the name of the Workspace's database, which they never open.
	Checked func()
	// Install gives the installer the checked update, and returns nil once the installer has
	// taken over. Reading update gives the bytes that were checked, or fails: a file changed
	// since the check is never read to its end without an error. An Install that has not read
	// all of update without an error installs nothing.
	Install func(ctx context.Context, update io.Reader) error
}

// WithUpdateInstaller supplies the package and the handoff for this kind of install.
func WithUpdateInstaller(i UpdateInstaller) Option {
	return func(c *config) { c.updateInstaller = &i }
}

type updateChecks struct {
	version, endpoint string
	mu                sync.RWMutex
	available         releaseInfo
	preparing         sync.Mutex
	settings          string
}

type releaseInfo struct {
	Tag      string
	Security bool
	Assets   []releaseAsset
	Notes    []releaseNote
	Limited  bool
}

var releaseVersion = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// newerRelease compares the numeric parts of a finished release to the current build.
// A finished release also supersedes a preview of that same version.
func newerRelease(tag, current string) (bool, error) {
	next := releaseVersion.FindStringSubmatch(tag)
	now := releaseVersion.FindStringSubmatch(current)
	if next == nil || next[4] != "" || now == nil || len(tag) > 120 {
		return false, errors.New("cannot compare release versions")
	}
	for i := 1; i <= 3; i++ {
		if n := cmp.Compare(len(next[i]), len(now[i])); n != 0 {
			return n > 0, nil
		}
		if n := strings.Compare(next[i], now[i]); n != 0 {
			return n > 0, nil
		}
	}
	return now[4] != "", nil
}

// The release notes mark security updates with a standalone **Security update** line.
func securityRelease(body string) bool {
	for line := range strings.SplitSeq(body, "\n") {
		if strings.TrimSpace(line) == "**Security update**" {
			return true
		}
	}
	return false
}

// Use the environment proxy when configured. Release requests carry no
// cookies or Owner data and never follow redirects.
var releaseClient = &http.Client{
	Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment},
	Timeout:       updateTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (u *updateChecks) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Rolecall")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := releaseClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("release check did not succeed")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxReleaseSize {
		return nil, errors.New("release response too large")
	}
	return data, nil
}

func (u *updateChecks) parseReleases(data []byte) (releaseInfo, error) {
	type publishedRelease struct {
		Tag        string         `json:"tag_name"`
		Body       string         `json:"body"`
		Published  time.Time      `json:"published_at"`
		Draft      bool           `json:"draft"`
		Prerelease bool           `json:"prerelease"`
		Assets     []releaseAsset `json:"assets"`
	}
	var published []publishedRelease
	// An explicit endpoint can also serve GitHub's single-release response.
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		var latest publishedRelease
		if err := json.Unmarshal(data, &latest); err != nil {
			return releaseInfo{}, err
		}
		if latest.Draft || latest.Prerelease {
			return releaseInfo{}, errors.New("release is unfinished")
		}
		published = []publishedRelease{latest}
	} else if err := json.Unmarshal(data, &published); err != nil {
		return releaseInfo{}, err
	}
	if !releaseVersion.MatchString(u.version) {
		return releaseInfo{}, errors.New("cannot compare release versions")
	}
	var found releaseInfo
	oldestNewer := len(published) >= releasePageSize
	for _, release := range published {
		if release.Draft || release.Prerelease {
			continue
		}
		newer, err := newerRelease(release.Tag, u.version)
		if err != nil {
			if len(published) == 1 {
				return releaseInfo{}, err
			}
			continue
		}
		oldestNewer = oldestNewer && newer
		if newer {
			newest, _ := newerRelease(release.Tag, found.Tag)
			if found.Tag == "" || newest {
				found.Tag, found.Assets = release.Tag, release.Assets
			}
			security := securityRelease(release.Body)
			found.Security = found.Security || security
			found.Notes = append(found.Notes, makeReleaseNote(release.Tag, release.Body, release.Published, security))
		}
	}
	slices.SortStableFunc(found.Notes, func(a, b releaseNote) int {
		if newer, _ := newerRelease(a.Tag, b.Tag); newer {
			return -1
		}
		if newer, _ := newerRelease(b.Tag, a.Tag); newer {
			return 1
		}
		return 0
	})
	found.Limited = oldestNewer
	return found, nil
}

func (u *updateChecks) check(ctx context.Context) (releaseInfo, error) {
	data, err := u.fetch(ctx)
	if err != nil {
		return releaseInfo{}, err
	}
	found, err := u.parseReleases(data)
	if err != nil {
		return releaseInfo{}, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.available = found
	if u.settings != "" {
		if found.Tag == "" {
			data = []byte("[]")
		}
		_ = configfile.SaveUpdateOffer(u.settings, data)
	}
	return found, nil
}

// Keep the consent read and daily reservation together across servers in this process.
var autoCheckMu sync.Mutex

func (s *Server) reserveUpdateCheck() bool {
	m := s.cfg.machine
	if m == nil || m.Read == nil || m.Path == "" {
		return false
	}
	autoCheckMu.Lock()
	defer autoCheckMu.Unlock()
	cfg, err := m.Read()
	if (err != nil && !errors.Is(err, configfile.ErrNoWorkspace)) || cfg.AutomaticUpdates == nil || !*cfg.AutomaticUpdates {
		return false
	}
	now := time.Now()
	if s.cfg.now != nil {
		now = s.cfg.now()
	}
	last, err := time.Parse(time.RFC3339Nano, cfg.LastUpdateCheck)
	if elapsed := now.Sub(last); err == nil && elapsed >= 0 && elapsed < checkInterval {
		return false
	}
	// Save the attempt before the request, so failures are subject to the same limit.
	exposed, err := configfile.Patch(m.Path, lastCheckKey, now.UTC().Format(time.RFC3339Nano))
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.app != nil {
		s.app.workspace.NoteSettingsPrivacy(exposed)
	}
	return err == nil
}

func (s *Server) checkOnOpen(ctx context.Context) {
	_, err := s.updates.check(ctx)
	if err == nil {
		s.refreshUpdateNotice()
	}
}

func (s *Server) refreshUpdateNotice() {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.app != nil {
		s.app.hub.broadcast(fullRefresh)
	}
}

func (r releaseInfo) DisplayVersion() string { return strings.TrimPrefix(r.Tag, "v") }

func (v updateView) DisplayVersion() string { return strings.TrimPrefix(v.Version, "v") }

type updateView struct {
	Version                 string
	Ask, Automatic, CanSave bool
	Available               releaseInfo
	Result, Receipt         string
	OOB                     bool
}

func (a *app) updateView() *updateView {
	if a.server == nil || a.server.updates == nil {
		return nil
	}
	u := a.server.updates
	u.mu.RLock()
	view := &updateView{Version: u.version, Available: u.available}
	u.mu.RUnlock()
	view.Receipt = a.updateNoticeReceipt(view.Available)
	if a.machine != nil && a.machine.Path != "" && a.machine.Read != nil {
		cfg, err := a.machineConfig()
		if err == nil {
			view.CanSave = true
			view.Ask = cfg.AutomaticUpdates == nil
			view.Automatic = !view.Ask && *cfg.AutomaticUpdates
		}
	}
	return view
}

func (a *app) updateRoutes(r router, t *template.Template) {
	if a.server == nil || a.server.updates == nil {
		return
	}
	r.post("/updates/install", func(w http.ResponseWriter, req *http.Request) {
		// A slow connection may take longer than the normal page deadline.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(prepareTimeout + time.Minute))
		err := a.prepareUpdate(req.Context())
		answer := updateInstallAnswer{Message: "The update was checked and handed to the installer."}
		if err != nil {
			answer = updateInstallAnswer{Message: err.Error(), Retry: a.server.cfg.updateInstaller != nil}
		}
		draw(w, t, "update-install-answer", answer)
	})
	r.get("/updates/notice", func(w http.ResponseWriter, _ *http.Request) {
		draw(w, t, "update-refresh", a.updateView())
	})
	a.updateCardRoutes(r, t)
	r.post("/settings/updates/check", func(w http.ResponseWriter, req *http.Request) {
		found, err := a.server.updates.check(req.Context())
		view := a.updateView()
		switch {
		case err != nil:
			view.Result = "Could not check for updates. Try again."
		default:
			if found.Tag == "" {
				view.Result = "Rolecall is up to date."
			}
			a.server.refreshUpdateNotice()
		}
		view.OOB = true
		draw(w, t, "update-answer", view)
	})
	r.post("/settings/updates/choice", func(w http.ResponseWriter, req *http.Request) {
		choice := req.FormValue("automatic")
		if !a.updateView().CanSave || (choice != "on" && choice != "off") {
			http.Error(w, "Could not save your update choice.", http.StatusBadRequest)
			return
		}
		autoCheckMu.Lock()
		exposed, err := configfile.Patch(a.machine.Path, autoCheckKey, choice == "on")
		autoCheckMu.Unlock()
		if err != nil {
			draw(w, t, "feedback", feedback{Message: "Could not save your update choice."})
			return
		}
		a.workspace.NoteSettingsPrivacy(exposed)
		view := a.updateView()
		view.OOB = true
		if req.FormValue("from") == "settings" {
			draw(w, t, "update-answer", view)
			return
		}
		draw(w, t, "update-notice", view)
	})
}

// Restore through the same validation as an HTTP response. Once installed, clear the
// cache so a later downgrade cannot bring that offer back.
func (s *Server) restoreUpdateOffer() {
	if s.updates == nil || s.cfg.machine == nil || s.cfg.machine.Path == "" {
		return
	}
	u := s.updates
	u.settings = s.cfg.machine.Path
	data, err := configfile.ReadUpdateOffer(u.settings, maxReleaseSize+1)
	if err != nil || len(data) > maxReleaseSize {
		return
	}
	found, err := u.parseReleases(data)
	if err != nil {
		return
	}
	u.available = found
	if found.Tag == "" && !bytes.Equal(data, []byte("[]")) {
		_ = configfile.SaveUpdateOffer(u.settings, []byte("[]"))
	}
}
