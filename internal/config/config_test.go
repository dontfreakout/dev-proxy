package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dontfreakout/dev-proxy/internal/engine"
)

func TestPathUsesXDG(t *testing.T) {
	env := map[string]string{"XDG_CONFIG_HOME": "/x/cfg"}
	get := func(k string) string { return env[k] }
	if got := Path(get, "/home/u"); got != "/x/cfg/dev-proxy/config.yaml" {
		t.Errorf("xdg: %q", got)
	}
	if got := Path(func(string) string { return "" }, "/home/u"); got != "/home/u/.config/dev-proxy/config.yaml" {
		t.Errorf("home: %q", got)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "b", "config.yaml")
	in := File{Engine: "podman", Host: "unix:///run/podman/podman.sock", HTTPPort: 8080, HTTPSPort: 8443}
	if err := Save(p, in); err != nil {
		t.Fatal(err)
	}
	out, ok, err := Load(p)
	if err != nil || !ok || out != in {
		t.Fatalf("got %+v %v %v", out, ok, err)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", st.Mode())
	}
	st, _ = os.Stat(filepath.Dir(p))
	if st.Mode().Perm() != 0o755 {
		t.Errorf("dir mode %v", st.Mode())
	}
}

func TestSaveIsAtomicAndKeepsHeader(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := Save(p, File{Engine: "docker", HTTPPort: 80, HTTPSPort: 443}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	if !strings.HasPrefix(s, "# Settings of the dev-proxy launcher. Command-line options win over this file.\n") {
		t.Errorf("header: %q", s)
	}
	if strings.Contains(s, "host:") {
		t.Errorf("empty host written: %q", s)
	}
	if !(strings.Index(s, "engine:") < strings.Index(s, "http_port:") && strings.Index(s, "http_port:") < strings.Index(s, "https_port:")) {
		t.Errorf("key order: %q", s)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Errorf("temp file left: %v", ents)
	}
	// A failed save keeps the old file.
	if err := Save(filepath.Join(p, "sub", "config.yaml"), File{}); err == nil {
		t.Error("expected error")
	}
	b2, _ := os.ReadFile(p)
	if string(b2) != s {
		t.Error("file changed")
	}
}

func TestLoadMissingFile(t *testing.T) {
	f, ok, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil || ok || f != (File{}) {
		t.Fatalf("%+v %v %v", f, ok, err)
	}
}

func TestLoadBrokenFileNamesLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("engine: podman\nhttp_port: [1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), p) || !strings.Contains(err.Error(), "line ") {
		t.Fatalf("error: %v", err)
	}
}

var (
	rootlessEp = engine.Endpoint{Kind: engine.Podman, Rootless: true, Host: "unix:///run/user/1000/podman/podman.sock"}
	rootfulEp  = engine.Endpoint{Kind: engine.Podman, Host: "unix:///run/podman/podman.sock"}
	dockerEp   = engine.Endpoint{Kind: engine.Docker, Host: "unix:///var/run/docker.sock"}
)

func TestImportFromForeignContainer(t *testing.T) {
	c := engine.Container{Env: map[string]string{"HTTP_PORT": "8080", "HTTPS_PORT": "8443"}, RestartPolicy: "unless-stopped"}
	got := FromContainer(c, dockerEp, []engine.Endpoint{dockerEp})
	want := File{Engine: "docker", HTTPPort: 8080, HTTPSPort: 8443}
	if got != want {
		t.Errorf("%+v", got)
	}
}

func TestImportZeroPadded080(t *testing.T) {
	c := engine.Container{Env: map[string]string{"HTTP_PORT": "080", "HTTPS_PORT": "0443"}}
	got := FromContainer(c, dockerEp, nil)
	if got.HTTPPort != 80 || got.HTTPSPort != 443 {
		t.Errorf("%+v", got)
	}
}

func TestImportHostPortsWhenNoEnv(t *testing.T) {
	c := engine.Container{HostPorts: []string{"8080", "8443"}}
	got := FromContainer(c, dockerEp, nil)
	if got.HTTPPort != 8080 || got.HTTPSPort != 8443 {
		t.Errorf("%+v", got)
	}
	// Ambiguous: three bindings, or an invalid one.
	for _, hp := range [][]string{{"80"}, {"80", "443", "9"}, {"80", "x"}, {}} {
		got = FromContainer(engine.Container{HostPorts: hp}, dockerEp, nil)
		if got.HTTPPort != 0 || got.HTTPSPort != 0 {
			t.Errorf("%v: %+v", hp, got)
		}
	}
	// Environment wins over host ports; one variable alone does not enable host ports.
	got = FromContainer(engine.Container{Env: map[string]string{"HTTP_PORT": "81"}, HostPorts: []string{"8080", "8443"}}, dockerEp, nil)
	if got.HTTPPort != 81 || got.HTTPSPort != 0 {
		t.Errorf("%+v", got)
	}
}

// An empty HTTP_PORT= or HTTPS_PORT= counts as missing, as bash did.
func TestImportEmptyPortVariablesCountAsMissing(t *testing.T) {
	hp := []string{"8080", "8443"}
	got := FromContainer(engine.Container{Env: map[string]string{"HTTP_PORT": "", "HTTPS_PORT": ""}, HostPorts: hp}, dockerEp, nil)
	if got.HTTPPort != 8080 || got.HTTPSPort != 8443 {
		t.Errorf("both empty: %+v", got)
	}
	got = FromContainer(engine.Container{Env: map[string]string{"HTTP_PORT": "", "HTTPS_PORT": "9443"}, HostPorts: hp}, dockerEp, nil)
	if got.HTTPPort != 0 || got.HTTPSPort != 9443 {
		t.Errorf("HTTP_PORT empty, HTTPS_PORT set: %+v", got)
	}
	got = FromContainer(engine.Container{Env: map[string]string{"HTTP_PORT": "", "HTTPS_PORT": ""}}, dockerEp, nil)
	if got.HTTPPort != 0 || got.HTTPSPort != 0 {
		t.Errorf("both empty, no host ports: %+v", got)
	}
}

func TestImportPinsRootfulPodmanOnlyWithRootless(t *testing.T) {
	c := engine.Container{}
	got := FromContainer(c, rootfulEp, []engine.Endpoint{rootlessEp, rootfulEp})
	if got.Engine != "podman" || got.Host != rootfulEp.Host {
		t.Errorf("%+v", got)
	}
	got = FromContainer(c, rootfulEp, []engine.Endpoint{rootfulEp})
	if got.Host != "" {
		t.Errorf("pinned without rootless: %+v", got)
	}
	got = FromContainer(c, rootlessEp, []engine.Endpoint{rootlessEp, rootfulEp})
	if got.Host != "" || got.Engine != "podman" {
		t.Errorf("rootless: %+v", got)
	}
}
