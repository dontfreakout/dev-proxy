// Package update checks whether a newer launcher script or a newer proxy
// image exists. The check only prints notes: it never downloads or pulls.
package update

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/dontfreakout/dev-proxy/internal/testhooks"
	"github.com/dontfreakout/dev-proxy/internal/versions"
)

// The URLs of the checks.
const (
	ScriptURL = "https://raw.githubusercontent.com/dontfreakout/dev-proxy/master/start-proxy.sh"
	TagsURL   = "https://registry.hub.docker.com/v2/repositories/dontfreakout/dev-proxy/tags/?page_size=100"
)

const (
	connectTimeout = 1 * time.Second
	// downloadDialTimeout is the connect time of the self-update downloads. DNS
	// is included, and the binary download follows a redirect to another host.
	downloadDialTimeout = 10 * time.Second
	scriptTimeout       = 3 * time.Second
	tagsTimeout         = 2 * time.Second
	maxBody             = 4 << 20
)

// HTTPClient returns the client of the update checks: 1 s to
// connect, and the proxy of HTTP_PROXY, HTTPS_PROXY and NO_PROXY, as curl
// used it. The caller sets the total time of a request with a context.
// Every request is logged with h.Log in the format of the curl shim of the
// bash tests. With h.Offline every request fails at once. A file:// URL
// works only when a test URL is set in h.
func HTTPClient(h testhooks.Hooks) *http.Client {
	return newClient(h, connectTimeout)
}

// DownloadClient returns the client of the self-update downloads. It is
// HTTPClient with a 10 s connect time.
func DownloadClient(h testhooks.Hooks) *http.Client {
	return newClient(h, downloadDialTimeout)
}

func newClient(h testhooks.Hooks, dial time.Duration) *http.Client {
	base := &http.Transport{
		Proxy:       http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{Timeout: dial}).DialContext,
	}
	if h.ScriptURL != "" || h.TagsURL != "" || h.ReleaseURL != "" {
		base.RegisterProtocol("file", http.NewFileTransport(http.Dir("/")))
	}
	return &http.Client{Transport: &hookTransport{base: base, h: h, dial: dial}}
}

type hookTransport struct {
	base http.RoundTripper
	h    testhooks.Hooks
	dial time.Duration // the dial timeout of base (for tests)
}

// match names the role of a URL, as the curl shim did.
func (t *hookTransport) match(u string) string {
	switch {
	case u == ScriptURL || (t.h.ScriptURL != "" && u == t.h.ScriptURL):
		return "master"
	case u == TagsURL || (t.h.TagsURL != "" && u == t.h.TagsURL):
		return "hub"
	}
	return "none"
}

var errOffline = errors.New("offline (test hook)")

func (t *hookTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	if t.h.Offline {
		t.h.Log("curl " + u + " match=none")
		return nil, errOffline
	}
	t.h.Log("curl " + u + " match=" + t.match(u))
	if req.URL.Scheme == "file" && t.h.ScriptURL == "" && t.h.TagsURL == "" && t.h.ReleaseURL == "" {
		return nil, errors.New("file URLs are not allowed")
	}
	return t.base.RoundTrip(req)
}

// get returns the body of url. Like curl -f, a status of 400 or more is a
// failure. Only the first bytes are read.
func get(ctx context.Context, c *http.Client, url string, total time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, total)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, errors.New(resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBody))
}

// ScriptVersion returns the version of a launcher script: the text after the
// first "=" of the first line that contains "VERSION=", without quotes (the
// bash parse: grep -m 1 'VERSION=' | cut -d = -f 2 | tr -d '"').
func ScriptVersion(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if !strings.Contains(line, "VERSION=") {
			continue
		}
		parts := strings.Split(line, "=")
		return strings.ReplaceAll(parts[1], `"`, "")
	}
	return ""
}

// IsNewer reports whether the plain version a is newer than b. b may be a
// pre-release: X.Y.Z-dev.N is older than X.Y.Z but newer than X.Y.(Z-1).
func IsNewer(a, b string) bool {
	base, _, pre := strings.Cut(b, "-")
	switch c := versions.Compare(base, a); {
	case c < 0:
		return true
	case c == 0:
		return pre
	}
	return false
}

// CheckForUpdates returns the notes about a newer launcher script and a
// newer proxy image. own is the version of this launcher. imageLabel is the
// version label of the container image; "" means no container, and then the
// image is not checked. customImage (DEV_PROXY_IMAGE) skips the image check.
// script names the launcher in the notes; with styled the command is bold.
//
// The master request comes first. When it fails (offline), the Docker Hub
// request is skipped. Every failure is silent.
func CheckForUpdates(ctx context.Context, c *http.Client, h testhooks.Hooks, own, imageLabel string, customImage bool, script string, styled bool) []string {
	scriptURL, tagsURL := ScriptURL, TagsURL
	if h.ScriptURL != "" {
		scriptURL = h.ScriptURL
	}
	if h.TagsURL != "" {
		tagsURL = h.TagsURL
	}
	cmd := script + " update"
	if styled {
		cmd = "\033[1m" + cmd + "\033[0m"
	}

	var notes []string
	body, err := get(ctx, c, scriptURL, scriptTimeout)
	if err != nil {
		return nil
	}
	if remote := ScriptVersion(string(body)); versions.IsPlain(remote) && IsNewer(remote, own) {
		notes = append(notes, "Script is out of date. Run '"+cmd+"' to update.")
	}

	if customImage || imageLabel == "" {
		return notes
	}
	body, err = get(ctx, c, tagsURL, tagsTimeout)
	if err != nil {
		return notes
	}
	if remote := versions.NewestStable(body); remote != "" && versions.Compare(imageLabel, remote) < 0 {
		notes = append(notes, "A newer dev-proxy image ("+remote+") is available. Run '"+cmd+"'.")
	}
	return notes
}
