package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dontfreakout/dev-proxy/internal/testhooks"
)

const script = "./start-proxy.sh"

// servers starts a fake master and a fake Docker Hub. It returns the hooks
// that point at them and the paths the servers got.
type servers struct {
	h    testhooks.Hooks
	mu   sync.Mutex
	hits []string
}

func (s *servers) paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.hits...)
}

func newServers(t *testing.T, masterBody, tagsBody string) *servers {
	t.Helper()
	s := &servers{}
	handler := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			s.hits = append(s.hits, r.URL.RequestURI())
			s.mu.Unlock()
			_, _ = w.Write([]byte(body))
		}
	}
	master := httptest.NewServer(handler(masterBody))
	hub := httptest.NewServer(handler(tagsBody))
	t.Cleanup(master.Close)
	t.Cleanup(hub.Close)
	s.h = testhooks.Hooks{ScriptURL: master.URL + "/start-proxy.sh", TagsURL: hub.URL + "/tags/?page_size=100"}
	return s
}

func masterScript(v string) string {
	return "#!/usr/bin/env bash\n# no match here\nVERSION=\"" + v + "\"\nSHA256_linux_amd64=x\n"
}

func tags(names ...string) string {
	var parts []string
	for _, n := range names {
		parts = append(parts, `{"name": "`+n+`"}`)
	}
	return `{"count":1,"results":[` + strings.Join(parts, ",") + `]}`
}

func check(s *servers, own, label string, custom bool) []string {
	return CheckForUpdates(context.Background(), HTTPClient(s.h), s.h, own, label, custom, script, false)
}

func TestCheckReportsNewerMaster(t *testing.T) {
	s := newServers(t, masterScript("1.4.0"), tags("latest"))
	got := check(s, "1.3.0", "", false)
	want := []string{"Script is out of date. Run './start-proxy.sh update' to update."}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("got %q", got)
	}
	if got := check(s, "1.4.0", "", false); len(got) != 0 {
		t.Errorf("equal versions: %q", got)
	}
	if got := check(s, "1.5.0", "", false); len(got) != 0 {
		t.Errorf("older master: %q", got)
	}
}

