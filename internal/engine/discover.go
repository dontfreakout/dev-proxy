// Package engine finds the container engine endpoints (Podman and Docker).
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// Kind is the engine that was expected at Host: Podman for the Podman
	// sockets, Docker for the Docker endpoint, empty for a pinned host.
	Kind Kind
	Err  error
	// Slow is true when the connect to the socket worked, but the engine did
	// not answer within the answer limit. Such an engine is there and may
	// hold a container, so it is not the same as an engine that is absent.
	Slow bool
}

// AnswerTimeoutError is the error of a socket that accepted the connect but
// did not answer in time. It wraps context.DeadlineExceeded.
type AnswerTimeoutError struct{ Err error }

func (e *AnswerTimeoutError) Error() string { return e.Err.Error() }
func (e *AnswerTimeoutError) Unwrap() error { return e.Err }

// newAttempt returns an Attempt and sets Slow from err.
func newAttempt(host string, kind Kind, err error) Attempt {
	var t *AnswerTimeoutError
	return Attempt{Host: host, Kind: kind, Err: err, Slow: errors.As(err, &t) && errors.Is(err, context.DeadlineExceeded)}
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

// dialTimeout limits the connect to an engine socket. answerTimeout limits
// each answer (/_ping, /info) after the connect: the rootless Podman socket
// is socket-activated, so the connect succeeds at once and the answer waits
// until "podman system service" has started. Tests shorten both.
var (
	dialTimeout   = time.Second
	answerTimeout = 10 * time.Second
)

func osPing(ctx context.Context, host string) (PingInfo, error) {
	path := strings.TrimPrefix(host, "unix://")
	connected := false
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: dialTimeout}
				c, err := d.DialContext(ctx, "unix", path)
				if err == nil {
					connected = true
				}
				return c, err
			},
			DisableKeepAlives: true,
		},
	}
	defer client.CloseIdleConnections()

	timedOut := func(err error) error {
		if connected && errors.Is(err, context.DeadlineExceeded) {
			return &AnswerTimeoutError{Err: err}
		}
		return err
	}
	resp, err := get(ctx, client, "/_ping")
	if err != nil {
		return PingInfo{}, timedOut(err)
	}
	_ = resp.Body.Close()
	info := PingInfo{
		Libpod:     resp.Header.Get("Libpod-Api-Version") != "",
		APIVersion: resp.Header.Get("Api-Version"),
	}
	if info.Libpod {
		return info, nil
	}
	// Docker: the OS name decides the socket mount (Docker Desktop). Without
	// it the endpoint is not usable.
	resp, err = get(ctx, client, "/info")
	if err != nil {
		return PingInfo{}, timedOut(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct{ OperatingSystem string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return PingInfo{}, fmt.Errorf("GET /info: %w", err)
	}
	info.OperatingSystem = body.OperatingSystem
	return info, nil
}

// get sends one request. It may take dialTimeout to connect and then
// answerTimeout for the answer.
func get(ctx context.Context, c *http.Client, path string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout+answerTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://engine"+path, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("GET %s: %s", path, resp.Status)
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return resp, nil
}

// cancelOnClose ends the request context of a body when the body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// Discover probes the pinned host (the "host" key of the config file, when
// it is not empty), then the Podman rootless, Podman rootful and Docker
// endpoints, in that order. Endpoints that share a socket count once.
// Endpoints that do not answer are returned as attempts. A pinned host must
// be a unix:// socket; its answer gives its kind (Podman when the answer has
// the Libpod-Api-Version header, else Docker).
func Discover(ctx context.Context, sys System, pinned string) ([]Endpoint, []Attempt) {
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
		{rootfulPath, false, "Podman (rootful)"},
	}
	// classify returns the endpoint of a socket that answered with info.
	classify := func(host, dockerDesc string, info PingInfo) Endpoint {
		path := strings.TrimPrefix(host, "unix://")
		if info.Libpod {
			ep := Endpoint{Kind: Podman, Host: host, Mount: path, Desc: "Podman"}
			for _, p := range podmen {
				if resolve(path) == resolve(p.path) {
					ep.Rootless, ep.Mount, ep.Desc = p.rootless, p.path, p.desc
				}
			}
			return ep
		}
		ep := Endpoint{Kind: Docker, Host: host, Mount: path, Desc: dockerDesc}
		if sys.GOOS == "darwin" || info.OperatingSystem == "Docker Desktop" {
			ep.Mount = "/var/run/docker.sock"
		}
		return ep
	}

	if pinned != "" {
		path, ok := strings.CutPrefix(pinned, "unix://")
		switch {
		case !ok || path == "":
			atts = append(atts, Attempt{Host: pinned, Err: fmt.Errorf("the host %q is not a unix:// socket; only unix:// is supported", pinned)})
		default:
			seen[resolve(path)] = true
			if info, err := sys.Ping(ctx, pinned); err != nil {
				atts = append(atts, newAttempt(pinned, "", err))
			} else {
				eps = append(eps, classify(pinned, "Docker", info))
			}
		}
	}

	for _, p := range podmen {
		real := resolve(p.path)
		if seen[real] {
			continue
		}
		seen[real] = true
		host := "unix://" + p.path
		if _, err := sys.Ping(ctx, host); err != nil {
			atts = append(atts, newAttempt(host, Podman, err))
			continue
		}
		eps = append(eps, Endpoint{Kind: Podman, Host: host, Rootless: p.rootless, Mount: p.path, Desc: p.desc})
	}

	host, dctx, err := DockerHost(sys)
	if err != nil {
		return eps, append(atts, Attempt{Host: "docker", Kind: Docker, Err: err})
	}
	path := strings.TrimPrefix(host, "unix://")
	real := resolve(path)
	if seen[real] {
		return eps, atts
	}
	seen[real] = true
	info, err := sys.Ping(ctx, host)
	if err != nil {
		return eps, append(atts, newAttempt(host, Docker, err))
	}
	if info.Libpod && hasPodman() {
		return eps, atts // the same engine as a Podman endpoint above
	}
	desc := "Docker"
	if dctx != "" {
		desc = "Docker (context " + dctx + ")"
	}
	return append(eps, classify(host, desc, info)), atts
}

const rootfulPath = "/run/podman/podman.sock"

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
