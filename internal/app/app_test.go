package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dontfreakout/dev-proxy/internal/buildinfo"
	"github.com/dontfreakout/dev-proxy/internal/config"
	"github.com/dontfreakout/dev-proxy/internal/engine"
	"github.com/dontfreakout/dev-proxy/internal/engine/enginetest"
	"github.com/dontfreakout/dev-proxy/internal/setup"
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
		Discover: func(context.Context) ([]engine.Endpoint, []engine.Attempt) {
			return h.found, nil
		},
		Connect: func(_ context.Context, ep engine.Endpoint) (engine.Client, error) {
			if err := h.connectErr[ep.Host]; err != nil {
				return nil, err
			}
			return certsGuard{Fake: h.fakes[ep.Host], dir: h.certsDir()}, nil
		},
		SuggestPorts: func(engine.Endpoint) setup.Ports { return setup.Ports{HTTP: 8081, HTTPS: 8444} },
		BeforeUpdate: h.beforeUpd,
	}
	if h.prompt != nil {
		env.Prompt = h.prompt
	}
	return Run(context.Background(), args, env)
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