func TestCheckBoldOnlyWhenStyled(t *testing.T) {
	s := newServers(t, masterScript("1.4.0"), tags("1.4.0"))
	got := CheckForUpdates(context.Background(), HTTPClient(s.h), s.h, "1.3.0", "1.3.0", false, script, true)
	want := []string{
		"Script is out of date. Run '\033[1m./start-proxy.sh update\033[0m' to update.",
		"A newer dev-proxy image (1.4.0) is available. Run '\033[1m./start-proxy.sh update\033[0m'.",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
}

func TestCheckDevIsOlderThanSameStable(t *testing.T) {
	s := newServers(t, masterScript("1.3.0"), tags("latest"))
	if got := check(s, "1.3.0-dev.2", "", false); len(got) != 1 {
		t.Errorf("1.3.0-dev.2 against 1.3.0: %q", got)
	}
}

func TestCheckDevNotOutOfDateAgainstOlderStable(t *testing.T) {
	s := newServers(t, masterScript("1.2.12"), tags("latest"))
	if got := check(s, "1.3.0-dev.2", "", false); len(got) != 0 {
		t.Errorf("got %q", got)
	}
}

func TestCheckSilentOnFailure(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	defer bad.Close()
	h := testhooks.Hooks{ScriptURL: bad.URL, TagsURL: bad.URL}
	if got := CheckForUpdates(context.Background(), HTTPClient(h), h, "1.3.0", "1.0.0", false, script, false); len(got) != 0 {
		t.Errorf("got %q", got)
	}
	// A master script without a plain version: no script note, the image
	// check still runs.
	s := newServers(t, "no version here\n", tags("1.4.0"))
	got := check(s, "1.3.0", "1.3.0", false)
	if len(got) != 1 || !strings.HasPrefix(got[0], "A newer dev-proxy image (1.4.0)") {
		t.Errorf("got %q", got)
	}
}

func TestCheckOfflineSkipsHub(t *testing.T) {
	s := newServers(t, masterScript("1.4.0"), tags("1.4.0"))
	s.h.Offline = true
	s.h.CallLog = filepath.Join(t.TempDir(), "calls.log")
	if got := check(s, "1.3.0", "1.3.0", false); len(got) != 0 {
		t.Errorf("got %q", got)
	}
	if p := s.paths(); len(p) != 0 {
		t.Errorf("a server was reached: %q", p)
	}
	b, _ := os.ReadFile(s.h.CallLog)
	if n := strings.Count(string(b), "\n"); n != 1 {
		t.Errorf("want one request, log:\n%s", b)
	}
}

func TestCheckHubSkippedWhenMasterFails(t *testing.T) {
	hub := newServers(t, "", tags("1.4.0"))
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close() // a closed port: the connection fails
	hub.h.ScriptURL = down.URL
	if got := check(hub, "1.3.0", "1.3.0", false); len(got) != 0 {
		t.Errorf("got %q", got)
	}
	if p := hub.paths(); len(p) != 0 {
		t.Errorf("the hub was asked: %q", p)
	}
}

func TestCheckImageNewerStable(t *testing.T) {
	s := newServers(t, masterScript("1.3.0"), tags("latest", "dev", "1.4.0-dev.1", "1.3.9", "1.10.0", "1.3.1"))
	got := check(s, "1.3.0", "1.3.0", false)
	if len(got) != 1 || got[0] != "A newer dev-proxy image (1.10.0) is available. Run './start-proxy.sh update'." {
		t.Errorf("got %q", got)
	}
	if got := check(s, "1.3.0", "1.10.0", false); len(got) != 0 {
		t.Errorf("image is current: %q", got)
	}
	if got := check(s, "1.3.0", "1.11.0-dev.1", false); len(got) != 0 {
		t.Errorf("image is newer: %q", got)
	}
}

func TestCheckImageSkippedForCustomImage(t *testing.T) {
	s := newServers(t, masterScript("1.3.0"), tags("1.4.0"))
	if got := check(s, "1.3.0", "1.0.0", true); len(got) != 0 {
		t.Errorf("custom image: %q", got)
	}
	if got := check(s, "1.3.0", "", false); len(got) != 0 {
		t.Errorf("no container: %q", got)
	}
	if p := s.paths(); len(p) != 2 { // the master requests only
		t.Errorf("paths %q", p)
	}
}

func TestCheckTagsURLAsksFor100(t *testing.T) {
	if !strings.HasSuffix(TagsURL, "/tags/?page_size=100") {
		t.Errorf("TagsURL %q", TagsURL)
	}
	s := newServers(t, masterScript("1.3.0"), tags("1.3.0"))
	check(s, "1.3.0", "1.3.0", false)
	if p := s.paths(); len(p) != 2 || p[1] != "/tags/?page_size=100" {
		t.Errorf("paths %q", p)
	}
}

func TestCheckTimeouts(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(4 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	h := testhooks.Hooks{ScriptURL: slow.URL, TagsURL: slow.URL}
	start := time.Now()
	got := CheckForUpdates(context.Background(), HTTPClient(h), h, "1.3.0", "1.3.0", false, script, false)
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Errorf("took %s", d)
	}
	if len(got) != 0 {
		t.Errorf("got %q", got)
	}
}

func TestCheckHubTimeoutIsTwoSeconds(t *testing.T) {
	s := newServers(t, masterScript("1.3.0"), "")
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(4 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	s.h.TagsURL = slow.URL
	start := time.Now()
	check(s, "1.3.0", "1.0.0", false)
	if d := time.Since(start); d > 2500*time.Millisecond {
		t.Errorf("took %s", d)
	}
}

func TestCheckLogsCallsInShimFormat(t *testing.T) {
	s := newServers(t, masterScript("1.3.0"), tags("1.3.0"))
	s.h.CallLog = filepath.Join(t.TempDir(), "calls.log")
	check(s, "1.3.0", "1.3.0", false)
	b, err := os.ReadFile(s.h.CallLog)
	if err != nil {
		t.Fatal(err)
	}
	want := "curl " + s.h.ScriptURL + " match=master\ncurl " + s.h.TagsURL + " match=hub\n"
	if string(b) != want {
		t.Errorf("log:\n%s\nwant:\n%s", b, want)
	}
}

func TestFileURLsOnlyWithTestURL(t *testing.T) {
	f := filepath.Join(t.TempDir(), "master.sh")
	if err := os.WriteFile(f, []byte(masterScript("1.9.0")), 0o644); err != nil {
		t.Fatal(err)
	}
	h := testhooks.Hooks{ScriptURL: "file://" + f}
	got := CheckForUpdates(context.Background(), HTTPClient(h), h, "1.3.0", "", false, script, false)
	if len(got) != 1 {
		t.Errorf("file URL with a test URL: %q", got)
	}
	// No test URL: a file URL fails.
	if _, err := get(context.Background(), HTTPClient(testhooks.Hooks{}), "file://"+f, time.Second); err == nil {
		t.Error("file URL worked without a test URL")
	}
}

func TestScriptVersionParse(t *testing.T) {
	for in, want := range map[string]string{
		"VERSION=1.2.3\n":                       "1.2.3",
		"a\n  VERSION=\"1.2.3\" # x\nVERSION=9": "1.2.3 # x",
		"nothing":                               "",
		"X=1\nVERSION=\n":                       "",
	} {
		if got := ScriptVersion(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

// The update requests go through the proxy of HTTP_PROXY/HTTPS_PROXY, as
// curl did. net/http reads these variables once per process, so the
// requests run in a child process of this test binary with its own
// environment. The child asks for hosts under .invalid: only the proxy
// (a local test server) sees them; nothing reaches the network.
func TestHTTPClientUsesProxyFromEnvironment(t *testing.T) {
	if os.Getenv("DP_TEST_PROXY_CHILD") != "" {
		proxyChild(t)
		return
	}
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.Method == http.MethodConnect {
			seen = append(seen, "CONNECT "+r.Host)
		} else {
			seen = append(seen, r.Method+" "+r.URL.String())
		}
		mu.Unlock()
		if r.Method == http.MethodConnect {
			http.Error(w, "no tunnel in the test", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte("via proxy"))
	}))
	defer proxy.Close()

	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "REQUEST_METHOD":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "DP_TEST_PROXY_CHILD=1", "HTTP_PROXY="+proxy.URL, "HTTPS_PROXY="+proxy.URL)
	cmd := exec.Command(os.Args[0], "-test.run=^TestHTTPClientUsesProxyFromEnvironment$", "-test.count=1")
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"GET http://dev-proxy.invalid/start-proxy.sh", "CONNECT dev-proxy.invalid:443"}
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Errorf("the proxy saw %q, want %q", seen, want)
	}
}

func proxyChild(t *testing.T) {
	c := HTTPClient(testhooks.Hooks{})
	// Without a proxy function the requests below would leave the machine:
	// stop first.
	if tr, ok := c.Transport.(*hookTransport).base.(*http.Transport); !ok || tr.Proxy == nil {
		t.Fatal("the transport has no proxy function")
	}
	body, err := get(context.Background(), c, "http://dev-proxy.invalid/start-proxy.sh", 3*time.Second)
	if err != nil || string(body) != "via proxy" {
		t.Fatalf("http through the proxy: %q %v", body, err)
	}
	if _, err := get(context.Background(), c, "https://dev-proxy.invalid/start-proxy.sh", 3*time.Second); err == nil {
		t.Fatal("https: the test proxy refuses tunnels, but the request worked")
	}
}
