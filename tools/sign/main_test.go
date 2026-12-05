package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dontfreakout/dev-proxy/internal/update"
)

func newSeed(t *testing.T) (ed25519.PublicKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, base64.StdEncoding.EncodeToString(priv.Seed())
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Files signed by the tool verify with the launcher's own check.
func TestSignVerifyRoundTrip(t *testing.T) {
	pub, seed := newSeed(t)
	dir := t.TempDir()
	files := map[string]string{
		filepath.Join(dir, "dev-proxy-linux-amd64"):  "binary for linux",
		filepath.Join(dir, "dev-proxy-darwin-arm64"): "binary for macOS",
	}
	var args []string
	for f, data := range files {
		writeFile(t, f, data)
		args = append(args, f)
	}
	env := map[string]string{"RELEASE_SIGNING_KEY": seed}
	var out, errOut bytes.Buffer
	if code := run(append([]string{"-key-env", "RELEASE_SIGNING_KEY"}, args...), func(k string) string { return env[k] }, &out, &errOut); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, errOut.String())
	}
	for f, data := range files {
		sig, err := os.ReadFile(f + ".sig")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(sig), "\n") != 1 || !strings.HasSuffix(string(sig), "\n") {
			t.Errorf("%s.sig is not one line: %q", f, sig)
		}
		if err := update.CheckSignature([]byte(data), sig, []ed25519.PublicKey{pub}); err != nil {
			t.Errorf("%s: %v", f, err)
		}
		if err := update.CheckSignature([]byte(data+"x"), sig, []ed25519.PublicKey{pub}); err == nil {
			t.Errorf("%s: the signature verifies changed data", f)
		}
	}
	if strings.Contains(out.String()+errOut.String(), seed) {
		t.Error("the output shows the private key")
	}
}

func TestSignFailsClearly(t *testing.T) {
	_, seed := newSeed(t)
	short := base64.StdEncoding.EncodeToString(make([]byte, 16))
	dir := t.TempDir()
	file := filepath.Join(dir, "dev-proxy-linux-amd64")
	writeFile(t, file, "binary")

	for name, c := range map[string]struct {
		args []string
		env  map[string]string
		want string
	}{
		"no -key-env":      {[]string{file}, map[string]string{"K": seed}, "-key-env"},
		"variable not set": {[]string{"-key-env", "K", file}, nil, "K is not set"},
		"not base64":       {[]string{"-key-env", "K", file}, map[string]string{"K": "not base64!"}, "K is not valid base64"},
		"wrong length":     {[]string{"-key-env", "K", file}, map[string]string{"K": short}, "K holds 16 bytes"},
		"no files":         {[]string{"-key-env", "K"}, map[string]string{"K": seed}, "no file"},
		"missing file":     {[]string{"-key-env", "K", filepath.Join(dir, "missing")}, map[string]string{"K": seed}, "missing"},
	} {
		var out, errOut bytes.Buffer
		code := run(c.args, func(k string) string { return c.env[k] }, &out, &errOut)
		if code == 0 {
			t.Errorf("%s: exit 0", name)
		}
		if !strings.Contains(errOut.String(), c.want) {
			t.Errorf("%s: stderr %q does not contain %q", name, errOut.String(), c.want)
		}
		if strings.Contains(out.String()+errOut.String(), seed) {
			t.Errorf("%s: the output shows the private key", name)
		}
		if _, err := os.Stat(file + ".sig"); err == nil {
			t.Errorf("%s: a .sig file was written", name)
		}
	}
}

// useKeys makes keys the release keys of -verify for one test.
func useKeys(t *testing.T, keys ...ed25519.PublicKey) {
	t.Helper()
	old := releaseKeys
	releaseKeys = func() []ed25519.PublicKey { return keys }
	t.Cleanup(func() { releaseKeys = old })
}

// signWith signs the files with seed through the tool itself.
func signWith(t *testing.T, seed string, files ...string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := map[string]string{"K": seed}
	if code := run(append([]string{"-key-env", "K"}, files...), func(k string) string { return env[k] }, &out, &errOut); code != 0 {
		t.Fatalf("sign: exit %d; stderr %q", code, errOut.String())
	}
}

