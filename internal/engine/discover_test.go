package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	rootless = "/run/user/1000/podman/podman.sock"
	rootful  = "/run/podman/podman.sock"
	dockerSk = "/var/run/docker.sock"
)

// pingTable builds a System whose Ping answers from a table keyed by socket
// path. A missing key means "no such file"; a PingInfo with a nil error
// answers; an error value is returned as is.
type answer struct {
	info PingInfo
	err  error
}

func tableSystem(env map[string]string, answers map[string]answer, links map[string]string) System {
	sys := fakeEnv(t0Home, env)
	sys.Readlink = func(p string) (string, error) {
		if l, ok := links[p]; ok {
			return l, nil
		}
		return "", os.ErrInvalid
	}
	sys.EvalSymlinks = func(p string) (string, error) {
		if l, ok := links[p]; ok {
			return l, nil
		}
		return p, nil
	}
	sys.Ping = func(ctx context.Context, host string) (PingInfo, error) {
		path := strings.TrimPrefix(host, "unix://")
		if l, ok := links[path]; ok {
			path = l
		}
		a, ok := answers[path]
		if !ok {
			return PingInfo{}, os.ErrNotExist
		}
		return a.info, a.err
	}
	return sys
}

const t0Home = "/nonexistent-home"

func TestDiscoverOrderPodmanFirst(t *testing.T) {
	sys := tableSystem(nil, map[string]answer{
		rootless: {info: PingInfo{Libpod: true}},
		rootful:  {info: PingInfo{Libpod: true}},
		dockerSk: {info: PingInfo{OperatingSystem: "Ubuntu"}},
	}, nil)
	eps, atts := Discover(context.Background(), sys)
	if len(atts) != 0 || len(eps) != 3 {
		t.Fatalf("eps=%v atts=%v", eps, atts)
	}
	want := []string{"Podman (rootless)", "Podman (rootful)", "Docker"}
	for i, w := range want {
		if eps[i].Desc != w {
			t.Errorf("eps[%d].Desc = %q, want %q", i, eps[i].Desc, w)
		}
	}
	if eps[0].Kind != Podman || !eps[0].Rootless || eps[0].Host != "unix://"+rootless || eps[0].Mount != rootless {
		t.Errorf("rootless: %+v", eps[0])
	}
	if eps[1].Rootless || eps[1].Mount != rootful {
		t.Errorf("rootful: %+v", eps[1])
	}
	if eps[2].Kind != Docker || eps[2].Mount != dockerSk {
		t.Errorf("docker: %+v", eps[2])
	}
}

func TestDiscoverSkipsDeniedSymlinkToRootfulPodman(t *testing.T) {
	denied := &os.PathError{Op: "dial", Path: rootful, Err: os.ErrPermission}
	sys := tableSystem(nil, map[string]answer{
		rootless: {info: PingInfo{Libpod: true}},
		rootful:  {err: denied},
	}, map[string]string{dockerSk: rootful})
	eps, atts := Discover(context.Background(), sys)
	if len(eps) != 1 || eps[0].Desc != "Podman (rootless)" {
		t.Fatalf("eps=%v", eps)
	}
	if len(atts) != 1 || !errors.Is(atts[0].Err, os.ErrPermission) || atts[0].Host != "unix://"+rootful {
		t.Fatalf("atts=%v", atts)
	}
}

func TestDiscoverDockerSockAnsweringAsPodmanCountsOnce(t *testing.T) {
	// No symlink information, but the docker socket answers as Podman.
	sys := tableSystem(nil, map[string]answer{
		rootful:  {info: PingInfo{Libpod: true}},
		dockerSk: {info: PingInfo{Libpod: true}},
	}, nil)
	eps, _ := Discover(context.Background(), sys)
	if len(eps) != 1 || eps[0].Kind != Podman || eps[0].Desc != "Podman (rootful)" {
		t.Fatalf("eps=%v", eps)
	}
	// Only the docker socket answers, as Podman: it is the Podman endpoint.
	sys = tableSystem(nil, map[string]answer{dockerSk: {info: PingInfo{Libpod: true}}}, nil)
	eps, _ = Discover(context.Background(), sys)
	if len(eps) != 1 || eps[0].Kind != Podman || eps[0].Host != "unix://"+dockerSk || eps[0].Mount != dockerSk {
		t.Fatalf("eps=%v", eps)
	}
}

func TestDiscoverDockerDesktopMountsVarRun(t *testing.T) {
	sys := tableSystem(map[string]string{"DOCKER_HOST": "unix:///home/u/.docker/desktop/docker.sock"},
		map[string]answer{"/home/u/.docker/desktop/docker.sock": {info: PingInfo{OperatingSystem: "Docker Desktop"}}}, nil)
	eps, _ := Discover(context.Background(), sys)
	if len(eps) != 1 || eps[0].Mount != dockerSk {
		t.Fatalf("eps=%v", eps)
	}
}

func TestDiscoverDarwinDockerMountsVarRun(t *testing.T) {
	sys := tableSystem(map[string]string{"DOCKER_HOST": "unix:///Users/u/.colima/docker.sock"},
		map[string]answer{"/Users/u/.colima/docker.sock": {info: PingInfo{OperatingSystem: "Ubuntu"}}}, nil)
	sys.GOOS = "darwin"
	eps, _ := Discover(context.Background(), sys)
	if len(eps) != 1 || eps[0].Mount != dockerSk || eps[0].Rootless {
		t.Fatalf("eps=%v", eps)
	}
}

