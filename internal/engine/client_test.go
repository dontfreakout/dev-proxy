package engine

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// serveEngine starts an HTTP server on a unix socket in a short temporary
// folder and returns the unix:// host.
func serveEngine(t *testing.T, h http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dpe")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "e.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "unix://" + sock
}

func TestConnectRejectsOldAPI(t *testing.T) {
	host := serveEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.39")
		_, _ = io.WriteString(w, "OK")
	}))
	_, err := Connect(context.Background(), Endpoint{Kind: Docker, Host: host, Desc: "Docker"}, OSSystem())
	want := "Docker uses engine API 1.39; dev-proxy needs 1.40 or later (Docker 19.03, Podman 3)"
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
	}
}

// A socket that accepts connections but never answers must not hang Connect.
func TestConnectTimesOutOnSilentSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "dpe")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "e.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c) // keep it open, never answer
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})

	old := connectTimeout
	connectTimeout = 300 * time.Millisecond
	t.Cleanup(func() { connectTimeout = old })

	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := Connect(context.Background(), Endpoint{Kind: Docker, Host: "unix://" + sock, Desc: "Docker"}, OSSystem())
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Connect to a silent socket succeeded")
		}
		if !strings.Contains(err.Error(), "did not answer") {
			t.Errorf("error %q does not say that the engine did not answer", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("Connect took %s", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Connect hangs on a socket that never answers")
	}
}

func TestConnectNegotiatesAPIVersion(t *testing.T) {
	var paths []string
	var mu sync.Mutex
	host := serveEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Api-Version", "1.41")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = io.WriteString(w, "OK")
		case strings.HasSuffix(r.URL.Path, "/networks/n"):
			_, _ = io.WriteString(w, `{"Name":"n","Id":"x"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	c, err := Connect(context.Background(), Endpoint{Kind: Docker, Host: host, Desc: "Docker"}, OSSystem())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if ok, err := c.NetworkExists(context.Background(), "n"); err != nil || !ok {
		t.Fatalf("NetworkExists: %v %v", ok, err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := "/v1.41/networks/n"
	found := false
	for _, p := range paths {
		if p == want {
			found = true
		}
	}
	if !found {
		t.Errorf("no request to %s (negotiated version); requests: %q", want, paths)
	}
}

func TestCreateSendsTheRunContract(t *testing.T) {
	var body map[string]any
	var query string
	host := serveEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.41")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = io.WriteString(w, "OK")
		case strings.HasSuffix(r.URL.Path, "/containers/create"):
			query = r.URL.RawQuery
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"abc","Warnings":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	c, err := Connect(context.Background(), Endpoint{Kind: Podman, Host: host, Desc: "Podman"}, OSSystem())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	err = c.Create(context.Background(), CreateSpec{
		Name: "n", Image: "img", Network: "net",
		Env:           []string{"HTTP_PORT=80", "HTTPS_PORT=443", "AUTOCERT=shared"},
		Ports:         []int{80, 443},
		Binds:         []string{"/s:/tmp/docker.sock:ro", "/c:/etc/nginx/certs:z"},
		SecurityOpt:   []string{"label=disable"},
		RestartPolicy: "unless-stopped",
	})
	if err != nil {
		t.Fatal(err)
	}
	if query != "name=n" {
		t.Errorf("query %q", query)
	}
	cfg := body["HostConfig"].(map[string]any)
	if cfg["NetworkMode"] != "net" {
		t.Errorf("NetworkMode %v", cfg["NetworkMode"])
	}
	if rp := cfg["RestartPolicy"].(map[string]any); rp["Name"] != "unless-stopped" {
		t.Errorf("RestartPolicy %v", rp)
	}
	pb := cfg["PortBindings"].(map[string]any)
	for _, p := range []string{"80", "443"} {
		b := pb[p+"/tcp"].([]any)[0].(map[string]any)
		if b["HostPort"] != p || b["HostIp"] != "" {
			t.Errorf("binding %s: %v", p, b)
		}
	}
	if binds := cfg["Binds"].([]any); len(binds) != 2 || binds[0] != "/s:/tmp/docker.sock:ro" {
		t.Errorf("Binds %v", binds)
	}
	if so := cfg["SecurityOpt"].([]any); len(so) != 1 || so[0] != "label=disable" {
		t.Errorf("SecurityOpt %v", so)
	}
	ex := body["ExposedPorts"].(map[string]any)
	if _, ok := ex["80/tcp"]; !ok || len(ex) != 2 {
		t.Errorf("ExposedPorts %v", ex)
	}
	if _, ok := body["NetworkingConfig"].(map[string]any)["EndpointsConfig"].(map[string]any)["net"]; !ok {
		t.Errorf("no endpoint for net: %v", body["NetworkingConfig"])
	}
}

func pullWith(t *testing.T, stream string) error {
	t.Helper()
	host := serveEngine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.41")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = io.WriteString(w, "OK")
		case strings.HasSuffix(r.URL.Path, "/images/create"):
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, stream)
		default:
			http.NotFound(w, r)
		}
	}))
	c, err := Connect(context.Background(), Endpoint{Kind: Podman, Host: host, Desc: "Podman"}, OSSystem())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	return c.Pull(context.Background(), "docker.io/library/img:1")
}

func TestPullStreamErrors(t *testing.T) {
	progress := `{"status":"Pulling from library/img"}` + "\n" +
		`{"status":"Downloading","progressDetail":{"current":1,"total":2},"id":"abc"}` + "\n" +
		`{"status":"Status: Downloaded newer image"}` + "\n"
	for name, tc := range map[string]struct {
		stream  string
		wantErr string // empty: no error
	}{
		"progress only":      {progress, ""},
		"error only":         {progress + `{"error":"pull access denied"}` + "\n", "pull access denied"},
		"error detail":       {progress + `{"errorDetail":{"message":"manifest unknown"},"error":""}` + "\n", "manifest unknown"},
		"error detail alone": {`{"errorDetail":{"message":"boom"}}` + "\n", "boom"},
		"podman body":        {progress + `{"cause":"x","message":"image not known","response":500}` + "\n", "image not known"},
		"message ok code":    {`{"message":"note","response":200}` + "\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := pullWith(t, tc.stream)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("got %v, want an error with %q", err, tc.wantErr)
			}
		})
	}
}
