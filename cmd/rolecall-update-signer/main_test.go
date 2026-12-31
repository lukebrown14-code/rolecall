package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/releasesig"
)

// checksumsVariable names a real checksums.txt for the release workflow's dry run to sign.
const checksumsVariable = "SIGNER_TEST_CHECKSUMS"

// throwawayKey is a new key pair, never the release key: the private half as the workflow
// passes it, and the public half trusted for this test alone.
func throwawayKey(t *testing.T) string {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	was := releasesig.PublicKeys
	t.Cleanup(func() { releasesig.PublicKeys = was })
	releasesig.PublicKeys = [2]ed25519.PublicKey{nil, public}
	return base64.StdEncoding.EncodeToString(der)
}

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestASignedReleaseIsTrustedOnlyAsItWasSigned(t *testing.T) {
	sums := []byte(strings.Repeat("ab", 32) + "  rolecall_linux_amd64.tar.gz\n")
	if path := os.Getenv(checksumsVariable); path != "" {
		var err error
		if sums, err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(keyVariable, throwawayKey(t))
	const tag = "v1.2.3"
	checksums, sig := write(t, "checksums.txt", sums), filepath.Join(t.TempDir(), "checksums.txt.sig")
	if err := run([]string{"sign", tag, checksums, sig}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(sig); err != nil || len(data) != ed25519.SignatureSize {
		t.Fatalf("signature is %d bytes, %v", len(data), err)
	}
	if err := run([]string{"verify", tag, checksums, sig}); err != nil {
		t.Fatal(err)
	}
	if run([]string{"verify", "v1.2.4", checksums, sig}) == nil {
		t.Error("the signature was accepted for another version")
	}
	if run([]string{"verify", tag, write(t, "checksums.txt", append(sums, '\n')), sig}) == nil {
		t.Error("the signature was accepted for changed checksums")
	}
	if run([]string{"verify", tag, checksums, write(t, "short.sig", []byte("no"))}) == nil {
		t.Error("a damaged signature was accepted")
	}
	throwawayKey(t)
	if run([]string{"verify", tag, checksums, sig}) == nil {
		t.Error("a signature by another key was accepted")
	}
	releasesig.PublicKeys = [2]ed25519.PublicKey{}
	if err := run([]string{"verify", tag, checksums, sig}); err == nil || !strings.Contains(err.Error(), "no public key") {
		t.Errorf("with no trusted key: %v", err)
	}
}

func TestABadSigningKeyStopsTheReleaseAndIsNotPrinted(t *testing.T) {
	checksums := write(t, "checksums.txt", []byte("fictional\n"))
	for name, key := range map[string]string{
		"missing":     "",
		"not base64":  "not a key!",
		"not a key":   base64.StdEncoding.EncodeToString([]byte("fictional secret")),
		"cut in half": throwawayKey(t)[:32],
	} {
		t.Setenv(keyVariable, key)
		sig := filepath.Join(t.TempDir(), "checksums.txt.sig")
		err := run([]string{"sign", "v1.2.3", checksums, sig})
		if err == nil {
			t.Errorf("%s: signed", name)
			continue
		}
		if key != "" && strings.Contains(err.Error(), key) {
			t.Errorf("%s: the error shows the key", name)
		}
		if _, err := os.Lstat(sig); err == nil {
			t.Errorf("%s: a signature was written", name)
		}
	}
}

func TestArgumentsMustBeComplete(t *testing.T) {
	checksums := write(t, "checksums.txt", []byte("fictional\n"))
	for _, args := range [][]string{nil, {"sign"}, {"publish", "v1.2.3", checksums, "x"}, {"sign", "", checksums, "x"},
		{"verify", "v1.2.3", write(t, "empty", nil), "x"}} {
		if run(args) == nil {
			t.Errorf("%q was accepted", args)
		}
	}
}
