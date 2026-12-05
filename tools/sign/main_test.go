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
