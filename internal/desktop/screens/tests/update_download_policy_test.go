package screens_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnUpdateCannotStartWithoutTrustedReleaseKeys(t *testing.T) {
	u := newUpdating(t)
	u.trusted = nil
	app := u.open()
	app.checkFinds()
	app.refuses(func(told string) bool { return strings.Contains(told, "no release signing key") })
	if u.fetches() != 0 || u.passes() != 0 {
		t.Fatal("the update was downloaded or accepted without a trusted signing key")
	}
}

func TestAnUpdateRefusesALargerFileThanTheReleaseLists(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	u.set(func() {
		u.serve = func(w http.ResponseWriter, _ *http.Request, data []byte) {
			_, _ = w.Write(data)
			_, _ = w.Write([]byte("extra"))
		}
	})
	app.refuses(saysDownloadFailed.MatchString)
	if u.passes() != 0 {
		t.Fatal("the oversized download passed the check")
	}
	u.set(func() { u.serve = nil })
	app.updates()
}

func TestAnUpdateRefusesAnInsecureRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the updater followed the redirect to an insecure origin")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(other.Close)
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	u.set(func() {
		u.serve = func(w http.ResponseWriter, r *http.Request, _ []byte) {
			http.Redirect(w, r, other.URL, http.StatusFound)
		}
	})
	app.refuses(saysDownloadFailed.MatchString)
	u.set(func() { u.serve = nil })
	app.updates()
}

func TestAnUpdateRequiresAnExactNameInTheSignedChecksums(t *testing.T) {
	u := newUpdating(t)
	near := publish(u.key, offeredVersion)
	asset := near.files[updateFile]
	delete(near.files, updateFile)
	near.files[updateFile+".other"] = asset
	near.sign(u.key, near.tag)
	near.files[updateFile] = asset
	u.set(func() { u.release = near })
	app := u.open()
	app.checkFinds()
	app.refuses(saysNotGenuine.MatchString)
	if u.passes() != 0 {
		t.Fatal("the checksum for a different name was accepted")
	}
	u.set(func() { u.release = u.genuine })
	app.updates()
}
