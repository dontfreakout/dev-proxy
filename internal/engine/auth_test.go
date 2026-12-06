package engine

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func decodeAuth(t *testing.T, s string) map[string]string {
	t.Helper()
	raw, err := base64.URLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("not base64url: %q: %v", s, err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not JSON: %q: %v", raw, err)
	}
	return m
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestRegistryAuthFromAuthsField(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".docker", "config.json"),
		`{"auths":{"ghcr.io":{"auth":"`+b64("alice:s3cret")+`"},"`+hubKey+`":{"auth":"`+b64("bob:pw")+`"}}}`)
	sys := fakeEnv(home, nil)

	got := decodeAuth(t, RegistryAuth("ghcr.io/org/app:1", Docker, sys))
	want := map[string]string{"username": "alice", "password": "s3cret", "serveraddress": "ghcr.io"}
	if !equalMap(got, want) {
		t.Errorf("ghcr: got %v, want %v", got, want)
	}
	for _, img := range []string{"docker.io/library/nginx", "nginx", "dontfreakout/dev-proxy:latest"} {
		got = decodeAuth(t, RegistryAuth(img, Docker, sys))
		want = map[string]string{"username": "bob", "password": "pw", "serveraddress": hubKey}
		if !equalMap(got, want) {
			t.Errorf("%s: got %v, want %v", img, got, want)
		}
	}
	if a := RegistryAuth("quay.io/x/y", Docker, sys); a != "" {
		t.Errorf("unknown registry: got %q, want anonymous", a)
	}
}

func TestRegistryAuthIdentityTokenField(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".docker", "config.json"),
		`{"auths":{"reg.example:5000":{"identitytoken":"tok123"}}}`)
	got := decodeAuth(t, RegistryAuth("reg.example:5000/a/b", Docker, fakeEnv(home, nil)))
	want := map[string]string{"identitytoken": "tok123", "serveraddress": "reg.example:5000"}
	if !equalMap(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRegistryAuthFromCredHelper(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".docker", "config.json"),
		`{"credsStore":"store","credHelpers":{"ghcr.io":"special"}}`)
	sys := fakeEnv(home, nil)
	var calls []string
	sys.RunHelper = func(name, server string) ([]byte, error) {
		calls = append(calls, name+" "+server)
		switch name + " " + server {
		case "special ghcr.io":
			return []byte(`{"ServerURL":"ghcr.io","Username":"carol","Secret":"pw2"}`), nil
		case "store " + hubKey:
			return []byte(`{"Username":"<token>","Secret":"idtok"}`), nil
		}
		return nil, errors.New("credentials not found")
	}

	got := decodeAuth(t, RegistryAuth("ghcr.io/o/a", Docker, sys))
	want := map[string]string{"username": "carol", "password": "pw2", "serveraddress": "ghcr.io"}
	if !equalMap(got, want) {
		t.Errorf("credHelpers: got %v, want %v", got, want)
	}
	got = decodeAuth(t, RegistryAuth("nginx", Docker, sys))
	want = map[string]string{"identitytoken": "idtok", "serveraddress": hubKey}
	if !equalMap(got, want) {
		t.Errorf("credsStore token: got %v, want %v", got, want)
	}
	if a := RegistryAuth("quay.io/x/y", Docker, sys); a != "" {
		t.Errorf("helper failure: got %q, want anonymous", a)
	}
}

