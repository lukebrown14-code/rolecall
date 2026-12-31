package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"os"
	"os/exec"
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

func testChecksums(t *testing.T) []byte {
	t.Helper()
	path := os.Getenv(checksumsVariable)
	if path == "" {
		return []byte(strings.Repeat("ab", 32) + "  rolecall_linux_amd64.tar.gz\n")
	}
	sums, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sums
}

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The built program, as the release workflow runs it.
func TestTheSignerProgramSignsAndFailsLoudly(t *testing.T) {
	signer := filepath.Join(t.TempDir(), "signer.exe")
	if out, err := exec.Command("go", "build", "-o", signer, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	key, sums := throwawayKey(t), testChecksums(t)
	const tag = "v1.2.3"
	checksums, sig := write(t, "checksums.txt", sums), filepath.Join(t.TempDir(), "checksums.txt.sig")
	call := func(key string, args ...string) error {
		cmd := exec.Command(signer, args...)
		cmd.Env = append(os.Environ(), keyVariable+"="+key)
		out, err := cmd.CombinedOutput()
		if key != "" && strings.Contains(string(out), key) {
			t.Error("the program printed the key")
		}
		return err
	}
	if err := call(key, "sign", tag, checksums, sig); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(sig)
	if err != nil || !releasesig.Verify(releasesig.PublicKeys[:], tag, sums, data) {
		t.Fatalf("the program's signature is not good: %v", err)
	}
	// The program trusts only the keys built into it, never this one.
	if call("", "verify", tag, checksums, sig) == nil {
		t.Error("the program accepted a throwaway key's signature")
	}
	if call("", "sign", tag, checksums, sig) == nil || call(key, "sign", tag) == nil {
		t.Error("the program reported success without a key or a file")
	}
}

func TestASignedReleaseIsTrustedOnlyAsItWasSigned(t *testing.T) {
	sums := testChecksums(t)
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
