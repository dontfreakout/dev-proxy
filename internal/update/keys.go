package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

// The ED25519 public keys (hex) that sign the release binaries. The
// primary key signs every release: its private key is a secret of the
// release workflow. The backup key replaces a lost or leaked primary key:
// its private key is kept offline by the maintainer. A binary signed by
// either key is accepted. Rule: primaryKeyHex is always the key whose
// private part is in the secret. After a recovery the old backup becomes
// the primary key, so the constants are swapped (see CONTRIBUTING.md).
//
// PLACEHOLDERS: the maintainer creates the two key pairs with
// "go run ./tools/keygen" before the first release with self-update, and
// puts the public keys here. Until then both constants hold
// placeholderKeyHex, which no signature verifies.
const (
	primaryKeyHex = placeholderKeyHex // PLACEHOLDER: not a release key
	backupKeyHex  = placeholderKeyHex // PLACEHOLDER: not a release key
)

// placeholderKeyHex is 32 bytes that are not a point of the curve:
// ed25519.Verify rejects every signature for it. (A small-order point,
// such as 32 zero bytes, would accept forged signatures.)
const placeholderKeyHex = "dededededededededededededededededededededededededededededededede"

// PublicKeys are the release keys built into the launcher: primary, then
// backup.
var PublicKeys = []ed25519.PublicKey{mustKey(primaryKeyHex), mustKey(backupKeyHex)}

// extraKeyHex is one more trusted public key (hex). Only test builds set
// it, with
//
//	-ldflags "-X github.com/dontfreakout/dev-proxy/internal/update.extraKeyHex=<hex>"
//
// so that the integration tests can sign their own binaries. Release
// builds never set it.
var extraKeyHex string

func mustKey(h string) ed25519.PublicKey {
	k, err := parseKey(h)
	if err != nil {
		panic("update: bad built-in key: " + err.Error())
	}
	return k
}

func parseKey(h string) (ed25519.PublicKey, error) {
	b, err := hex.DecodeString(h)
	if err != nil {
		return nil, err
	}
	if len(b) != ed25519.PublicKeySize {
		return nil, errors.New("an ED25519 public key has 32 bytes")
	}
	return ed25519.PublicKey(b), nil
}

// trustedKeys returns PublicKeys and the key of a test build. An invalid
// extraKeyHex is ignored.
func trustedKeys() []ed25519.PublicKey {
	keys := append([]ed25519.PublicKey(nil), PublicKeys...)
	if extraKeyHex != "" {
		if k, err := parseKey(extraKeyHex); err == nil {
			keys = append(keys, k)
		}
	}
	return keys
}

// CheckSignature returns nil when sigFile (one line: the standard base64 of
// the 64-byte ED25519 signature) is a signature of data by one of keys.
func CheckSignature(data, sigFile []byte, keys []ed25519.PublicKey) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigFile)))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("the signature file does not hold one base64 ED25519 signature")
	}
	for _, k := range keys {
		if len(k) == ed25519.PublicKeySize && ed25519.Verify(k, data, sig) {
			return nil
		}
	}
	return errors.New("no release key verifies the signature")
}
