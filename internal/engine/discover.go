// Package engine finds the container engine endpoints (Podman and Docker).
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Kind is the engine family.
type Kind string

const (
	Podman Kind = "podman"
	Docker Kind = "docker"
)

// Endpoint is an engine that answered.
type Endpoint struct {
	Kind     Kind
	Host     string // unix://...
	Rootless bool
	Mount    string // socket path for <Mount>:/tmp/docker.sock:ro
	Desc     string // for messages, for example "Podman (rootless)"
}

// Attempt is an endpoint that did not answer, or could not be resolved.
type Attempt struct {
	Host string
	Err  error
}

// PingInfo is what an engine answers on /_ping and /info.
type PingInfo struct {
	Libpod          bool   // Libpod-Api-Version header on /_ping
	APIVersion      string // Api-Version header on /_ping
	OperatingSystem string // /info, only for an engine that is not Podman
}

// System is every OS access of the discovery. Tests replace it.
type System struct {
	Getenv       func(string) string
	Home         string
	UID          int
	GOOS         string
	ReadFile     func(string) ([]byte, error)
	EvalSymlinks func(string) (string, error)
	Readlink     func(string) (string, error)
	Ping         func(ctx context.Context, host string) (PingInfo, error)
	// RunHelper runs "docker-credential-<name> get" with server on stdin and
	// returns its standard output. A nil RunHelper means no helper runs.
	RunHelper func(name, server string) ([]byte, error)
}

// OSSystem returns the real implementation.
func OSSystem() System {
	home, _ := os.UserHomeDir()
	return System{
		Getenv:       os.Getenv,
		Home:         home,
		UID:          os.Getuid(),
		GOOS:         runtime.GOOS,
		ReadFile:     os.ReadFile,
		EvalSymlinks: filepath.EvalSymlinks,
		Readlink:     os.Readlink,
		Ping:         osPing,
		RunHelper:    osRunHelper,
	}
}

const pingTimeout = time.Second

func osPing(ctx context.Context, host string) (PingInfo, error) {
	path := strings.TrimPrefix(host, "unix://")
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", path)
			},
			DisableKeepAlives: true,
		},
	}
	defer client.CloseIdleConnections()

	resp, err := get(ctx, client, "/_ping")
	if err != nil {
		return PingInfo{}, err
	}
	_ = resp.Body.Close()
	info := PingInfo{
		Libpod:     resp.Header.Get("Libpod-Api-Version") != "",
		APIVersion: resp.Header.Get("Api-Version"),
	}
	if info.Libpod {
		return info, nil
	}
	resp, err = get(ctx, client, "/info")
	if err != nil {
		return info, nil // the engine answered; the OS name stays empty
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct{ OperatingSystem string }
	if json.NewDecoder(resp.Body).Decode(&body) == nil {
		info.OperatingSystem = body.OperatingSystem
	}
	return info, nil
}

func get(ctx context.Context, c *http.Client, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://engine"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", path, resp.Status)
	}
	return resp, nil
}

// Discover probes the Podman rootless, Podman rootful and Docker endpoints, in
// that order. Endpoints that share a socket count once. Endpoints that do not
// answer are returned as attempts.
func Discover(ctx context.Context, sys System) ([]Endpoint, []Attempt) {
	var eps []Endpoint
	var atts []Attempt
	seen := map[string]bool{}

	resolve := func(path string) string { return resolvePath(sys, path) }
	hasPodman := func() bool {
		for _, e := range eps {
			if e.Kind == Podman {
				return true
			}
		}
		return false
	}

	rootlessPath := fmt.Sprintf("/run/user/%d/podman/podman.sock", sys.UID)
	podmen := []struct {
		path     string
		rootless bool
		desc     string
	}{
		{rootlessPath, true, "Podman (rootless)"},
		{"/run/podman/podman.sock", false, "Podman (rootful)"},
	}
	for _, p := range podmen {
		real := resolve(p.path)
		if seen[real] {
			continue
		}
		seen[real] = true
		host := "unix://" + p.path
		if _, err := sys.Ping(ctx, host); err != nil {
			atts = append(atts, Attempt{Host: host, Err: err})
			continue
		}
		eps = append(eps, Endpoint{Kind: Podman, Host: host, Rootless: p.rootless, Mount: p.path, Desc: p.desc})
	}

	host, dctx, err := DockerHost(sys)
	if err != nil {
		return eps, append(atts, Attempt{Host: "docker", Err: err})
	}
	path := strings.TrimPrefix(host, "unix://")
	real := resolve(path)
	if seen[real] {
		return eps, atts
	}
	seen[real] = true
	info, err := sys.Ping(ctx, host)
	if err != nil {
		return eps, append(atts, Attempt{Host: host, Err: err})
	}
	if info.Libpod {
		if hasPodman() {
			return eps, atts // the same engine as a Podman endpoint above
		}
		ep := Endpoint{Kind: Podman, Host: host, Mount: path, Desc: "Podman"}
		if path == rootlessPath {
			ep.Rootless, ep.Desc = true, "Podman (rootless)"
		}
		return append(eps, ep), atts
	}
	ep := Endpoint{Kind: Docker, Host: host, Mount: path, Desc: "Docker"}
	if dctx != "" {
		ep.Desc = "Docker (context " + dctx + ")"
	}
	if sys.GOOS == "darwin" || info.OperatingSystem == "Docker Desktop" {
		ep.Mount = "/var/run/docker.sock"
	}
	return append(eps, ep), atts
}

// resolvePath follows the symlinks of path. EvalSymlinks fails when a target
// folder is not searchable (for example /run/podman for a normal user); then
// the path resolves one level with Readlink, so a symlink to such a socket
// still matches its target.
func resolvePath(sys System, path string) string {
	if r, err := sys.EvalSymlinks(path); err == nil {
		return r
	}
	if sys.Readlink != nil {
		if t, err := sys.Readlink(path); err == nil {
			if !filepath.IsAbs(t) {
				t = filepath.Join(filepath.Dir(path), t)
			}
			return filepath.Clean(t)
		}
	}
	return path
}