func runVerify(files ...string) (int, string) {
	var out bytes.Buffer
	code := run(append([]string{"-verify"}, files...), func(string) string { return "" }, &out, &out)
	return code, out.String()
}

// -verify checks the .sig files with the release keys: a signature by the
// primary or by the backup key is valid.
func TestVerifyAcceptsPrimaryAndBackup(t *testing.T) {
	primary, primarySeed := newSeed(t)
	backup, backupSeed := newSeed(t)
	useKeys(t, primary, backup)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "dev-proxy-linux-amd64"), filepath.Join(dir, "dev-proxy-darwin-arm64")
	writeFile(t, a, "binary a")
	writeFile(t, b, "binary b")
	signWith(t, primarySeed, a)
	signWith(t, backupSeed, b)
	code, out := runVerify(a, b)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(out, "ok   "+a+" (primary key)") || !strings.Contains(out, "ok   "+b+" (backup key)") {
		t.Errorf("out %q", out)
	}
}

func TestVerifyRejectsBadSignatures(t *testing.T) {
	primary, primarySeed := newSeed(t)
	backup, _ := newSeed(t)
	_, otherSeed := newSeed(t)
	useKeys(t, primary, backup)
	dir := t.TempDir()
	good := filepath.Join(dir, "dev-proxy-linux-amd64")
	other := filepath.Join(dir, "dev-proxy-linux-arm64")
	changed := filepath.Join(dir, "dev-proxy-darwin-amd64")
	unsigned := filepath.Join(dir, "dev-proxy-darwin-arm64")
	for _, f := range []string{good, other, changed, unsigned} {
		writeFile(t, f, "binary "+f)
	}
	signWith(t, primarySeed, good, changed)
	signWith(t, otherSeed, other)
	writeFile(t, changed, "changed after the signature")
	code, out := runVerify(good, other, changed, unsigned)
	if code != 1 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{"ok   " + good, "FAIL " + other, "FAIL " + changed, "FAIL " + unsigned, "keys.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("out %q does not contain %q", out, want)
		}
	}
}

// Placeholder keys (keys.go before the maintainer puts the real keys in)
// verify nothing: the release must fail.
func TestVerifyFailsWithPlaceholderKeys(t *testing.T) {
	placeholder := ed25519.PublicKey(bytes.Repeat([]byte{0xde}, ed25519.PublicKeySize))
	useKeys(t, placeholder, placeholder)
	_, seed := newSeed(t)
	f := filepath.Join(t.TempDir(), "dev-proxy-linux-amd64")
	writeFile(t, f, "binary")
	signWith(t, seed, f)
	if code, out := runVerify(f); code != 1 || !strings.Contains(out, "FAIL "+f) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

// Without a test override, -verify uses update.PublicKeys of this commit:
// the built-in release keys only, never the test-only extra key. Today
// these are placeholders, so a fresh signature fails.
func TestVerifyUsesTheBuiltInKeys(t *testing.T) {
	if got := releaseKeys(); len(got) != len(update.PublicKeys) || !got[0].Equal(update.PublicKeys[0]) || !got[1].Equal(update.PublicKeys[1]) {
		t.Fatalf("release keys %x, want update.PublicKeys", got)
	}
	_, seed := newSeed(t)
	f := filepath.Join(t.TempDir(), "dev-proxy-linux-amd64")
	writeFile(t, f, "binary")
	signWith(t, seed, f)
	if code, out := runVerify(f); code != 1 {
		t.Fatalf("a signature by a random key passed: exit %d: %s", code, out)
	}
}

func TestVerifyUsage(t *testing.T) {
	_, seed := newSeed(t)
	env := map[string]string{"K": seed}
	for name, args := range map[string][]string{
		"no files":          {"-verify"},
		"with -key-env too": {"-verify", "-key-env", "K", "f"},
	} {
		var out bytes.Buffer
		if code := run(args, func(k string) string { return env[k] }, &out, &out); code == 0 {
			t.Errorf("%s: exit 0: %s", name, out.String())
		}
	}
}
