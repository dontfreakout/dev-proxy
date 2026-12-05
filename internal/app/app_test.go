package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dontfreakout/dev-proxy/internal/buildinfo"
	"github.com/dontfreakout/dev-proxy/internal/certinstall"
	"github.com/dontfreakout/dev-proxy/internal/config"
	"github.com/dontfreakout/dev-proxy/internal/engine"
	"github.com/dontfreakout/dev-proxy/internal/engine/enginetest"
	"github.com/dontfreakout/dev-proxy/internal/setup"
	"github.com/dontfreakout/dev-proxy/internal/update"
)

var (
	rootlessPodman = engine.Endpoint{Kind: engine.Podman, Rootless: true,
		Host: "unix:///run/user/1000/podman/podman.sock", Mount: "/run/user/1000/podman/podman.sock", Desc: "Podman (rootless)"}
	docker = engine.Endpoint{Kind: engine.Docker,
		Host: "unix:///var/run/docker.sock", Mount: "/var/run/docker.sock", Desc: "Docker"}
)

const script = "./start-proxy.sh"

// harness runs app.Run against fake engines in a temp folder.
type harness struct {
	t           *testing.T
	home        string
	env         map[string]string
	found       []engine.Endpoint
	fakes       map[string]*enginetest.Fake // by Host
	connectErr  map[string]error
	out, err    bytes.Buffer
	terminal    bool // stdout is a terminal
	interactive bool // stdin and stdout are terminals
	prompt      *fakePrompt
	beforeUpd   func(ctx context.Context, args []string) (int, bool)
	attempts    []engine.Attempt
	pinned      []string // the pinned host of each discovery
	// selfUpdate wires the real self-update step into "update", with the
	// fake hand-over below.
	selfUpdate  bool
	handovers   []handoverCall
	handoverErr error
	// cert is the fake system of cert-install. It never runs a real command.
	cert *fakeCert

	mu   sync.Mutex
	hits []string // paths asked from the release server
}

type handoverCall struct {
	script string
	args   []string
	env    []string
}

func newHarness(t *testing.T, eps ...engine.Endpoint) *harness {
	t.Helper()
	if len(eps) == 0 {
		eps = []engine.Endpoint{rootlessPodman}
	}
	home := t.TempDir()
	h := &harness{
		t:    t,
		home: home,
		env: map[string]string{
			"XDG_CONFIG_HOME": filepath.Join(home, "cfg"),
			// Unit tests never reach the network: the update check fails at once.
			"DEV_PROXY_TEST_OFFLINE": "1",
		},
		found:      eps,
		fakes:      map[string]*enginetest.Fake{},
		connectErr: map[string]error{},
	}
	for _, ep := range eps {
		h.fakes[ep.Host] = enginetest.New()
	}
	return h
}

func (h *harness) fake() *enginetest.Fake { return h.fakes[h.found[0].Host] }

func (h *harness) configPath() string {
	return filepath.Join(h.home, "cfg", "dev-proxy", "config.yaml")
}

func (h *harness) certsDir() string { return filepath.Join(h.home, "cfg", "dev-proxy", "certs") }

func (h *harness) run(args ...string) int {
	h.t.Helper()
	h.out.Reset()
	h.err.Reset()
	env := Env{
		Getenv:      func(k string) string { return h.env[k] },
		Stdin:       strings.NewReader(""),
		Stdout:      &h.out,
		Stderr:      &h.err,
		Home:        h.home,
		Script:      script,
		Terminal:    h.terminal,
		Interactive: h.interactive,
		Discover: func(_ context.Context, pinned string) ([]engine.Endpoint, []engine.Attempt) {
			h.pinned = append(h.pinned, pinned)
			return h.found, h.attempts
		},
		Connect: func(_ context.Context, ep engine.Endpoint) (engine.Client, error) {
			if err := h.connectErr[ep.Host]; err != nil {
				return nil, err
			}
			return certsGuard{Fake: h.fakes[ep.Host], dir: h.certsDir()}, nil
		},
		SuggestPorts: func(engine.Endpoint) setup.Ports { return setup.Ports{HTTP: 8081, HTTPS: 8444} },
		BeforeUpdate: h.beforeUpd,
		Environ:      h.environ,
		Handover: func(script string, args, env []string) error {
			h.handovers = append(h.handovers, handoverCall{script, args, env})
			return h.handoverErr
		},
	}
	if h.cert == nil {
		h.cert = newFakeCert(certinstall.OSInfo{GOOS: "linux", ID: "debian"})
	}
	env.Cert = h.cert.system()
	if h.prompt != nil {
		env.Prompt = h.prompt
	}
	if h.selfUpdate {
		env.BeforeUpdate = selfUpdateFirst(env)
	}
	return Run(context.Background(), args, env)
}

