package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeEnv returns a System that reads the environment from a map and the
// files from the real (temporary) disk.
func fakeEnv(home string, env map[string]string) System {
	return System{
		Getenv:       func(k string) string { return env[k] },
		Home:         home,
		UID:          1000,
		GOOS:         "linux",
		ReadFile:     os.ReadFile,
		EvalSymlinks: func(p string) (string, error) { return p, nil },
		Readlink:     func(string) (string, error) { return "", os.ErrInvalid },
	}
}

func writeContext(t *testing.T, cfgDir, name, host string) {
	t.Helper()
	sum := sha256.Sum256([]byte(name))
	dir := filepath.Join(cfgDir, "contexts", "meta", hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"Name":"` + name + `","Endpoints":{"docker":{"Host":"` + host + `"}}}`
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDockerHostFromEnv(t *testing.T) {
	sys := fakeEnv(t.TempDir(), map[string]string{
		"DOCKER_HOST": "unix:///run/user/1000/docker.sock",
	})
	host, ctx, err := DockerHost(sys)
	if err != nil || host != "unix:///run/user/1000/docker.sock" || ctx != "" {
		t.Fatalf("got %q %q %v", host, ctx, err)
	}
}

// The docker CLI lets DOCKER_CONTEXT override DOCKER_HOST.
func TestDockerHostContextEnvOverridesHostEnv(t *testing.T) {
	cfg := t.TempDir()
	writeContext(t, cfg, "colima", "unix:///home/u/.colima/docker.sock")
	sys := fakeEnv(t.TempDir(), map[string]string{
		"DOCKER_CONFIG":  cfg,
		"DOCKER_CONTEXT": "colima",
		"DOCKER_HOST":    "unix:///run/user/1000/docker.sock",
	})
	host, ctx, err := DockerHost(sys)
	if err != nil || host != "unix:///home/u/.colima/docker.sock" || ctx != "colima" {
		t.Fatalf("got %q %q %v", host, ctx, err)
	}
}

// DOCKER_CONTEXT=default selects the default endpoint: DOCKER_HOST when it
// is set, else the default socket.
func TestDockerHostDefaultContextEnv(t *testing.T) {
	sys := fakeEnv(t.TempDir(), map[string]string{
		"DOCKER_CONTEXT": "default",
		"DOCKER_HOST":    "unix:///run/user/1000/docker.sock",
	})
	host, ctx, err := DockerHost(sys)
	if err != nil || host != "unix:///run/user/1000/docker.sock" || ctx != "" {
		t.Fatalf("with DOCKER_HOST: got %q %q %v", host, ctx, err)
	}
	sys = fakeEnv(t.TempDir(), map[string]string{"DOCKER_CONTEXT": "default"})
	host, ctx, err = DockerHost(sys)
	if err != nil || host != "unix:///var/run/docker.sock" || ctx != "" {
		t.Fatalf("without DOCKER_HOST: got %q %q %v", host, ctx, err)
	}
}

// DOCKER_HOST wins over currentContext of the config file.
func TestDockerHostEnvOverridesCurrentContext(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".docker")
	writeContext(t, cfg, "desktop-linux", "unix:///home/u/.docker/desktop/docker.sock")
	if err := os.WriteFile(filepath.Join(cfg, "config.json"), []byte(`{"currentContext":"desktop-linux"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sys := fakeEnv(home, map[string]string{"DOCKER_HOST": "unix:///run/user/1000/docker.sock"})
	host, ctx, err := DockerHost(sys)
	if err != nil || host != "unix:///run/user/1000/docker.sock" || ctx != "" {
		t.Fatalf("got %q %q %v", host, ctx, err)
	}
}

func TestDockerHostFromContextEnv(t *testing.T) {
	cfg := t.TempDir()
	writeContext(t, cfg, "colima", "unix:///home/u/.colima/docker.sock")
	sys := fakeEnv(t.TempDir(), map[string]string{"DOCKER_CONFIG": cfg, "DOCKER_CONTEXT": "colima"})
	host, ctx, err := DockerHost(sys)
	if err != nil || host != "unix:///home/u/.colima/docker.sock" || ctx != "colima" {
		t.Fatalf("got %q %q %v", host, ctx, err)
	}
}

func TestDockerHostFromCurrentContext(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".docker")
	writeContext(t, cfg, "desktop-linux", "unix:///home/u/.docker/desktop/docker.sock")
	if err := os.WriteFile(filepath.Join(cfg, "config.json"), []byte(`{"currentContext":"desktop-linux"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	host, ctx, err := DockerHost(fakeEnv(home, nil))
	if err != nil || host != "unix:///home/u/.docker/desktop/docker.sock" || ctx != "desktop-linux" {
		t.Fatalf("got %q %q %v", host, ctx, err)
	}
}

func TestDockerHostDefault(t *testing.T) {
	home := t.TempDir()
	host, ctx, err := DockerHost(fakeEnv(home, nil))
	if err != nil || host != "unix:///var/run/docker.sock" || ctx != "" {
		t.Fatalf("no config: got %q %q %v", host, ctx, err)
	}
	cfg := filepath.Join(home, ".docker")
	_ = os.MkdirAll(cfg, 0o755)
	_ = os.WriteFile(filepath.Join(cfg, "config.json"), []byte(`{"currentContext":"default"}`), 0o644)
	host, ctx, err = DockerHost(fakeEnv(home, nil))
	if err != nil || host != "unix:///var/run/docker.sock" || ctx != "" {
		t.Fatalf("default context: got %q %q %v", host, ctx, err)
	}
}

func TestDockerHostRejectsTCP(t *testing.T) {
	sys := fakeEnv(t.TempDir(), map[string]string{"DOCKER_HOST": "tcp://10.0.0.5:2375"})
	_, _, err := DockerHost(sys)
	if err == nil || !strings.Contains(err.Error(), "tcp") {
		t.Fatalf("want an error that names tcp, got %v", err)
	}
	cfg := t.TempDir()
	writeContext(t, cfg, "remote", "ssh://user@host")
	sys = fakeEnv(t.TempDir(), map[string]string{"DOCKER_CONFIG": cfg, "DOCKER_CONTEXT": "remote"})
	_, _, err = DockerHost(sys)
	if err == nil || !strings.Contains(err.Error(), "ssh") {
		t.Fatalf("want an error that names ssh, got %v", err)
	}
}

func TestDockerHostMissingContext(t *testing.T) {
	sys := fakeEnv(t.TempDir(), map[string]string{"DOCKER_CONFIG": t.TempDir(), "DOCKER_CONTEXT": "nope"})
	if _, _, err := DockerHost(sys); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("want an error that names the context, got %v", err)
	}
}