func TestOSRunHelperRunsCredentialCommand(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = get ] || exit 2\nread server\n" +
		"printf '{\"Username\":\"u\",\"Secret\":\"%s\"}' \"$server\"\n"
	if err := os.WriteFile(filepath.Join(dir, "docker-credential-fake"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := OSSystem().RunHelper("fake", "ghcr.io")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"Username":"u","Secret":"ghcr.io"}` {
		t.Errorf("output %q", out)
	}
	if _, err := OSSystem().RunHelper("../evil", "x"); err == nil {
		t.Error("a helper name with a path separator must fail")
	}
}

func TestRegistryAuthPodmanAuthJSON(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	env := map[string]string{"XDG_RUNTIME_DIR": xdg}
	sys := fakeEnv(home, env)
	// The Docker file has other credentials; the Podman file wins for Podman.
	writeFile(t, filepath.Join(home, ".docker", "config.json"),
		`{"auths":{"ghcr.io":{"auth":"`+b64("docker:d")+`"}}}`)
	writeFile(t, filepath.Join(home, ".config", "containers", "auth.json"),
		`{"auths":{"ghcr.io":{"auth":"`+b64("home:h")+`"}}}`)
	got := decodeAuth(t, RegistryAuth("ghcr.io/o/a", Podman, sys))
	if got["username"] != "home" {
		t.Errorf("home auth.json: got %v", got)
	}
	writeFile(t, filepath.Join(xdg, "containers", "auth.json"),
		`{"auths":{"ghcr.io":{"auth":"`+b64("run:r")+`"}}}`)
	got = decodeAuth(t, RegistryAuth("ghcr.io/o/a", Podman, sys))
	if got["username"] != "run" {
		t.Errorf("runtime auth.json: got %v", got)
	}
	// A registry only in the Docker file is found as the last source.
	writeFile(t, filepath.Join(home, ".docker", "config.json"),
		`{"auths":{"quay.io":{"auth":"`+b64("dq:p")+`"}}}`)
	got = decodeAuth(t, RegistryAuth("quay.io/o/a", Podman, sys))
	if got["username"] != "dq" {
		t.Errorf("docker fallback: got %v", got)
	}
	// Docker kind does not read the Podman files.
	if a := RegistryAuth("ghcr.io/o/a", Docker, sys); a != "" {
		t.Errorf("docker kind read a Podman file: %q", a)
	}
}

func TestRegistryAuthPodmanRegistryAuthFile(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	custom := filepath.Join(t.TempDir(), "my-auth.json")
	sys := fakeEnv(home, map[string]string{"XDG_RUNTIME_DIR": xdg, "REGISTRY_AUTH_FILE": custom})
	writeFile(t, filepath.Join(xdg, "containers", "auth.json"),
		`{"auths":{"ghcr.io":{"auth":"`+b64("run:r")+`"}}}`)
	writeFile(t, custom, `{"auths":{"ghcr.io":{"auth":"`+b64("custom:c")+`"}}}`)
	got := decodeAuth(t, RegistryAuth("ghcr.io/o/a", Podman, sys))
	if got["username"] != "custom" {
		t.Errorf("REGISTRY_AUTH_FILE must come first: got %v", got)
	}
	// Docker kind ignores the variable.
	if a := RegistryAuth("ghcr.io/o/a", Docker, sys); a != "" {
		t.Errorf("docker kind read REGISTRY_AUTH_FILE: %q", a)
	}
}

func TestRegistryAuthPodmanXDGConfigHome(t *testing.T) {
	home := t.TempDir()
	xcfg := t.TempDir()
	sys := fakeEnv(home, map[string]string{"XDG_CONFIG_HOME": xcfg})
	writeFile(t, filepath.Join(home, ".config", "containers", "auth.json"),
		`{"auths":{"ghcr.io":{"auth":"`+b64("home:h")+`"}}}`)
	writeFile(t, filepath.Join(xcfg, "containers", "auth.json"),
		`{"auths":{"ghcr.io":{"auth":"`+b64("xdg:x")+`"}}}`)
	got := decodeAuth(t, RegistryAuth("ghcr.io/o/a", Podman, sys))
	if got["username"] != "xdg" {
		t.Errorf("XDG_CONFIG_HOME must replace ~/.config: got %v", got)
	}
}

func TestRegistryAuthAnonymousOnError(t *testing.T) {
	home := t.TempDir()
	sys := fakeEnv(home, nil)
	if a := RegistryAuth("ghcr.io/o/a", Docker, sys); a != "" {
		t.Errorf("no file: got %q", a)
	}
	writeFile(t, filepath.Join(home, ".docker", "config.json"), `{not json`)
	if a := RegistryAuth("ghcr.io/o/a", Docker, sys); a != "" {
		t.Errorf("bad JSON: got %q", a)
	}
	writeFile(t, filepath.Join(home, ".docker", "config.json"),
		`{"auths":{"ghcr.io":{"auth":"!!!notbase64"}}}`)
	if a := RegistryAuth("ghcr.io/o/a", Docker, sys); a != "" {
		t.Errorf("bad auth field: got %q", a)
	}
	writeFile(t, filepath.Join(home, ".docker", "config.json"),
		`{"auths":{"ghcr.io":{"auth":"`+b64("nocolon")+`"}}}`)
	if a := RegistryAuth("ghcr.io/o/a", Docker, sys); a != "" {
		t.Errorf("auth without colon: got %q", a)
	}
	writeFile(t, filepath.Join(home, ".docker", "config.json"), `{"credsStore":"x"}`)
	sys.RunHelper = func(string, string) ([]byte, error) { return []byte("garbage"), nil }
	if a := RegistryAuth("ghcr.io/o/a", Docker, sys); a != "" {
		t.Errorf("bad helper output: got %q", a)
	}
}

func TestRegistryHost(t *testing.T) {
	for image, want := range map[string]string{
		"nginx":                        hubKey,
		"library/nginx:1":              hubKey,
		"docker.io/library/nginx":      hubKey,
		"index.docker.io/a/b":          hubKey,
		"ghcr.io/o/a:1":                "ghcr.io",
		"localhost/a":                  "localhost",
		"localhost:5000/a/b@sha256:ab": "localhost:5000",
		"reg.example:5000/a":           "reg.example:5000",
	} {
		if got := registryKey(image); got != want {
			t.Errorf("registryKey(%q) = %q, want %q", image, got, want)
		}
	}
}

func equalMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