func TestDiscoverRootlessDockerMountsItsSocket(t *testing.T) {
	sk := "/run/user/1000/docker.sock"
	sys := tableSystem(map[string]string{"DOCKER_HOST": "unix://" + sk},
		map[string]answer{sk: {info: PingInfo{OperatingSystem: "Fedora Linux"}}}, nil)
	eps, _ := Discover(context.Background(), sys)
	if len(eps) != 1 || eps[0].Mount != sk || eps[0].Desc != "Docker" {
		t.Fatalf("eps=%v", eps)
	}
}

func TestDiscoverDockerContextDesc(t *testing.T) {
	cfg := t.TempDir()
	writeContext(t, cfg, "colima", "unix:///c/docker.sock")
	sys := tableSystem(map[string]string{"DOCKER_CONFIG": cfg, "DOCKER_CONTEXT": "colima"},
		map[string]answer{"/c/docker.sock": {}}, nil)
	eps, _ := Discover(context.Background(), sys)
	if len(eps) != 1 || eps[0].Desc != "Docker (context colima)" {
		t.Fatalf("eps=%v", eps)
	}
}

func TestDiscoverBadDockerHostIsAnAttempt(t *testing.T) {
	sys := tableSystem(map[string]string{"DOCKER_HOST": "tcp://h:1"}, nil, nil)
	eps, atts := Discover(context.Background(), sys)
	if len(eps) != 0 || len(atts) != 3 {
		t.Fatalf("eps=%v atts=%v", eps, atts)
	}
	if last := atts[2]; !strings.Contains(last.Err.Error(), "tcp") {
		t.Fatalf("last attempt: %v", last)
	}
}

func TestDiscoverNoneReturnsAttempts(t *testing.T) {
	eps, atts := Discover(context.Background(), tableSystem(nil, nil, nil))
	if len(eps) != 0 {
		t.Fatalf("eps=%v", eps)
	}
	want := []string{"unix://" + rootless, "unix://" + rootful, "unix://" + dockerSk}
	if len(atts) != 3 {
		t.Fatalf("atts=%v", atts)
	}
	for i, w := range want {
		if atts[i].Host != w || atts[i].Err == nil {
			t.Errorf("atts[%d]=%v, want host %s", i, atts[i], w)
		}
	}
}

func TestOSSystemPing(t *testing.T) {
	dir, err := os.MkdirTemp("", "dpsock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sk := filepath.Join(dir, "e.sock")
	ln, err := net.Listen("unix", sk)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.41")
		_, _ = fmt.Fprint(w, "OK")
	})
	mux.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"OperatingSystem":"Docker Desktop"}`)
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	info, err := OSSystem().Ping(context.Background(), "unix://"+sk)
	if err != nil {
		t.Fatal(err)
	}
	if info.Libpod || info.APIVersion != "1.41" || info.OperatingSystem != "Docker Desktop" {
		t.Fatalf("info=%+v", info)
	}
}

func TestOSSystemPingLibpodSkipsInfo(t *testing.T) {
	dir, err := os.MkdirTemp("", "dpsock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sk := filepath.Join(dir, "p.sock")
	ln, err := net.Listen("unix", sk)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Libpod-Api-Version", "5.0.0")
		_, _ = fmt.Fprint(w, "OK")
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	info, err := OSSystem().Ping(context.Background(), "unix://"+sk)
	if err != nil || !info.Libpod {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}

func TestOSSystemPingMissingSocket(t *testing.T) {
	_, err := OSSystem().Ping(context.Background(), "unix:///nonexistent/dp.sock")
	if err == nil {
		t.Fatal("want an error")
	}
}

// A fake EvalSymlinks that fails like on a host where /run/podman is not
// searchable: the symlink must still match its target through Readlink.
func TestDiscoverDeniedSymlinkWhenEvalSymlinksFails(t *testing.T) {
	denied := &os.PathError{Op: "dial", Path: rootful, Err: os.ErrPermission}
	sys := tableSystem(nil, map[string]answer{
		rootless: {info: PingInfo{Libpod: true}},
		rootful:  {err: denied},
	}, map[string]string{dockerSk: rootful})
	sys.EvalSymlinks = func(p string) (string, error) {
		if p == dockerSk {
			return "", &os.PathError{Op: "lstat", Path: rootful, Err: os.ErrPermission}
		}
		return p, nil
	}
	eps, atts := Discover(context.Background(), sys)
	if len(eps) != 1 || eps[0].Desc != "Podman (rootless)" {
		t.Fatalf("eps=%v", eps)
	}
	if len(atts) != 1 || atts[0].Host != "unix://"+rootful {
		t.Fatalf("want one attempt, atts=%v", atts)
	}
}

func TestResolveRealSymlinkIntoDeniedFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can search every folder")
	}
	dir, err := os.MkdirTemp("", "dpres")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(dir, "d"), 0o700)
		_ = os.RemoveAll(dir)
	})
	d := filepath.Join(dir, "d")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(d, "p.sock")
	link := filepath.Join(dir, "docker.sock")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	relLink := filepath.Join(dir, "rel.sock")
	if err := os.Symlink("d/p.sock", relLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0); err != nil {
		t.Fatal(err)
	}
	sys := OSSystem()
	if _, err := sys.EvalSymlinks(link); err == nil {
		t.Skip("EvalSymlinks does not fail on this host")
	}
	if got := resolvePath(sys, link); got != target {
		t.Errorf("absolute link: got %q, want %q", got, target)
	}
	if got := resolvePath(sys, relLink); got != target {
		t.Errorf("relative link: got %q, want %q", got, target)
	}
}
