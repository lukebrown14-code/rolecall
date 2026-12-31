package screens

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	maxUpdateChecksumsSize = 1 << 20
	prepareTimeout         = 15 * time.Minute
	maxUpdateBytes         = 1 << 30
	maxUpdateHops          = 10
	checksumsName          = "checksums.txt"
	signatureName          = "checksums.txt.sig"
	updateHTTP             = "http"
	updateHTTPS            = "https"
)

// The Owner fills these slots with the raw public keys. Empty slots trust no signatures.
// Ship both public keys before switching the release signer when rotating a key.
var updatePublicKeys = [2]ed25519.PublicKey{}

var (
	errUpdateKey          = errors.New("This copy of Rolecall has no release signing key. It cannot verify or install updates.")
	errUpdateProof        = errors.New("Rolecall could not prove that this update is genuine. The update stopped.")
	errReleaseFileMissing = errors.New("release file is missing")
	errUpdateDownload     = errors.New("The update could not finish downloading. Check your internet connection and try again.")
	errUpdateAddress      = errors.New("Rolecall stopped the download because the release sent it to an insecure address.")
	errUpdateSize         = errors.New("The download was a different size than the release listed. Rolecall stopped the update.")
	errUpdateStopped      = errors.New("The update stopped or took too long. Open Rolecall and try again.")
)

type updateInstallAnswer struct {
	Message string
	Retry   bool
}

type releaseAsset struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Size  int64  `json:"size"`
	URL   string `json:"browser_download_url"`
}

func (r releaseInfo) asset(name string, maximum int64) (releaseAsset, bool) {
	var selected releaseAsset
	for _, asset := range r.Assets {
		if asset.Name != name {
			continue
		}
		if selected.Name != "" || asset.State != "uploaded" || asset.Size <= 0 || asset.Size > maximum || asset.URL == "" {
			return releaseAsset{}, false
		}
		selected = asset
	}
	return selected, selected.Name != ""
}

func (a *app) prepareUpdate(request context.Context) (err error) {
	s, u := a.server, a.server.updates
	if !u.preparing.TryLock() {
		return errors.New("An update is already being prepared. Try again when it finishes.")
	}
	defer u.preparing.Unlock()
	ctx, cancel := context.WithTimeout(request, prepareTimeout)
	defer cancel()
	stop := context.AfterFunc(s.updateContext, cancel)
	defer stop()
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = errUpdateStopped
		}
	}()

	keys := updatePublicKeys[:]
	installer := s.cfg.updateInstaller
	if installer != nil && len(installer.Keys) > 0 {
		keys = installer.Keys
	}
	hasKey := false
	for _, key := range keys {
		hasKey = hasKey || len(key) == ed25519.PublicKeySize
	}
	if !hasKey {
		return errUpdateKey
	}
	if installer == nil || installer.Install == nil || installer.File == "" {
		return errors.New("This copy of Rolecall cannot install an update from inside the app.")
	}
	u.mu.RLock()
	offered := u.available.Tag
	u.mu.RUnlock()
	if offered == "" {
		return errors.New("No newer release is ready. Check for updates first.")
	}
	lease, err := holdUpdateHandoff(a.workspace.Root())
	if err != nil {
		return err
	}
	_ = lease.Close()

	// Recheck the exact release the Owner was offered. In particular, a stale notice
	// cannot install a different version, an unfinished release or an older build.
	data, err := u.fetch(ctx)
	var found releaseInfo
	if err == nil {
		found, err = u.parseReleases(data)
	}
	if err != nil {
		return errors.New("Rolecall could not confirm which update is ready to download. Check for updates and try again.")
	}
	if found.Tag != offered {
		return errors.New("The available version changed. Check for updates and review it before trying again.")
	}
	stage, err := openUpdateStage()
	if err != nil {
		return err
	}
	defer func() {
		a.workspace.NotePrivacy(private.Note("The folder that Rolecall downloads updates to", stage.exposed), private.CannotLimit(stage.exposed))
		stage.close()
	}()

	backup, err := a.workspace.BackupForUpdate(ctx)
	if err != nil {
		return updateBackupProblem(a.workspace.Root(), err)
	}
	client := updateDownloadClient(u.endpoint)
	sum, err := signedUpdateSum(ctx, client, found, installer.File, keys)
	if err != nil {
		return err
	}
	asset, ok := found.asset(installer.File, maxUpdateBytes)
	if !ok {
		return errors.New("This release has no usable download for your copy of Rolecall.")
	}
	file, err := stage.download(ctx, client, asset)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	update, err := verifyStagedUpdate(ctx, file, asset.Size, sum)
	if err != nil {
		return err
	}
	// This is the last read used to prove the staged file matches the signed release.
	// From here the reader authenticates each chunk before releasing it to Install.
	if installer.Checked != nil {
		installer.Checked()
	}

	lease, err = holdUpdateHandoff(a.workspace.Root())
	if err != nil {
		return err
	}
	defer func() { _ = lease.Close() }()
	if ctx.Err() != nil || s.updateContext.Err() != nil {
		return errUpdateStopped
	}
	s.mu.RLock()
	active := s.app == a
	s.mu.RUnlock()
	if !active {
		return errors.New("The Workspace changed while Rolecall was preparing the update. Check for updates and try again.")
	}
	if err := installer.Install(ctx, update); update.failure != nil {
		return update.failure
	} else if err != nil || !update.complete() {
		return errors.New("The installer could not take the full update. Your current copy of Rolecall is still available.")
	}
	backup.HandedOver(context.WithoutCancel(ctx))
	return nil
}

