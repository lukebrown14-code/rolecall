// Package releasesig signs a release's checksums.txt and checks that signature. The app and
// the release workflow use the same check and the same trusted keys, so a release the app
// would refuse is never published.
package releasesig

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"errors"
)

// PublicKeys are the raw public keys whose signatures Rolecall trusts. The Owner fills the
// slots; empty slots trust no signature. To rotate a key, ship both public keys before the
// release workflow switches to the new private key.
var PublicKeys = [2]ed25519.PublicKey{}

// message binds the checksums to one release, so an older release's signature cannot be
// offered for a newer version.
func message(tag string, sums []byte) []byte {
	return append([]byte("Rolecall release "+tag+"\n"), sums...)
}

// HasKey reports whether keys has a key to check a signature with.
func HasKey(keys []ed25519.PublicKey) bool {
	for _, key := range keys {
		if len(key) == ed25519.PublicKeySize {
			return true
		}
	}
	return false
}

// Verify reports whether sig is a signature by one of keys over tag's checksums file.
func Verify(keys []ed25519.PublicKey, tag string, sums, sig []byte) bool {
	for _, key := range keys {
		if len(key) == ed25519.PublicKeySize && ed25519.Verify(key, message(tag, sums), sig) {
			return true
		}
	}
	return false
}

// Sign signs tag's checksums file with a base64 PKCS #8 Ed25519 private key. Its errors say
// nothing of the key's content.
func Sign(key, tag string, sums []byte) ([]byte, error) {
	der, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return nil, errors.New("the signing key is not base64")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, errors.New("the signing key is not an unencrypted PKCS #8 key")
	}
	private, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("the signing key is not an Ed25519 key")
	}
	return ed25519.Sign(private, message(tag, sums)), nil
}