// environ is the process environment of the test run: h.env as K=V.
func (h *harness) environ() []string {
	var out []string
	for k, v := range h.env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// certsGuard is the fake engine with the check of controller note 7: a
// container is created only after the certs folder exists (bash "_init" ran
// "mkdir -p" first), because the container mounts it.
type certsGuard struct {
	*enginetest.Fake
	dir string
}

func (g certsGuard) Create(ctx context.Context, spec engine.CreateSpec) error {
	if st, err := os.Stat(g.dir); err != nil || !st.IsDir() {
		return fmt.Errorf("test: create of %s before the certs folder %s exists", spec.Name, g.dir)
	}
	return g.Fake.Create(ctx, spec)
}

func (h *harness) writeConfig(f config.File) {
	h.t.Helper()
	if err := config.Save(h.configPath(), f); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) readConfig() (config.File, bool) {
	h.t.Helper()
	f, ok, err := config.Load(h.configPath())
	if err != nil {
		h.t.Fatal(err)
	}
	return f, ok
}

func container(name, state string, http, https string) engine.Container {
	return engine.Container{
		Name: name, State: state,
		Env:           map[string]string{"HTTP_PORT": http, "HTTPS_PORT": https, "AUTOCERT": "shared"},
		HostPorts:     []string{http, https},
		RestartPolicy: "unless-stopped",
	}
}

type fakePrompt struct {
	choice int
	ports  setup.Ports
	asked  []string
}

func (f *fakePrompt) Choose(q string, _ []string, _ int) (int, error) {
	f.asked = append(f.asked, q)
	return f.choice, nil
}

func (f *fakePrompt) Ports(q string, def setup.Ports) (setup.Ports, error) {
	f.asked = append(f.asked, q)
	if f.ports != (setup.Ports{}) {
		return f.ports, nil
	}
	return def, nil
}

func TestAppVersion(t *testing.T) {
	h := newHarness(t)
	if code := h.run("-v"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := h.out.String(); got != "dev-proxy version "+buildinfo.Version+"\n" {
		t.Errorf("output %q", got)
	}
}

func TestAppHelpNamesTheScript(t *testing.T) {
	h := newHarness(t)
	if code := h.run("start", "--help"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.HasPrefix(h.out.String(), "Usage: ./start-proxy.sh [options] [command]\n") {
		t.Errorf("output %q", h.out.String())
	}
	if len(h.fake().Recorded()) != 0 {
		t.Error("help reached the engine")
	}
}

func TestAppUsageErrorExitsOne(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"--bogus"}, {"-s"}, {"list", "stop"}} {
		if code := h.run(args...); code != 1 {
			t.Errorf("%q: exit %d", args, code)
		}
		lines := strings.Split(strings.TrimRight(h.err.String(), "\n"), "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "./start-proxy.sh: ") ||
			lines[1] != "Run './start-proxy.sh --help' for help." {
			t.Errorf("%q: stderr %q", args, h.err.String())
		}
		if h.out.Len() != 0 {
			t.Errorf("%q: stdout %q", args, h.out.String())
		}
	}
	if code := h.run("--bogus"); code != 1 || !strings.HasPrefix(h.err.String(), "./start-proxy.sh: unknown option --bogus\n") {
		t.Errorf("unknown option: %d %q", code, h.err.String())
	}
}

func TestAppUnknownWordWarnsAndStarts(t *testing.T) {
	h := newHarness(t)
	if code := h.run("go", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if !strings.HasPrefix(h.err.String(), "Unknown command 'go', starting the proxy (see --help).\n") {
		t.Errorf("stderr %q", h.err.String())
	}
	if h.fake().Containers["dp-unit-proxy"].State != "running" {
		t.Errorf("proxy not started; calls %q", h.fake().Recorded())
	}
}

func TestAppStartUsesTodaysDefaults(t *testing.T) {
	h := newHarness(t, docker)
	if code := h.run("-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	c := h.fake().Containers["dp-unit-proxy"]
	if c.Env["HTTP_PORT"] != "80" || c.Env["HTTPS_PORT"] != "443" {
		t.Errorf("Docker defaults: %+v", c.Env)
	}

	h = newHarness(t, rootlessPodman)
	if code := h.run("-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	c = h.fake().Containers["dp-unit-proxy"]
	if c.Env["HTTP_PORT"] != "8080" || c.Env["HTTPS_PORT"] != "8443" {
		t.Errorf("rootless Podman defaults: %+v", c.Env)
	}
}

func TestAppPortOptionsAndEnvironment(t *testing.T) {
	h := newHarness(t, docker)
	h.env["SECURE_PORT"] = "7443"
	if code := h.run("-c", "dp-unit-proxy", "-n", "dp_unit_net", "-i", "7080"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	c := h.fake().Containers["dp-unit-proxy"]
	if !reflect.DeepEqual(c.HostPorts, []string{"7080", "7443"}) {
		t.Errorf("ports %q", c.HostPorts)
	}
}

// The folder exists before the create (certsGuard fails the create
// otherwise), with mode 0755.
func TestAppCreatesCertsDir(t *testing.T) {
	h := newHarness(t)
	if code := h.run("-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	st, err := os.Stat(h.certsDir())
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0o755 {
		t.Fatalf("certs dir: %v %v", st, err)
	}
}

func TestAppWritesConfigOnCreateForDefaultName(t *testing.T) {
	h := newHarness(t)
	if code := h.run("-s", "9443"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if _, ok := h.fake().Containers["dev-proxy"]; !ok {
		t.Fatalf("no dev-proxy container; calls %q", h.fake().Recorded())
	}
	f, ok := h.readConfig()
	want := config.File{Engine: "podman", HTTPPort: 8080, HTTPSPort: 9443}
	if !ok || f != want {
		t.Errorf("config %+v %v, want %+v", f, ok, want)
	}
}

// DEV_PROXY_TEST_DEFAULT_CONTAINER and _NETWORK replace the default names,
// so integration tests can use the config file without the real names.
func TestAppTestDefaultNamesCountAsConfigured(t *testing.T) {
	h := newHarness(t)
	h.env["DEV_PROXY_TEST_DEFAULT_CONTAINER"] = "dp-test-proxy"
	h.env["DEV_PROXY_TEST_DEFAULT_NETWORK"] = "dp_test_net"
	if code := h.run(); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if _, ok := h.fake().Containers["dp-test-proxy"]; !ok {
		t.Fatalf("no dp-test-proxy container; calls %q", h.fake().Recorded())
	}
	if !h.fake().Networks["dp_test_net"] {
		t.Error("no dp_test_net network")
	}
	if _, ok := h.readConfig(); !ok {
		t.Error("no config file for the test default names")
	}
}

func TestAppNeverWritesConfigForOtherContainer(t *testing.T) {
	for _, args := range [][]string{
		{"-c", "dp-unit-proxy"},
		{"-n", "dp_unit_net"},
		{"update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"},
	} {
		h := newHarness(t)
		if code := h.run(args...); code != 0 {
			t.Fatalf("%q: exit %d; stderr %q", args, code, h.err.String())
		}
		if _, err := os.Stat(h.configPath()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%q: config file written (%v)", args, err)
		}
	}
	// Also no import of another existing container.
	h := newHarness(t)
	h.fake().Containers["dp-unit-proxy"] = container("dp-unit-proxy", "running", "18080", "18443")
	h.fake().Networks["dp_unit_net"] = true
	if code := h.run("list", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(h.configPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("config file written for another container (%v)", err)
	}
}

func TestAppImportsExistingContainer(t *testing.T) {
	h := newHarness(t)
	h.fake().Containers["dev-proxy"] = container("dev-proxy", "running", "18080", "18443")
	h.fake().Networks["proxy_network"] = true
	if code := h.run("list"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	f, ok := h.readConfig()
	want := config.File{Engine: "podman", HTTPPort: 18080, HTTPSPort: 18443}
	if !ok || f != want {
		t.Errorf("config %+v %v, want %+v", f, ok, want)
	}
	if !strings.Contains(h.out.String(), h.configPath()) {
		t.Errorf("no note with the path %s in %q", h.configPath(), h.out.String())
	}
	// The second run has a file: no second note.
	_ = h.run("list")
	if strings.Contains(h.out.String(), h.configPath()) {
		t.Errorf("second run repeats the note: %q", h.out.String())
	}
}

func TestAppMismatchNote(t *testing.T) {
	h := newHarness(t)
	h.fake().Containers["dev-proxy"] = container("dev-proxy", "running", "8080", "8443")
	h.fake().Networks["proxy_network"] = true
	h.writeConfig(config.File{Engine: "podman", HTTPPort: 80, HTTPSPort: 443})
	if code := h.run(); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	out := h.out.String()
	if !strings.Contains(out, "8080/8443") || !strings.Contains(out, "80/443") || !strings.Contains(out, "update") {
		t.Errorf("no mismatch note: %q", out)
	}
	if f, _ := h.readConfig(); f.HTTPPort != 80 {
		t.Errorf("start of an existing container changed the file: %+v", f)
	}
	if got := h.fake().Containers["dev-proxy"].HostPorts; !reflect.DeepEqual(got, []string{"8080", "8443"}) {
		t.Errorf("container changed: %q", got)
	}

	// An option that differs from the running container gives the note too,
	// and the file stays as it is.
	h.writeConfig(config.File{Engine: "podman", HTTPPort: 8080, HTTPSPort: 8443})
	_ = h.run("start", "-s", "19443")
	if !strings.Contains(h.out.String(), "8080/19443") {
		t.Errorf("no note for the option: %q", h.out.String())
	}
	if f, _ := h.readConfig(); f.HTTPSPort != 8443 {
		t.Errorf("option changed the file: %+v", f)
	}

	// Same ports: no note.
	_ = h.run()
	if strings.Contains(h.out.String(), "update") {
		t.Errorf("note without a difference: %q", h.out.String())
	}
}

func TestAppUpdateKeepsPortsWithoutOptions(t *testing.T) {
	h := newHarness(t)
	h.fake().Containers["dp-unit-proxy"] = container("dp-unit-proxy", "running", "18080", "18443")
	h.fake().Networks["dp_unit_net"] = true
	if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	// The pull comes first: a failed or slow pull leaves the old proxy running.
	want := []string{
		"pull dontfreakout/dev-proxy:latest",
		"stop dp-unit-proxy",
		"remove dp-unit-proxy",
		"network remove dp_unit_net",
		"network create dp_unit_net",
		"create dp-unit-proxy",
		"start dp-unit-proxy",
		"exec dp-unit-proxy /app/check-root-ca.sh",
	}
	if got := h.fake().Recorded(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls:\n got %q\nwant %q", got, want)
	}
	c := h.fake().Containers["dp-unit-proxy"]
	if !reflect.DeepEqual(c.HostPorts, []string{"18080", "18443"}) || c.Env["HTTP_PORT"] != "18080" {
		t.Errorf("ports not kept: %+v", c)
	}

	// An option wins for its port; the other one comes from the old container.
	_ = h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net", "-s", "9443")
	if got := h.fake().Containers["dp-unit-proxy"].HostPorts; !reflect.DeepEqual(got, []string{"18080", "9443"}) {
		t.Errorf("option and old port: %q", got)
	}
}

// The ports of the config file belong to the configured container: "update"
// of another container keeps its own ports (as in bash 1.3.0), so it never
// moves to the ports of the main proxy. The engine of the file still counts.
func TestAppOtherContainerIgnoresConfigPorts(t *testing.T) {
	h := newHarness(t, rootlessPodman, docker)
	h.writeConfig(config.File{Engine: "docker", HTTPPort: 8080, HTTPSPort: 8443})
	h.fakes[docker.Host].Containers["dp-unit-proxy"] = container("dp-unit-proxy", "running", "18080", "18443")
	if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if got := h.fakes[docker.Host].Containers["dp-unit-proxy"].HostPorts; !reflect.DeepEqual(got, []string{"18080", "18443"}) {
		t.Errorf("ports %q", got)
	}
	if len(h.fakes[rootlessPodman.Host].Containers) != 0 {
		t.Error("the engine of the config file was not used")
	}
	// A new other container gets the defaults, not the file ports.
	_ = h.run("-c", "dp-other", "-n", "dp_unit_net")
	if got := h.fakes[docker.Host].Containers["dp-other"].HostPorts; !reflect.DeepEqual(got, []string{"80", "443"}) {
		t.Errorf("new other container ports %q", got)
	}
}

// For the configured container, "update" takes the file before the old
// container, and writes the file.
func TestAppUpdateUsesConfigFile(t *testing.T) {
	h := newHarness(t)
	h.fake().Containers["dev-proxy"] = container("dev-proxy", "running", "18080", "18443")
	h.writeConfig(config.File{Engine: "podman", HTTPPort: 8080, HTTPSPort: 8443})
	if code := h.run("update", "-i", "8081"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if got := h.fake().Containers["dev-proxy"].HostPorts; !reflect.DeepEqual(got, []string{"8081", "8443"}) {
		t.Errorf("ports %q", got)
	}
	if f, _ := h.readConfig(); f.HTTPPort != 8081 || f.HTTPSPort != 8443 {
		t.Errorf("config %+v", f)
	}
}

// The seam for the launcher self-update runs first in "update"; when it
// reports that it is done (a hand-over), nothing else runs.
func TestAppUpdateRunsBeforeUpdateFirst(t *testing.T) {
	h := newHarness(t)
	var gotArgs []string
	h.beforeUpd = func(_ context.Context, args []string) (int, bool) {
		gotArgs = args
		if len(h.fake().Recorded()) != 0 {
			t.Error("the engine was used before the self-update")
		}
		return 0, false
	}
	if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !reflect.DeepEqual(gotArgs, []string{"update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"}) {
		t.Errorf("args %q", gotArgs)
	}
	if _, ok := h.fake().Containers["dp-unit-proxy"]; !ok {
		t.Error("container not created")
	}

	h = newHarness(t)
	h.beforeUpd = func(context.Context, []string) (int, bool) { return 0, true }
	if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := h.fake().Recorded(); len(got) != 0 {
		t.Errorf("hand-over run still used the engine: %q", got)
	}

	h = newHarness(t)
	called := false
	h.beforeUpd = func(context.Context, []string) (int, bool) { called = true; return 0, false }
	_ = h.run("-c", "dp-unit-proxy", "-n", "dp_unit_net")
	if called {
		t.Error("start ran the update seam")
	}
}

func TestAppStopFailureExitsOne(t *testing.T) {
	h := newHarness(t)
	h.fake().Containers["dp-unit-proxy"] = container("dp-unit-proxy", "running", "80", "443")
	h.fake().Errors["stop"] = errors.New("permission denied")
	if code := h.run("stop", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	want := "permission denied\nCould not stop the container dp-unit-proxy.\n"
	if got := h.err.String(); got != want {
		t.Errorf("stderr %q, want %q", got, want)
	}
}

func TestAppStopAndUninstall(t *testing.T) {
	h := newHarness(t)
	h.fake().Containers["dp-unit-proxy"] = container("dp-unit-proxy", "running", "80", "443")
	h.fake().Networks["dp_unit_net"] = true
	if code := h.run("stop", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("stop: exit %d", code)
	}
	if h.fake().Containers["dp-unit-proxy"].State != "exited" {
		t.Error("not stopped")
	}
	if code := h.run("uninstall", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("uninstall: exit %d", code)
	}
	if len(h.fake().Containers)+len(h.fake().Networks) != 0 {
		t.Errorf("left over: %+v %+v", h.fake().Containers, h.fake().Networks)
	}
	for _, c := range h.fake().Recorded() {
		if strings.HasPrefix(c, "pull") || strings.HasPrefix(c, "create") {
			t.Errorf("stop/uninstall called %q", c)
		}
	}
}

func TestAppListPrintsFooter(t *testing.T) {
	h := newHarness(t)
	h.fake().Containers["dp-unit-proxy"] = container("dp-unit-proxy", "running", "18080", "18443")
	if code := h.run("list", "-c", "dp-unit-proxy", "-n", "dp_unit_net", "-s", "1"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.out.String(), "http://localhost:18080 or https://localhost:18443") {
		t.Errorf("output %q", h.out.String())
	}
}

// A broken config file stops the command with an error that names the file,
// and is never overwritten.
func TestAppBrokenConfigStopsWithoutSave(t *testing.T) {
	h := newHarness(t)
	if err := os.MkdirAll(filepath.Dir(h.configPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	broken := "engine: podman\nhttp_port: [\n"
	if err := os.WriteFile(h.configPath(), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"start", "update", "list"} {
		if code := h.run(cmd); code != 1 {
			t.Errorf("%s: exit %d", cmd, code)
		}
		if !strings.Contains(h.err.String(), h.configPath()) {
			t.Errorf("%s: stderr %q does not name the file", cmd, h.err.String())
		}
		b, _ := os.ReadFile(h.configPath())
		if string(b) != broken {
			t.Errorf("%s: file changed: %q", cmd, b)
		}
		if got := h.fake().Recorded(); len(got) != 0 {
			t.Errorf("%s: engine used: %q", cmd, got)
		}
	}
}

func TestAppNoEngineExitsOne(t *testing.T) {
	h := newHarness(t)
	h.found = nil
	if code := h.run(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.err.String(), "no container engine found") {
		t.Errorf("stderr %q", h.err.String())
	}
}

func TestAppConnectErrorExitsOne(t *testing.T) {
	h := newHarness(t)
	h.connectErr[rootlessPodman.Host] = errors.New("Podman (rootless) uses engine API 1.39; dev-proxy needs 1.40 or later (Docker 19.03, Podman 3)")
	if code := h.run("list"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.err.String(), "uses engine API 1.39") {
		t.Errorf("stderr %q", h.err.String())
	}
}

// With two engines and no choice, the engine that has the container wins.
func TestAppPicksEngineWithContainer(t *testing.T) {
	h := newHarness(t, rootlessPodman, docker)
	h.fakes[docker.Host].Containers["dev-proxy"] = container("dev-proxy", "exited", "80", "443")
	if code := h.run(); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if got := h.fakes[docker.Host].Containers["dev-proxy"].State; got != "running" {
		t.Errorf("Docker container not started: %s", got)
	}
	if len(h.fakes[rootlessPodman.Host].Containers) != 0 {
		t.Error("a container was created in Podman")
	}
	if f, _ := h.readConfig(); f.Engine != "docker" {
		t.Errorf("import: %+v", f)
	}
}

// First setup in a terminal: the questions run, and the answers are saved.
func TestAppFirstSetupAsksInTerminal(t *testing.T) {
	h := newHarness(t, rootlessPodman, docker)
	h.interactive = true
	h.prompt = &fakePrompt{choice: 1, ports: setup.Ports{HTTP: 8888, HTTPS: 9999}}
	if code := h.run(); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if len(h.prompt.asked) != 2 {
		t.Errorf("questions %q", h.prompt.asked)
	}
	c, ok := h.fakes[docker.Host].Containers["dev-proxy"]
	if !ok || !reflect.DeepEqual(c.HostPorts, []string{"8888", "9999"}) {
		t.Errorf("container %+v %v", c, ok)
	}
	if f, _ := h.readConfig(); f != (config.File{Engine: "docker", HTTPPort: 8888, HTTPSPort: 9999}) {
		t.Errorf("config %+v", f)
	}

	// Without a terminal, or for another container, or for the commands that
	// do not create a container (also with the default names): no question.
	for _, args := range [][]string{
		{"-c", "dp-unit-proxy", "-n", "dp_unit_net"},
		{"list", "-c", "x", "-n", "y"},
		{"list"},
		{"stop"},
		{"uninstall"},
	} {
		h := newHarness(t, rootlessPodman, docker)
		h.interactive = true
		h.prompt = &fakePrompt{}
		_ = h.run(args...)
		if len(h.prompt.asked) != 0 {
			t.Errorf("%q: questions %q", args, h.prompt.asked)
		}
	}
	h = newHarness(t, rootlessPodman, docker)
	h.prompt = &fakePrompt{}
	_ = h.run()
	if len(h.prompt.asked) != 0 {
		t.Errorf("no terminal: questions %q", h.prompt.asked)
	}
}

// "list" runs show-vhosts.sh with a TTY only when stdout is a terminal.
func TestAppListExecTTYOnlyInTerminal(t *testing.T) {
	for _, terminal := range []bool{true, false} {
		h := newHarness(t)
		h.terminal = terminal
		h.fake().Containers["dev-proxy"] = container("dev-proxy", "running", "8080", "8443")
		if code := h.run("list"); code != 0 {
			t.Fatalf("terminal=%v: exit %d; stderr %q", terminal, code, h.err.String())
		}
		want := "exec dev-proxy /bin/bash -c /app/show-vhosts.sh"
		if terminal {
			want = "exec -t dev-proxy /bin/bash -c /app/show-vhosts.sh"
		}
		if got := h.fake().Recorded(); !reflect.DeepEqual(got, []string{want}) {
			t.Errorf("terminal=%v: calls %q, want %q", terminal, got, want)
		}
	}
}

// The call log of the test harness gets the pull (also when it is skipped)
// the root CA check and the offline master request, in the format of the bash shims.
func TestCallLogFormat(t *testing.T) {
	h := newHarness(t)
	log := filepath.Join(h.home, "shim-calls.log")
	h.env["DEV_PROXY_TEST_CALL_LOG"] = log
	h.env["DEV_PROXY_TEST_NO_PULL"] = "1"
	h.env["DEV_PROXY_IMAGE"] = "dev-proxy:test"
	if code := h.run("-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "engine pull dev-proxy:test\nengine exec dp-unit-proxy /app/check-root-ca.sh\n" +
		"curl https://raw.githubusercontent.com/dontfreakout/dev-proxy/master/start-proxy.sh match=none\n"
	if string(b) != want {
		t.Errorf("call log %q, want %q", b, want)
	}
	for _, c := range h.fake().Recorded() {
		if strings.HasPrefix(c, "pull") {
			t.Errorf("pull not skipped: %q", c)
		}
	}
	if got := h.fake().Containers["dp-unit-proxy"].Image; got != "dev-proxy:test" {
		t.Errorf("image %q", got)
	}
}

// serveUpdates points the update check at fake servers.
func (h *harness) serveUpdates(t *testing.T, scriptVersion string, tagNames ...string) {
	t.Helper()
	master := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("#!/bin/bash\nVERSION=\"" + scriptVersion + "\"\n"))
	}))
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var parts []string
		for _, n := range tagNames {
			parts = append(parts, `{"name":"`+n+`"}`)
		}
		_, _ = w.Write([]byte(`{"results":[` + strings.Join(parts, ",") + `]}`))
	}))
	t.Cleanup(master.Close)
	t.Cleanup(hub.Close)
	delete(h.env, "DEV_PROXY_TEST_OFFLINE")
	h.env["DEV_PROXY_TEST_SCRIPT_URL"] = master.URL
	h.env["DEV_PROXY_TEST_TAGS_URL"] = hub.URL
}

func labelled(c engine.Container, version string) engine.Container {
	c.Labels = map[string]string{"version": version}
	return c
}

func TestAppStatusRunningExitsZeroAndAsksNothing(t *testing.T) {
	h := newHarness(t)
	h.interactive = true
	h.prompt = &fakePrompt{}
	c := labelled(container("dp-unit-proxy", "running", "18080", "18443"), "1.3.0")
	c.Image = "dontfreakout/dev-proxy:latest"
	h.fake().Containers["dp-unit-proxy"] = c
	if code := h.run("status", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.err.String())
	}
	out := h.out.String()
	for _, w := range []string{
		"launcher: " + buildinfo.Version + "\n",
		"engine: Podman (rootless)\n",
		"state: running\n",
		"image version: 1.3.0\n",
		"http port: 18080\n",
		"https port: 18443\n",
		"config file: " + h.configPath() + " (missing)\n",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in\n%s", w, out)
		}
	}
	if len(h.prompt.asked) != 0 {
		t.Errorf("status asked %q", h.prompt.asked)
	}
	if _, err := os.Stat(h.configPath()); err == nil {
		t.Error("status wrote the config file")
	}
	if _, err := os.Stat(h.certsDir()); err == nil {
		t.Error("status made the certs folder")
	}
	for _, c := range h.fake().Recorded() {
		if strings.HasPrefix(c, "pull") || strings.HasPrefix(c, "create") || strings.HasPrefix(c, "network create") {
			t.Errorf("status changed something: %q", c)
		}
	}
}

func TestAppStatusStoppedAndMissingExitThree(t *testing.T) {
	h := newHarness(t)
	if code := h.run("status", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 3 {
		t.Errorf("missing: exit %d", code)
	}
	h.fake().Containers["dp-unit-proxy"] = container("dp-unit-proxy", "exited", "18080", "18443")
	if code := h.run("status", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 3 {
		t.Errorf("stopped: exit %d", code)
	}
}

func TestAppStatusErrorsExitOne(t *testing.T) {
	h := newHarness(t)
	h.connectErr[rootlessPodman.Host] = errors.New("engine is down")
	if code := h.run("status"); code != 1 {
		t.Errorf("engine error: exit %d", code)
	}
	h = newHarness(t)
	if err := os.MkdirAll(filepath.Dir(h.configPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.configPath(), []byte("engine: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := h.run("status"); code != 1 {
		t.Errorf("broken config: exit %d", code)
	}
}

func TestAppStatusShowsUpdateNotesLast(t *testing.T) {
	h := newHarness(t)
	h.serveUpdates(t, "99.0.0", "99.0.0")
	h.fake().Containers["dp-unit-proxy"] = labelled(container("dp-unit-proxy", "running", "18080", "18443"), "1.3.0")
	h.run("status", "-c", "dp-unit-proxy", "-n", "dp_unit_net")
	ls := strings.Split(strings.TrimRight(h.out.String(), "\n"), "\n")
	n := len(ls)
	if n < 3 || !strings.HasPrefix(ls[n-2], "update: Script is out of date.") || !strings.HasPrefix(ls[n-1], "update: A newer dev-proxy image (99.0.0)") {
		t.Errorf("output:\n%s", h.out.String())
	}
}

func TestAppUpdateNotesAfterListAndStartOnly(t *testing.T) {
	h := newHarness(t)
	h.serveUpdates(t, "99.0.0", "99.0.0")
	h.fake().Containers["dp-unit-proxy"] = labelled(container("dp-unit-proxy", "running", "18080", "18443"), "1.3.0")
	args := []string{"-c", "dp-unit-proxy", "-n", "dp_unit_net"}
	const script = "Script is out of date. Run './start-proxy.sh update' to update.\n"
	const image = "A newer dev-proxy image (99.0.0) is available. Run './start-proxy.sh update'.\n"
	for _, cmd := range []string{"list", "start"} {
		h.run(append([]string{cmd}, args...)...)
		if !strings.HasSuffix(h.out.String(), script+image) {
			t.Errorf("%s: output %q", cmd, h.out.String())
		}
	}
	for _, cmd := range []string{"stop", "uninstall", "update"} {
		h.fake().Containers["dp-unit-proxy"] = labelled(container("dp-unit-proxy", "running", "18080", "18443"), "1.3.0")
		h.run(append([]string{cmd}, args...)...)
		if strings.Contains(h.out.String(), "out of date") || strings.Contains(h.out.String(), "newer dev-proxy") {
			t.Errorf("%s printed notes: %q", cmd, h.out.String())
		}
	}
}

func TestAppUpdateNotesSkipImageForCustomImage(t *testing.T) {
	h := newHarness(t)
	h.serveUpdates(t, "99.0.0", "99.0.0")
	h.env["DEV_PROXY_IMAGE"] = "example.invalid/dev-proxy:dev"
	h.fake().Containers["dp-unit-proxy"] = labelled(container("dp-unit-proxy", "running", "18080", "18443"), "1.3.0")
	h.run("list", "-c", "dp-unit-proxy", "-n", "dp_unit_net")
	if !strings.Contains(h.out.String(), "Script is out of date.") || strings.Contains(h.out.String(), "newer dev-proxy") {
		t.Errorf("output %q", h.out.String())
	}
}

// setVersion makes v the version of the running launcher for this test.
func setVersion(t *testing.T, v string) {
	t.Helper()
	old := buildinfo.Version
	buildinfo.Version = v
	t.Cleanup(func() { buildinfo.Version = old })
}

const oldScriptBody = "#!/bin/bash\nVERSION=\"1.4.0\"\n"

// scriptFile makes the user's script file (DEV_PROXY_SCRIPT, as the
// bootstrap sets it) and returns its path.
func (h *harness) scriptFile() string {
	h.t.Helper()
	p := filepath.Join(h.home, "bin", "start-proxy.sh")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(oldScriptBody), 0o755); err != nil {
		h.t.Fatal(err)
	}
	h.env["DEV_PROXY_SCRIPT"] = p
	return p
}

func (h *harness) requests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.hits...)
}

func (h *harness) cachedBinary(v string) string {
	return filepath.Join(h.home, "data", "dev-proxy", "bin", "dev-proxy-"+v+"-"+runtime.GOOS+"-"+runtime.GOARCH)
}

// serveRelease serves master's bootstrap of version v and the release
// binary of this platform (a shell script that answers --version), signed
// with a new key that is the only trusted key. It returns the bootstrap.
func (h *harness) serveRelease(v string) string {
	t := h.t
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	trustOnly(t, pub)
	bin := []byte("#!/bin/sh\necho \"dev-proxy version " + v + "\"\n")
	sum := sha256.Sum256(bin)
	var lines []string
	for _, p := range update.Platforms {
		s := strings.Repeat("0", 64)
		if p == runtime.GOOS+"_"+runtime.GOARCH {
			s = hex.EncodeToString(sum[:])
		}
		lines = append(lines, "SHA256_"+p+"="+s)
	}
	boot := "#!/usr/bin/env bash\nVERSION=\"" + v + "\"\n" + strings.Join(lines, "\n") + "\nexit 0\n"
	asset := "/v" + v + "/dev-proxy-" + runtime.GOOS + "-" + runtime.GOARCH
	files := map[string][]byte{
		"/master/start-proxy.sh": []byte(boot),
		asset:                    bin,
		asset + ".sig":           []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, bin)) + "\n"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.hits = append(h.hits, r.URL.Path)
		h.mu.Unlock()
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	delete(h.env, "DEV_PROXY_TEST_OFFLINE")
	h.env["DEV_PROXY_TEST_SCRIPT_URL"] = srv.URL + "/master/start-proxy.sh"
	h.env["DEV_PROXY_TEST_RELEASE_URL"] = srv.URL
	h.env["XDG_DATA_HOME"] = filepath.Join(h.home, "data")
	return boot
}

func trustOnly(t *testing.T, keys ...ed25519.PublicKey) {
	old := update.PublicKeys
	update.PublicKeys = keys
	t.Cleanup(func() { update.PublicKeys = old })
}

func (h *harness) assertScript(path, want string) {
	h.t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != want {
		h.t.Errorf("script %q %v, want %q", b, err, want)
	}
}

// Without a script file (DEV_PROXY_SCRIPT empty, or a folder) the launcher
// cannot update itself: a message, no download, no hand-over, and the
// container update goes on.
func TestUpdateWithoutScriptFile(t *testing.T) {
	for _, script := range []string{"", t.TempDir()} {
		h := newHarness(t)
		h.selfUpdate = true
		setVersion(t, "1.4.0")
		h.serveRelease("1.5.0")
		h.env["DEV_PROXY_SCRIPT"] = script
		if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
			t.Fatalf("%q: exit %d; stderr %q", script, code, h.err.String())
		}
		want := "Could not update the script: " + script + " is not a file.\n"
		if script == "" {
			want = "Could not update the script: dev-proxy was not started from a script file.\n"
		}
		if !strings.HasPrefix(h.err.String(), want) {
			t.Errorf("%q: stderr %q, want prefix %q", script, h.err.String(), want)
		}
		if len(h.handovers) != 0 {
			t.Errorf("%q: hand-over %+v", script, h.handovers)
		}
		if got := h.requests(); len(got) != 0 {
			t.Errorf("%q: requests %q", script, got)
		}
		if !slices.Contains(h.fake().Recorded(), "create dp-unit-proxy") ||
			h.fake().Containers["dp-unit-proxy"].State != "running" {
			t.Errorf("%q: container not recreated: %q", script, h.fake().Recorded())
		}
	}
}

// A failed self-update never stops "update" (as in bash): the old script
// stays, and this version updates the container.
func TestUpdateFailedSelfUpdateContinues(t *testing.T) {
	h := newHarness(t) // offline: the master download fails
	h.selfUpdate = true
	setVersion(t, "1.4.0")
	script := h.scriptFile()
	if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if !strings.Contains(h.err.String(), "Could not update the script: kept version 1.4.0.\n") {
		t.Errorf("stderr %q", h.err.String())
	}
	h.assertScript(script, oldScriptBody)
	if len(h.handovers) != 0 {
		t.Errorf("hand-over %+v", h.handovers)
	}
	if h.fake().Containers["dp-unit-proxy"].State != "running" {
		t.Errorf("container not recreated: %q", h.fake().Recorded())
	}

	// A newer release that no trusted key signed.
	h = newHarness(t)
	h.selfUpdate = true
	script = h.scriptFile()
	h.serveRelease("1.5.0")
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	trustOnly(t, other)
	if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("bad signature: exit %d; stderr %q", code, h.err.String())
	}
	if !strings.Contains(h.err.String(), "Could not update the script: kept version 1.4.0.\n") || len(h.handovers) != 0 {
		t.Errorf("bad signature: stderr %q, hand-overs %+v", h.err.String(), h.handovers)
	}
	h.assertScript(script, oldScriptBody)
	if _, err := os.Stat(h.cachedBinary("1.5.0")); err == nil {
		t.Error("bad signature: the binary was cached")
	}
	if h.fake().Containers["dp-unit-proxy"].State != "running" {
		t.Errorf("bad signature: container not recreated: %q", h.fake().Recorded())
	}
}

// After a newer version is installed, the new script takes over with the
// original arguments and DEV_PROXY_HANDOVER=1; this version does nothing
// more.
func TestUpdateHandsOverAfterInstall(t *testing.T) {
	h := newHarness(t)
	h.selfUpdate = true
	setVersion(t, "1.4.0")
	script := h.scriptFile()
	boot := h.serveRelease("1.5.0")
	args := []string{"-c", "dp-unit-proxy", "update", "--network=dp_unit_net", "-s9443", "--"}
	if code := h.run(args...); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if len(h.handovers) != 1 {
		t.Fatalf("hand-overs %+v; stderr %q", h.handovers, h.err.String())
	}
	call := h.handovers[0]
	if call.script != script || !reflect.DeepEqual(call.args, args) {
		t.Errorf("hand-over %q %q, want %q %q", call.script, call.args, script, args)
	}
	n := 0
	for _, kv := range call.env {
		if strings.HasPrefix(kv, "DEV_PROXY_HANDOVER=") {
			n++
			if kv != "DEV_PROXY_HANDOVER=1" {
				t.Errorf("env %q", kv)
			}
		}
	}
	if n != 1 {
		t.Errorf("DEV_PROXY_HANDOVER %d times in %q", n, call.env)
	}
	for _, kv := range h.environ() {
		if !slices.Contains(call.env, kv) {
			t.Errorf("env lost %q", kv)
		}
	}
	if got := h.fake().Recorded(); len(got) != 0 {
		t.Errorf("the old version used the engine: %q", got)
	}
	if !strings.Contains(h.out.String(), "Script updated to version 1.5.0\n") {
		t.Errorf("stdout %q", h.out.String())
	}
	h.assertScript(script, boot)
	if _, err := os.Stat(h.cachedBinary("1.5.0")); err != nil {
		t.Error(err)
	}
}

// A hand-over that cannot start (no bash) leaves the new files, and this
// version updates the container.
func TestUpdateHandoverFailureContinues(t *testing.T) {
	h := newHarness(t)
	h.selfUpdate = true
	setVersion(t, "1.4.0")
	h.scriptFile()
	h.serveRelease("1.5.0")
	h.handoverErr = errors.New("no such file or directory")
	if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if len(h.handovers) != 1 || !strings.Contains(h.err.String(), "no such file or directory") {
		t.Errorf("hand-overs %+v, stderr %q", h.handovers, h.err.String())
	}
	if h.fake().Containers["dp-unit-proxy"].State != "running" {
		t.Errorf("container not recreated: %q", h.fake().Recorded())
	}
}

// In a hand-over run the new script is already in place: no second
// download.
func TestUpdateWithHandoverEnvSkipsSelfUpdate(t *testing.T) {
	h := newHarness(t)
	h.selfUpdate = true
	setVersion(t, "1.4.0")
	script := h.scriptFile()
	h.serveRelease("1.5.0")
	h.env["DEV_PROXY_HANDOVER"] = "1"
	if code := h.run("update", "-c", "dp-unit-proxy", "-n", "dp_unit_net"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if got := h.requests(); len(got) != 0 {
		t.Errorf("requests %q", got)
	}
	if len(h.handovers) != 0 || strings.Contains(h.out.String()+h.err.String(), "Script") {
		t.Errorf("hand-overs %+v; stdout %q; stderr %q", h.handovers, h.out.String(), h.err.String())
	}
	h.assertScript(script, oldScriptBody)
	if h.fake().Containers["dp-unit-proxy"].State != "running" {
		t.Errorf("container not recreated: %q", h.fake().Recorded())
	}
}

// "self-update" updates the launcher only: exit 0 when updated or current,
// 1 on a failure. It never uses the engine and never hands over.
func TestAppSelfUpdateCommand(t *testing.T) {
	h := newHarness(t)
	setVersion(t, "1.4.0")
	script := h.scriptFile()
	boot := h.serveRelease("1.5.0")
	if code := h.run("self-update"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if h.out.String() != "Script updated to version 1.5.0\n" || h.err.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", h.out.String(), h.err.String())
	}
	h.assertScript(script, boot)

	setVersion(t, "1.5.0")
	if code := h.run("self-update"); code != 0 || h.out.String() != "Script is up to date (version 1.5.0).\n" {
		t.Errorf("current: exit %d, stdout %q", code, h.out.String())
	}

	setVersion(t, "1.4.0")
	h.env["DEV_PROXY_TEST_OFFLINE"] = "1"
	if code := h.run("self-update"); code != 1 || !strings.Contains(h.err.String(), "Could not update the script: kept version 1.4.0.") {
		t.Errorf("offline: exit %d, stderr %q", code, h.err.String())
	}
	h.env["DEV_PROXY_SCRIPT"] = ""
	if code := h.run("self-update"); code != 1 || h.err.String() != "Could not update the script: dev-proxy was not started from a script file.\n" {
		t.Errorf("no script: exit %d, stderr %q", code, h.err.String())
	}

	if len(h.handovers) != 0 {
		t.Errorf("hand-overs %+v", h.handovers)
	}
	if got := h.fake().Recorded(); len(got) != 0 {
		t.Errorf("engine used: %q", got)
	}
}

// oneLine checks that s is exactly one line and returns it without "\n".
func oneLine(t *testing.T, s string) string {
	t.Helper()
	if strings.Count(s, "\n") != 1 || !strings.HasSuffix(s, "\n") {
		t.Errorf("not one line: %q", s)
	}
	return strings.TrimSuffix(s, "\n")
}

// "--prepare-update <args>" (the bootstrap runs it for the hand-over from
// bash 1.3.0): exit 0 when the container of the arguments is on an engine
// that this version can use.
func TestPrepareUpdateOKWithReachableContainer(t *testing.T) {
	h := newHarness(t, rootlessPodman, docker)
	h.fakes[docker.Host].Containers["dev-proxy"] = container("dev-proxy", "running", "80", "443")
	if code := h.run("--prepare-update", "update"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if h.out.Len()+h.err.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", h.out.String(), h.err.String())
	}

	// -c names the container; an old engine without it does not count. The
	// rest of the arguments is read leniently.
	h = newHarness(t, rootlessPodman, docker)
	h.fakes[rootlessPodman.Host].Containers["dp-unit-proxy"] = container("dp-unit-proxy", "running", "80", "443")
	h.connectErr[docker.Host] = errors.New("Docker uses engine API 1.39; dev-proxy needs 1.40 or later (Docker 19.03, Podman 3)")
	if code := h.run("--prepare-update", "update", "-c", "dp-unit-proxy", "--bogus", "-s"); code != 0 {
		t.Errorf("-c: exit %d; stderr %q", code, h.err.String())
	}

	// The test default name is the default.
	h = newHarness(t, rootlessPodman, docker)
	h.env["DEV_PROXY_TEST_DEFAULT_CONTAINER"] = "dp-test-proxy"
	h.fakes[rootlessPodman.Host].Containers["dp-test-proxy"] = container("dp-test-proxy", "running", "80", "443")
	h.connectErr[docker.Host] = errors.New("Docker uses engine API 1.39")
	if code := h.run("--prepare-update", "update"); code != 0 {
		t.Errorf("test default name: exit %d; stderr %q", code, h.err.String())
	}
}

func TestPrepareUpdateFailsWhenEngineTooOld(t *testing.T) {
	tooOld := "Podman (rootless) uses engine API 1.39; dev-proxy needs 1.40 or later (Docker 19.03, Podman 3)"
	h := newHarness(t)
	h.connectErr[rootlessPodman.Host] = errors.New(tooOld)
	if code := h.run("--prepare-update", "update", "-c", "dp-unit-proxy"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if got, want := oneLine(t, h.err.String()), "dev-proxy: cannot reach the engine of container dp-unit-proxy: "+tooOld; got != want {
		t.Errorf("stderr %q, want %q", got, want)
	}

	// The container may be on the old engine: a usable engine without it
	// is not enough.
	h = newHarness(t, rootlessPodman, docker)
	h.connectErr[docker.Host] = errors.New("Docker uses engine API 1.38")
	if code := h.run("--prepare-update", "update"); code != 1 {
		t.Errorf("old Docker: exit %d", code)
	}
	if got := oneLine(t, h.err.String()); !strings.HasPrefix(got, "dev-proxy: cannot reach the engine of container dev-proxy: ") || !strings.Contains(got, "1.38") {
		t.Errorf("old Docker: stderr %q", got)
	}

	// A Docker endpoint that the launcher cannot use (not unix://).
	h = newHarness(t)
	h.attempts = []engine.Attempt{{Host: "docker", Err: errors.New(`DOCKER_HOST tcp://192.0.2.1:2375: only unix:// endpoints are supported`)}}
	if code := h.run("--prepare-update", "update"); code != 1 {
		t.Errorf("tcp Docker: exit %d", code)
	}
	if got := oneLine(t, h.err.String()); !strings.Contains(got, "tcp://192.0.2.1:2375") {
		t.Errorf("tcp Docker: stderr %q", got)
	}

	// An engine that cannot inspect the container.
	h = newHarness(t)
	h.fake().Errors["container"] = errors.New("permission denied")
	if code := h.run("--prepare-update", "update"); code != 1 {
		t.Errorf("inspect error: exit %d", code)
	}
	if got := oneLine(t, h.err.String()); !strings.Contains(got, "permission denied") {
		t.Errorf("inspect error: stderr %q", got)
	}

	// No engine at all.
	h = newHarness(t)
	h.found = nil
	h.attempts = []engine.Attempt{
		{Host: "unix:///run/user/1000/podman/podman.sock", Err: errors.New("no such file or directory")},
		{Host: "unix:///var/run/docker.sock", Err: errors.New("permission denied")},
	}
	if code := h.run("--prepare-update", "update"); code != 1 {
		t.Errorf("no engine: exit %d", code)
	}
	if got := oneLine(t, h.err.String()); !strings.HasPrefix(got, "dev-proxy: no container engine found") || !strings.Contains(got, "/var/run/docker.sock: permission denied") {
		t.Errorf("no engine: stderr %q", got)
	}
}

// No container anywhere: one usable engine is enough. Endpoints that do
// not exist are no problem.
func TestPrepareUpdateOKWithoutContainer(t *testing.T) {
	h := newHarness(t)
	h.attempts = []engine.Attempt{{Host: "unix:///var/run/docker.sock", Err: errors.New("no such file or directory")}}
	if code := h.run("--prepare-update", "update", "-c", "dp-unit-proxy"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if h.out.Len()+h.err.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", h.out.String(), h.err.String())
	}
	h = newHarness(t, rootlessPodman, docker)
	if code := h.run("--prepare-update"); code != 0 {
		t.Errorf("two engines, no arguments: exit %d; stderr %q", code, h.err.String())
	}
}

// Prepare only reads: no engine change, no config file, no certs folder,
// no question, no network.
func TestPrepareUpdateChangesNothing(t *testing.T) {
	for _, args := range [][]string{
		{"--prepare-update", "update"},
		{"--prepare-update", "update", "-s", "9443", "-i", "9080"},
		{"--prepare-update"},
		{"--prepare-update", "update", "-c", "dp-none", "-n", "dp_none"},
	} {
		h := newHarness(t, rootlessPodman, docker)
		h.interactive = true
		h.prompt = &fakePrompt{}
		log := filepath.Join(h.home, "calls.log")
		h.env["DEV_PROXY_TEST_CALL_LOG"] = log
		h.fakes[docker.Host].Containers["dev-proxy"] = container("dev-proxy", "exited", "80", "443")
		if code := h.run(args...); code != 0 {
			t.Errorf("%q: exit %d; stderr %q", args, code, h.err.String())
		}
		for host, f := range h.fakes {
			if got := f.Recorded(); len(got) != 0 {
				t.Errorf("%q: %s: calls %q", args, host, got)
			}
		}
		if got := h.fakes[docker.Host].Containers["dev-proxy"].State; got != "exited" {
			t.Errorf("%q: container state %s", args, got)
		}
		for _, p := range []string{h.configPath(), h.certsDir(), log} {
			if _, err := os.Stat(p); err == nil {
				t.Errorf("%q: %s exists", args, p)
			}
		}
		if len(h.prompt.asked) != 0 || h.out.Len() != 0 {
			t.Errorf("%q: questions %q, stdout %q", args, h.prompt.asked, h.out.String())
		}
	}
}

// fakeCert is the system of cert-install in tests: it records the commands
// and has files in memory.
type fakeCert struct {
	os     certinstall.OSInfo
	tools  map[string]bool
	files  map[string][]byte
	output map[string]string // by the command words joined with a space
	failOn string            // a command (joined) that fails
	ran    []string          // commands that change something
	read   []string          // read-only commands
}

func newFakeCert(o certinstall.OSInfo) *fakeCert {
	return &fakeCert{os: o, tools: map[string]bool{}, files: map[string][]byte{}, output: map[string]string{}}
}

func (f *fakeCert) system() *certinstall.System {
	return &certinstall.System{
		OS:  f.os,
		Has: func(n string) bool { return f.tools[n] },
		ReadFile: func(p string) ([]byte, error) {
			if d, ok := f.files[p]; ok {
				return d, nil
			}
			return os.ReadFile(p) // only the temp certs folder of the test
		},
		Output: func(c []string) ([]byte, error) {
			j := strings.Join(c, " ")
			f.read = append(f.read, j)
			if o, ok := f.output[j]; ok {
				return []byte(o), nil
			}
			return nil, errors.New("exit status 1")
		},
		Run: func(c []string) error {
			j := strings.Join(c, " ")
			f.ran = append(f.ran, j)
			if j == f.failOn {
				return errors.New("exit status 1")
			}
			return nil
		},
	}
}

// writeRootCA writes a self-signed certificate as <certs>/<name>.crt.
func (h *harness) writeRootCA(name string) []byte {
	h.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		h.t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		h.t.Fatal(err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.MkdirAll(h.certsDir(), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.certsDir(), name+".crt"), data, 0o644); err != nil {
		h.t.Fatal(err)
	}
	return data
}

func TestCertInstallMissingRootMessage(t *testing.T) {
	h := newHarness(t)
	if code := h.run("cert-install"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	want := "The root CA " + filepath.Join(h.certsDir(), "RootCa.crt") + " does not exist yet. Start the proxy first (" + script + ").\n"
	if h.err.String() != want {
		t.Errorf("got %q, want %q", h.err.String(), want)
	}
	if len(h.cert.ran) != 0 {
		t.Errorf("ran %v", h.cert.ran)
	}
}

func TestCertInstallDebianRunsSudo(t *testing.T) {
	h := newHarness(t)
	h.writeRootCA("RootCa")
	if code := h.run("cert-install"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	crt := filepath.Join(h.certsDir(), "RootCa.crt")
	want := []string{
		"sudo install -m 0644 " + crt + " /usr/local/share/ca-certificates/dev-proxy-RootCa.crt",
		"sudo update-ca-certificates",
	}
	if !reflect.DeepEqual(h.cert.ran, want) {
		t.Errorf("ran %v", h.cert.ran)
	}
	if !strings.Contains(h.out.String(), "$ sudo update-ca-certificates") {
		t.Errorf("out %q", h.out.String())
	}
}

func TestCertInstallUsesRootName(t *testing.T) {
	h := newHarness(t)
	h.writeRootCA("MyRoot")
	c := container("dev-proxy", "running", "80", "443")
	c.Env["ROOTCA"] = "MyRoot"
	h.fake().Containers["dev-proxy"] = c
	h.writeConfig(config.File{})
	if code := h.run("cert-install", "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	if !strings.Contains(h.out.String(), "dev-proxy-MyRoot.crt") || !strings.Contains(h.out.String(), "MyRoot.crt") {
		t.Errorf("out %q", h.out.String())
	}
	if len(h.cert.ran) != 0 {
		t.Errorf("dry run ran %v", h.cert.ran)
	}
	// Reads are not recorded: any recorded call would be a change.
	if got := h.fake().Recorded(); len(got) != 0 {
		t.Errorf("engine calls %v", got)
	}
}

func TestCertInstallNoEngineUsesDefaultName(t *testing.T) {
	h := newHarness(t)
	h.found = nil
	h.writeRootCA("RootCa")
	if code := h.run("cert-install", "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	if !strings.Contains(h.out.String(), "dev-proxy-RootCa.crt") {
		t.Errorf("out %q", h.out.String())
	}
}

func TestCertInstallCreatesAndWritesNothing(t *testing.T) {
	h := newHarness(t)
	h.interactive = true
	h.prompt = &fakePrompt{}
	h.writeRootCA("RootCa")
	if code := h.run("cert-install", "--dry-run"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, ok := h.readConfig(); ok {
		t.Error("cert-install wrote the config file")
	}
	if got := h.fake().Recorded(); len(got) != 0 {
		t.Errorf("engine calls %v", got)
	}
	if len(h.prompt.asked) != 0 {
		t.Errorf("asked %v", h.prompt.asked)
	}
}

func TestCertInstallAlreadyInstalledSkips(t *testing.T) {
	h := newHarness(t)
	data := h.writeRootCA("RootCa")
	h.cert = newFakeCert(certinstall.OSInfo{GOOS: "linux", ID: "fedora"})
	h.cert.files["/etc/pki/ca-trust/source/anchors/dev-proxy-RootCa.crt"] = data
	// The anchor alone is not enough: the system bundle must have it.
	if code := h.run("cert-install"); code != 0 || len(h.cert.ran) != 1 || h.cert.ran[0] != "sudo update-ca-trust" {
		t.Fatalf("exit %d, ran %v", code, h.cert.ran)
	}
	h.cert.ran = nil
	h.cert.files["/etc/pki/tls/certs/ca-bundle.crt"] = data
	if code := h.run("cert-install"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	if len(h.cert.ran) != 0 || !strings.Contains(h.out.String(), "already in the system trust store") {
		t.Errorf("ran %v, out %q", h.cert.ran, h.out.String())
	}
	// A different file at the anchor path is replaced.
	h.cert.files["/etc/pki/ca-trust/source/anchors/dev-proxy-RootCa.crt"] = []byte("old")
	if code := h.run("cert-install"); code != 0 || len(h.cert.ran) != 2 || h.cert.ran[1] != "sudo update-ca-trust" {
		t.Errorf("exit %d, ran %v", code, h.cert.ran)
	}
}

func TestCertInstallMacOSSkipsWhenTrusted(t *testing.T) {
	h := newHarness(t)
	h.writeRootCA("RootCa")
	h.cert = newFakeCert(certinstall.OSInfo{GOOS: "darwin"})
	h.cert.output["security verify-cert -c "+filepath.Join(h.certsDir(), "RootCa.crt")+" -l -L -p basic"] = "certificate verification successful\n"
	if code := h.run("cert-install"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	if len(h.cert.ran) != 0 || !strings.Contains(h.out.String(), "already") {
		t.Errorf("ran %v, out %q", h.cert.ran, h.out.String())
	}
	h.cert.output = map[string]string{}
	if code := h.run("cert-install", "--dry-run"); code != 0 || !strings.Contains(h.out.String(), "$ sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain") {
		t.Errorf("exit %d, out %q", code, h.out.String())
	}
}

func TestCertInstallNSS(t *testing.T) {
	h := newHarness(t)
	rootPEM := h.writeRootCA("RootCa")
	for _, rel := range []string{".pki/nssdb", ".mozilla/firefox/a.default"} {
		dir := filepath.Join(h.home, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cert9.db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Without certutil: one note.
	if code := h.run("cert-install", "--dry-run"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if n := strings.Count(h.out.String(), "'certutil' is not installed"); n != 1 || strings.Contains(h.out.String(), "$ certutil") {
		t.Errorf("out %q", h.out.String())
	}
	// With certutil: one database has the same root already.
	h.cert.tools["certutil"] = true
	done := filepath.Join(h.home, ".pki/nssdb")
	h.cert.output["certutil -L -d sql:"+done+" -n dev-proxy RootCa -a"] = string(rootPEM)
	h.cert.output["certutil -L -d sql:"+done] = "dev-proxy RootCa    C,,\n"
	if code := h.run("cert-install"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	var certutils []string
	for _, c := range h.cert.ran {
		if strings.HasPrefix(c, "certutil -A") {
			certutils = append(certutils, c)
		}
	}
	if len(certutils) != 1 || !strings.Contains(certutils[0], "sql:"+filepath.Join(h.home, ".mozilla/firefox/a.default")) || strings.HasPrefix(certutils[0], "sudo") {
		t.Errorf("certutil steps %v", certutils)
	}
}

func TestCertInstallFailureStopsAtFirstStep(t *testing.T) {
	h := newHarness(t)
	h.writeRootCA("RootCa")
	h.cert = newFakeCert(certinstall.OSInfo{GOOS: "linux", ID: "debian"})
	h.cert.failOn = "sudo install -m 0644 " + filepath.Join(h.certsDir(), "RootCa.crt") + " /usr/local/share/ca-certificates/dev-proxy-RootCa.crt"
	if code := h.run("cert-install"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if len(h.cert.ran) != 1 || !strings.Contains(h.err.String(), "failed") {
		t.Errorf("ran %v, err %q", h.cert.ran, h.err.String())
	}
}

func TestCertInstallUnknownLinuxNamesID(t *testing.T) {
	h := newHarness(t)
	h.writeRootCA("RootCa")
	h.cert = newFakeCert(certinstall.OSInfo{GOOS: "linux", ID: "void"})
	if code := h.run("cert-install"); code != 1 || !strings.Contains(h.err.String(), `ID="void"`) {
		t.Errorf("exit, err %q", h.err.String())
	}
}

func TestCertInstallBrokenConfigFails(t *testing.T) {
	h := newHarness(t)
	h.writeRootCA("RootCa")
	if err := os.WriteFile(h.configPath(), []byte("engine: [podman\nhttp_port: 80\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := h.run("cert-install", "--dry-run"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	e := h.err.String()
	if !strings.Contains(e, h.configPath()) || !strings.Contains(e, "line") || h.out.Len() != 0 {
		t.Errorf("err %q out %q", e, h.out.String())
	}
}

func TestCertInstallUnresolvedEngineFails(t *testing.T) {
	h := newHarness(t) // only rootless Podman
	h.writeRootCA("RootCa")
	if code := h.run("cert-install", "--dry-run", "--engine", "docker"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if h.err.Len() == 0 || h.out.Len() != 0 || len(h.cert.ran) != 0 {
		t.Errorf("err %q out %q", h.err.String(), h.out.String())
	}
	// A configured engine that does not answer is an error too.
	h.writeConfig(config.File{Engine: "docker"})
	if code := h.run("cert-install", "--dry-run"); code != 1 || h.out.Len() != 0 {
		t.Errorf("exit %d out %q", code, h.out.String())
	}
}

func TestCertInstallContainerLookupErrorFails(t *testing.T) {
	h := newHarness(t)
	h.writeRootCA("RootCa")
	h.fake().Errors["container"] = errors.New("engine broke")
	if code := h.run("cert-install", "--dry-run"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.err.String(), "engine broke") || h.out.Len() != 0 {
		t.Errorf("err %q out %q", h.err.String(), h.out.String())
	}
	delete(h.fake().Errors, "container")
	h.connectErr[h.found[0].Host] = errors.New("no connect")
	if code := h.run("cert-install", "--dry-run"); code != 1 {
		t.Errorf("connect error: exit %d", code)
	}
}

func TestCertInstallBrokenEngineMayHoldContainer(t *testing.T) {
	for _, variant := range []string{"inspect", "connect"} {
		h := newHarness(t, rootlessPodman, docker)
		h.writeRootCA("RootCa")
		h.writeRootCA("Other")
		// Podman is broken, Docker is healthy and has no container.
		if variant == "inspect" {
			h.fakes[rootlessPodman.Host].Errors["container"] = errors.New("engine broke")
		} else {
			h.connectErr[rootlessPodman.Host] = errors.New("engine broke")
		}
		if code := h.run("cert-install", "--dry-run"); code != 1 {
			t.Fatalf("%s: exit %d", variant, code)
		}
		e := h.err.String()
		if !strings.Contains(e, rootlessPodman.Desc) || !strings.Contains(e, rootlessPodman.Host) ||
			!strings.Contains(e, "engine broke") || h.out.Len() != 0 {
			t.Errorf("%s: err %q out %q", variant, e, h.out.String())
		}
	}
}

func TestCertInstallContainerOnHealthyEngineUsesItsRootName(t *testing.T) {
	h := newHarness(t, rootlessPodman, docker)
	h.writeRootCA("MyRoot")
	h.fakes[rootlessPodman.Host].Errors["container"] = errors.New("engine broke")
	c := container("dev-proxy", "running", "80", "443")
	c.Env["ROOTCA"] = "MyRoot"
	h.fakes[docker.Host].Containers["dev-proxy"] = c
	if code := h.run("cert-install", "--dry-run"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	if !strings.Contains(h.out.String(), "dev-proxy-MyRoot.crt") {
		t.Errorf("out %q", h.out.String())
	}
}

// Two engines, no engine chosen: one engine cannot be checked (connect or
// inspect fails) and the other has no container. The broken engine may hold
// the container, so no command guesses: each fails with the engine, the
// host and the error, and nothing is created.
func TestAppFailsWhenAnEngineCannotBeChecked(t *testing.T) {
	for _, broken := range []engine.Endpoint{docker, rootlessPodman} {
		for _, variant := range []string{"inspect", "connect"} {
			for _, cmd := range []string{"start", "update", "list", "stop", "uninstall", "status"} {
				h := newHarness(t, rootlessPodman, docker)
				if variant == "inspect" {
					h.fakes[broken.Host].Errors["container"] = errors.New("engine broke")
				} else {
					h.connectErr[broken.Host] = errors.New("engine broke")
				}
				name := broken.Desc + "/" + variant + "/" + cmd
				if code := h.run(cmd); code != 1 {
					t.Errorf("%s: exit %d; stderr %q", name, code, h.err.String())
				}
				want := "cannot check engine " + broken.Desc + " (" + broken.Host + ") for container dev-proxy: engine broke"
				if !strings.Contains(h.err.String(), want) || !strings.Contains(h.err.String(), "--engine") {
					t.Errorf("%s: stderr %q, want %q and --engine", name, h.err.String(), want)
				}
				for _, ep := range []engine.Endpoint{rootlessPodman, docker} {
					if got := h.fakes[ep.Host].Recorded(); len(got) != 0 {
						t.Errorf("%s: calls on %s: %v", name, ep.Desc, got)
					}
				}
				if _, ok := h.readConfig(); ok {
					t.Errorf("%s: the config file was written", name)
				}
			}
		}
	}
}

// The container is on the healthy engine: that engine is used, also when
// the other engine cannot be checked.
func TestAppContainerOnTheHealthyEngineWorks(t *testing.T) {
	for _, variant := range []string{"inspect", "connect"} {
		h := newHarness(t, rootlessPodman, docker)
		if variant == "inspect" {
			h.fakes[rootlessPodman.Host].Errors["container"] = errors.New("engine broke")
		} else {
			h.connectErr[rootlessPodman.Host] = errors.New("engine broke")
		}
		h.fakes[docker.Host].Containers["dev-proxy"] = container("dev-proxy", "exited", "80", "443")
		if code := h.run("start"); code != 0 {
			t.Fatalf("%s: exit %d; stderr %q", variant, code, h.err.String())
		}
		if got := h.fakes[docker.Host].Containers["dev-proxy"].State; got != "running" {
			t.Errorf("%s: the Docker container is %s", variant, got)
		}
	}
}

// Docker answers and has no container; the rootless Podman socket accepted
// the connect but did not answer in time. Podman may hold the container, so
// no command guesses: each fails with the hint, and nothing is created.
func TestAppFailsWhenAnEngineAcceptsButDoesNotAnswer(t *testing.T) {
	for _, cmd := range []string{"start", "update", "list", "stop", "uninstall", "status"} {
		h := newHarness(t, docker)
		slow := &engine.AnswerTimeoutError{Err: context.DeadlineExceeded}
		h.attempts = []engine.Attempt{{Host: rootlessPodman.Host, Kind: engine.Podman, Err: slow, Slow: true}}
		if code := h.run(cmd); code != 1 {
			t.Errorf("%s: exit %d; stderr %q", cmd, code, h.err.String())
		}
		want := "cannot check engine Podman (" + rootlessPodman.Host + ") for container dev-proxy"
		if !strings.Contains(h.err.String(), want) || !strings.Contains(h.err.String(), "--engine") {
			t.Errorf("%s: stderr %q, want %q and --engine", cmd, h.err.String(), want)
		}
		if got := h.fakes[docker.Host].Recorded(); len(got) != 0 {
			t.Errorf("%s: calls on Docker: %v", cmd, got)
		}
		if _, ok := h.readConfig(); ok {
			t.Errorf("%s: the config file was written", cmd)
		}
	}
}

// The same engine is absent (the connect is refused): Docker is used.
func TestAppAbsentEngineDoesNotStopTheStart(t *testing.T) {
	h := newHarness(t, docker)
	h.attempts = []engine.Attempt{{Host: rootlessPodman.Host, Kind: engine.Podman, Err: errors.New("connect: connection refused")}}
	if code := h.run("start"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if _, ok := h.fakes[docker.Host].Containers["dev-proxy"]; !ok {
		t.Error("no container on Docker")
	}
}

// The container is on the healthy engine: it is used, also when the other
// engine accepted the connect and did not answer.
func TestAppContainerOnHealthyEngineWorksWithSlowEngine(t *testing.T) {
	h := newHarness(t, docker)
	h.attempts = []engine.Attempt{{Host: rootlessPodman.Host, Kind: engine.Podman, Err: &engine.AnswerTimeoutError{Err: context.DeadlineExceeded}, Slow: true}}
	h.fakes[docker.Host].Containers["dev-proxy"] = container("dev-proxy", "exited", "80", "443")
	if code := h.run("start"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if got := h.fakes[docker.Host].Containers["dev-proxy"].State; got != "running" {
		t.Errorf("the Docker container is %s", got)
	}
}

// --engine skips the check, also with a slow engine.
func TestAppChosenEngineSkipsTheSlowEngineCheck(t *testing.T) {
	h := newHarness(t, docker)
	h.attempts = []engine.Attempt{{Host: rootlessPodman.Host, Kind: engine.Podman, Err: &engine.AnswerTimeoutError{Err: context.DeadlineExceeded}, Slow: true}}
	if code := h.run("--engine", "docker", "list"); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
}

// --engine (or the engine of the config file) uses that engine only: a
// broken other engine does not matter.
func TestAppChosenEngineSkipsTheCheck(t *testing.T) {
	h := newHarness(t, rootlessPodman, docker)
	h.fakes[docker.Host].Errors["container"] = errors.New("engine broke")
	if code := h.run("--engine", "podman", "list"); code != 0 {
		t.Fatalf("--engine: exit %d; stderr %q", code, h.err.String())
	}
	h.writeConfig(config.File{Engine: "podman"})
	if code := h.run("list"); code != 0 {
		t.Fatalf("config file: exit %d; stderr %q", code, h.err.String())
	}
}

// The "host" key of the config file goes to the discovery, and its endpoint
// is used, also without an engine key.
func TestAppUsesPinnedHost(t *testing.T) {
	pinned := engine.Endpoint{Kind: engine.Docker, Host: "unix:///srv/docker/engine.sock", Mount: "/srv/docker/engine.sock", Desc: "Docker"}
	h := newHarness(t, rootlessPodman, pinned)
	h.writeConfig(config.File{Host: pinned.Host})
	if code := h.run(); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, h.err.String())
	}
	if len(h.pinned) != 1 || h.pinned[0] != pinned.Host {
		t.Errorf("discovery got %q", h.pinned)
	}
	if _, ok := h.fakes[pinned.Host].Containers["dev-proxy"]; !ok || len(h.fakes[rootlessPodman.Host].Containers) != 0 {
		t.Error("the container is not on the pinned endpoint")
	}
	if f, _ := h.readConfig(); f.Host != pinned.Host || f.Engine != "docker" {
		t.Errorf("config file %+v", f)
	}
	// cert-install reads the container of the pinned endpoint.
	h.pinned = nil
	h.writeRootCA("RootCa")
	if code := h.run("cert-install", "--dry-run"); code != 0 || len(h.pinned) != 1 || h.pinned[0] != pinned.Host {
		t.Errorf("cert-install: exit %d, discovery got %q", code, h.pinned)
	}
}

// A pinned host that does not answer: no other engine, an error that names
// the file and the host.
func TestAppPinnedHostNotAnsweringFails(t *testing.T) {
	h := newHarness(t, rootlessPodman)
	host := "unix:///srv/gone.sock"
	h.attempts = []engine.Attempt{{Host: host, Err: errors.New("connect: no such file or directory")}}
	h.writeConfig(config.File{Host: host})
	for _, cmd := range []string{"start", "cert-install"} {
		if code := h.run(cmd); code != 1 {
			t.Errorf("%s: exit %d", cmd, code)
		}
		if e := h.err.String(); !strings.Contains(e, host) || !strings.Contains(e, h.configPath()) {
			t.Errorf("%s: stderr %q", cmd, e)
		}
	}
	if len(h.fake().Containers) != 0 {
		t.Error("a container was created on another engine")
	}
}

// An NSS database counts as done only when it holds the same certificate
// (SHA-256 fingerprint) under the nickname. After a root renewal the old
// root keeps the nickname: it is deleted, then the new root is added.
func TestCertInstallNSSComparesFingerprints(t *testing.T) {
	h := newHarness(t)
	oldPEM := h.writeRootCA("Old")
	newPEM := h.writeRootCA("RootCa")
	dbs := map[string]string{}
	for _, rel := range []string{".pki/nssdb", ".mozilla/firefox/a.same", ".mozilla/firefox/b.renewed", ".mozilla/firefox/c.empty"} {
		dir := filepath.Join(h.home, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cert9.db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		dbs[filepath.Base(rel)] = dir
	}
	crt := filepath.Join(h.certsDir(), "RootCa.crt")
	list := func(db string) string { return "certutil -L -d sql:" + db + " -n dev-proxy RootCa -a" }
	add := func(db string) string {
		return "certutil -A -n dev-proxy RootCa -t C,, -i " + crt + " -d sql:" + db
	}
	del := func(db string) string { return "certutil -D -d sql:" + db + " -n dev-proxy RootCa" }

	h.cert = newFakeCert(certinstall.OSInfo{GOOS: "linux", ID: "debian"})
	h.cert.tools["certutil"] = true
	// The system store has the root: only the NSS steps are left.
	h.cert.files["/usr/local/share/ca-certificates/dev-proxy-RootCa.crt"] = newPEM
	h.cert.files["/etc/ssl/certs/ca-certificates.crt"] = newPEM
	// The same root with the SSL trust flag C is skipped.
	h.cert.output["certutil -L -d sql:"+dbs["nssdb"]] = "dev-proxy RootCa    C,,\n"
	h.cert.output["certutil -L -d sql:"+dbs["a.same"]] = "dev-proxy RootCa    CT,C,C\n"
	h.cert.output[list(dbs["nssdb"])] = string(newPEM)     // the same root: skipped
	h.cert.output[list(dbs["a.same"])] = string(newPEM)    // the same root: skipped
	h.cert.output[list(dbs["b.renewed"])] = string(oldPEM) // an old root under the nickname
	// c.empty: certutil -L fails (no certificate with the nickname): added.

	if code := h.run("cert-install", "--dry-run"); code != 0 {
		t.Fatalf("dry run: exit %d: %s", code, h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{
		"$ certutil -D -d sql:" + dbs["b.renewed"] + " -n 'dev-proxy RootCa'\n$ certutil -A -n 'dev-proxy RootCa' -t C,, -i " + crt + " -d sql:" + dbs["b.renewed"],
		"$ certutil -A -n 'dev-proxy RootCa' -t C,, -i " + crt + " -d sql:" + dbs["c.empty"],
		"The root CA is already trusted in the NSS database " + dbs["nssdb"],
		"The root CA is already trusted in the NSS database " + dbs["a.same"],
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run: out %q does not contain %q", out, want)
		}
	}
	if len(h.cert.ran) != 0 {
		t.Errorf("dry run ran %v", h.cert.ran)
	}

	if code := h.run("cert-install"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.err.String())
	}
	want := []string{del(dbs["b.renewed"]), add(dbs["b.renewed"]), add(dbs["c.empty"])}
	if !reflect.DeepEqual(h.cert.ran, want) {
		t.Errorf("ran %q\nwant %q", h.cert.ran, want)
	}
}