func updateBackupProblem(root string, err error) error {
	parent := filepath.Dir(root)
	separator := string(filepath.Separator)
	paths := []string{root + separator, "", root, "the Workspace"}
	if filepath.Dir(parent) != parent {
		paths = append(paths, parent+separator, "", parent, "the folder beside the Workspace")
	}
	reason := strings.NewReplacer(paths...).Replace(err.Error())
	return errors.New("Rolecall could not save a backup beside your Workspace. " + store.DisplayText(reason))
}

func holdUpdateHandoff(path string) (*os.File, error) {
	lease, err := store.HoldWorkspaceUpdateUse(path, true)
	if err == nil {
		return lease, nil
	}
	if errors.Is(err, store.ErrUpdateInUse) {
		// A shared probe can coexist with AI clients, but not an exclusive handoff.
		shared, probeErr := store.HoldWorkspaceUpdateUse(path, false)
		switch {
		case errors.Is(probeErr, store.ErrUpdateInUse):
			return nil, errors.New("Another copy of Rolecall is handing an update to the installer. Try again when it finishes.")
		case probeErr == nil:
			_ = shared.Close()
			return nil, errors.New("Close your AI client before updating Rolecall, then choose Try again.")
		}
	}
	return nil, errors.New("Rolecall could not check whether an AI client is open. Check that your Workspace folder allows file locks.")
}

// GitHub serves release assets through redirects. Only the explicitly configured loopback
// stand-in may use HTTP, and only on its own origin. Every other download hop requires HTTPS.
type updateDownloads struct {
	client   *http.Client
	loopback string
}

func updateDownloadClient(endpoint string) *updateDownloads {
	d := &updateDownloads{}
	if u, err := url.Parse(endpoint); err == nil && u.Scheme == updateHTTP {
		if ip := net.ParseIP(u.Hostname()); ip != nil && ip.IsLoopback() {
			d.loopback = u.Host
		}
	}
	d.client = &http.Client{
		Transport: releaseClient.Transport,
		CheckRedirect: func(req *http.Request, from []*http.Request) error {
			if !d.safe(req.URL) || (from[len(from)-1].URL.Scheme == updateHTTPS && req.URL.Scheme != updateHTTPS) {
				return errUpdateAddress
			}
			if len(from) >= maxUpdateHops {
				return http.ErrUseLastResponse
			}
			req.Header.Del("Referer")
			return nil
		},
	}
	return d
}

func (d *updateDownloads) safe(u *url.URL) bool {
	return u.User == nil && u.Hostname() != "" &&
		(u.Scheme == updateHTTPS || (u.Scheme == updateHTTP && u.Host == d.loopback))
}

func (d *updateDownloads) open(ctx context.Context, asset releaseAsset) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil || !d.safe(req.URL) {
		return nil, errUpdateAddress
	}
	req.Header.Set("User-Agent", "Rolecall")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := d.client.Do(req)
	switch {
	case errors.Is(err, errUpdateAddress):
		return nil, errUpdateAddress
	case err != nil:
		return nil, errUpdateDownload
	case resp.StatusCode == http.StatusNotFound:
		_ = resp.Body.Close()
		return nil, errReleaseFileMissing
	case resp.StatusCode != http.StatusOK:
		_ = resp.Body.Close()
		return nil, errUpdateDownload
	case resp.ContentLength >= 0 && resp.ContentLength != asset.Size:
		_ = resp.Body.Close()
		return nil, errUpdateSize
	default:
		return resp.Body, nil
	}
}

func (d *updateDownloads) smallFile(ctx context.Context, release releaseInfo, name string, limit int64) ([]byte, error) {
	asset, ok := release.asset(name, limit)
	if !ok {
		return nil, errUpdateProof
	}
	body, err := d.open(ctx, asset)
	if errors.Is(err, errReleaseFileMissing) || errors.Is(err, errUpdateSize) {
		return nil, errUpdateProof
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, asset.Size+1))
	if err != nil {
		return nil, errUpdateDownload
	}
	if int64(len(data)) != asset.Size {
		return nil, errUpdateProof
	}
	return data, nil
}

func signedUpdateSum(ctx context.Context, client *updateDownloads, release releaseInfo, name string, keys []ed25519.PublicKey) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	sums, err := client.smallFile(ctx, release, checksumsName, maxUpdateChecksumsSize)
	if err != nil {
		return sum, err
	}
	sig, err := client.smallFile(ctx, release, signatureName, ed25519.SignatureSize)
	if err != nil {
		return sum, err
	}
	message := append([]byte("Rolecall release "+release.Tag+"\n"), sums...)
	for _, key := range keys {
		if len(key) == ed25519.PublicKeySize && ed25519.Verify(key, message, sig) {
			return checksumFor(string(sums), name)
		}
	}
	return sum, errUpdateProof
}

func checksumFor(manifest, name string) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	found := false
	for line := range strings.SplitSeq(manifest, "\n") {
		digest, file, ok := strings.Cut(line, "  ")
		if !ok || name != file {
			continue
		}
		if found || len(digest) != hex.EncodedLen(len(sum)) {
			return sum, errUpdateProof
		}
		if _, err := hex.Decode(sum[:], []byte(digest)); err != nil {
			return sum, errUpdateProof
		}
		found = true
	}
	if !found {
		return sum, errUpdateProof
	}
	return sum, nil
}
