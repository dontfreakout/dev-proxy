package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"testing"
)

// onCurve reports whether the 32 bytes k decode to a point of edwards25519
// (RFC 8032, 5.1.3): x² = (y² - 1) / (d·y² + 1) must have a root. Decoders
// also accept y >= p, so y is reduced. ed25519.Verify returns false for
// every signature when the public key is not a point.
func onCurve(k []byte) bool {
	le := append([]byte(nil), k...)
	le[31] &= 0x7f
	be := make([]byte, len(le))
	for i := range le {
		be[len(le)-1-i] = le[i]
	}
	p := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
	y := new(big.Int).Mod(new(big.Int).SetBytes(be), p)
	d := new(big.Int).Mul(big.NewInt(-121665), new(big.Int).ModInverse(big.NewInt(121666), p))
	d.Mod(d, p)
	y2 := new(big.Int).Mul(y, y)
	u := new(big.Int).Mod(new(big.Int).Sub(y2, big.NewInt(1)), p)
	v := new(big.Int).Mod(new(big.Int).Add(new(big.Int).Mul(d, y2), big.NewInt(1)), p)
	x2 := new(big.Int).Mod(new(big.Int).Mul(u, new(big.Int).ModInverse(v, p)), p)
	return x2.Sign() == 0 || big.Jacobi(x2, p) == 1
}

func TestOnCurveHelper(t *testing.T) {
	// y = 0 and y = 1 are points (of small order: exactly the keys that a
	// placeholder must never be).
	zero := make([]byte, 32)
	one := make([]byte, 32)
	one[0] = 1
	if !onCurve(zero) || !onCurve(one) {
		t.Error("small-order points not on the curve")
	}
	for i := 0; i < 20; i++ {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if !onCurve(pub) {
			t.Fatalf("a real public key is not on the curve: %x", pub)
		}
	}
}

// placeholderKeyHex is 32 bytes that are not a curve point: a key for tests
// that need a key which verifies nothing.
const placeholderKeyHex = "dededededededededededededededededededededededededededededededede"

// Both built-in keys are 32-byte ED25519 public keys (curve points, not
// small-order points), they differ, and a random signature does not verify.
func TestBuiltInKeysAreRealKeys(t *testing.T) {
	if primaryKeyHex == backupKeyHex {
		t.Fatal("the primary and the backup key are the same")
	}
	for name, hx := range map[string]string{"primary": primaryKeyHex, "backup": backupKeyHex} {
		k, err := parseKey(hx)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(k) != ed25519.PublicKeySize || !onCurve(k) {
			t.Errorf("%s: not a 32-byte curve point", name)
		}
		for _, small := range [][]byte{make([]byte, 32), append([]byte{1}, make([]byte, 31)...)} {
			if string(k) == string(small) {
				t.Errorf("%s: a small-order point", name)
			}
		}
		sig := make([]byte, ed25519.SignatureSize)
		_, _ = rand.Read(sig)
		if ed25519.Verify(k, []byte("data"), sig) {
			t.Errorf("%s: a random signature verified", name)
		}
	}
}

func TestPublicKeysArePrimaryAndBackup(t *testing.T) {
	if len(PublicKeys) != 2 {
		t.Fatalf("%d keys", len(PublicKeys))
	}
	for i, hx := range []string{primaryKeyHex, backupKeyHex} {
		if hex.EncodeToString(PublicKeys[i]) != hx {
			t.Errorf("key %d: %x, want %s", i, PublicKeys[i], hx)
		}
	}
}

// extraKeyHex (set only by test builds) is trusted next to PublicKeys; an
// invalid value is ignored.
func TestTrustedKeysAddExtraKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := extraKeyHex
	t.Cleanup(func() { extraKeyHex = old })

	extraKeyHex = ""
	if got := trustedKeys(); len(got) != len(PublicKeys) {
		t.Errorf("no extra key: %d keys", len(got))
	}
	extraKeyHex = hex.EncodeToString(pub)
	got := trustedKeys()
	if len(got) != len(PublicKeys)+1 || !got[len(got)-1].Equal(pub) {
		t.Errorf("extra key: %x", got)
	}
	for _, bad := range []string{"xyz", "abcd", hex.EncodeToString(pub) + "00"} {
		extraKeyHex = bad
		if got := trustedKeys(); len(got) != len(PublicKeys) {
			t.Errorf("%q: %d keys", bad, len(got))
		}
	}
}

func TestCheckSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	data := []byte("binary bytes")
	sig := sigFile(priv, data)

	if err := CheckSignature(data, sig, []ed25519.PublicKey{other, pub}); err != nil {
		t.Errorf("second key: %v", err)
	}
	for name, c := range map[string]struct {
		data, sig []byte
		keys      []ed25519.PublicKey
	}{
		"other key":      {data, sig, []ed25519.PublicKey{other}},
		"no key":         {data, sig, nil},
		"changed data":   {[]byte("binary bytez"), sig, []ed25519.PublicKey{pub}},
		"empty sig file": {data, nil, []ed25519.PublicKey{pub}},
		"not base64":     {data, []byte("not base64!\n"), []ed25519.PublicKey{pub}},
		"short sig":      {data, []byte("AAAA\n"), []ed25519.PublicKey{pub}},
		"short key":      {data, sig, []ed25519.PublicKey{pub[:31]}},
	} {
		if err := CheckSignature(c.data, c.sig, c.keys); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
