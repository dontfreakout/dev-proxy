package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

// The output is two labeled lines: the private seed (base64) and the
// public key (hex) that belongs to it.
func TestKeygenPrintsAMatchingPair(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(&out, &errOut); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, errOut.String())
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("output %q", out.String())
	}
	seedB64, ok1 := strings.CutPrefix(lines[0], "PRIVATE_KEY_SEED_BASE64=")
	pubHex, ok2 := strings.CutPrefix(lines[1], "PUBLIC_KEY_HEX=")
	if !ok1 || !ok2 {
		t.Fatalf("labels: %q", lines)
	}
	seed, err := base64.StdEncoding.DecodeString(seedB64)
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("seed %q: %v", seedB64, err)
	}
	want := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if pubHex != hex.EncodeToString(want) {
		t.Errorf("public key %s, want %x", pubHex, want)
	}
	if !strings.Contains(errOut.String(), "secret") {
		t.Errorf("no advice on stderr: %q", errOut.String())
	}

	var again bytes.Buffer
	_ = run(&again, &errOut)
	if again.String() == out.String() {
		t.Error("two runs printed the same key")
	}
}
