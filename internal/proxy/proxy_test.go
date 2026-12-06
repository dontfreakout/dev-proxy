package proxy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dontfreakout/dev-proxy/internal/engine"
	"github.com/dontfreakout/dev-proxy/internal/engine/enginetest"
	"github.com/dontfreakout/dev-proxy/internal/setup"
	"github.com/dontfreakout/dev-proxy/internal/testhooks"
)

const (
	certs  = "/home/u/.config/dev-proxy/certs"
	script = "./start-proxy.sh"
)

var rootlessPodman = engine.Endpoint{
	Kind: engine.Podman, Rootless: true,
	Host:  "unix:///run/user/1000/podman/podman.sock",
	Mount: "/run/user/1000/podman/podman.sock",
	Desc:  "Podman (rootless)",
}

func settings() Settings {
	return Settings{
		Endpoint:  rootlessPodman,
		Container: "dp-unit-proxy",
		Network:   "dp_unit_net",
		Image:     DefaultImage,
		CertsDir:  certs,
		Ports:     setup.Ports{HTTP: 8080, HTTPS: 8443},
	}
}

type fixture struct {
	fake     *enginetest.Fake
	p        *Proxy
	out, err *bytes.Buffer
}

func newFixture() fixture {
	f := enginetest.New()
	out, errb := &bytes.Buffer{}, &bytes.Buffer{}
	return fixture{
		fake: f, out: out, err: errb,
		p: &Proxy{Client: f, S: settings(), Out: out, Err: errb, Script: script},
	}
}

func (x fixture) running() {
	x.fake.Networks["dp_unit_net"] = true
	x.fake.Containers["dp-unit-proxy"] = engine.Container{
		Name: "dp-unit-proxy", State: "running",
		Env:       map[string]string{"HTTP_PORT": "8080", "HTTPS_PORT": "8443"},
		HostPorts: []string{"8080", "8443"},
	}
}

func lines(s string) []string {
	return strings.Split(strings.TrimRight(s, "\n"), "\n")
}

func TestSpecRunContract(t *testing.T) {
	got := Spec(settings())
	want := engine.CreateSpec{
		Name:    "dp-unit-proxy",
		Image:   "dontfreakout/dev-proxy:latest",
		Network: "dp_unit_net",
		Env:     []string{"HTTP_PORT=8080", "HTTPS_PORT=8443", "AUTOCERT=shared"},
		Ports:   []int{8080, 8443},
		Binds: []string{
			"/run/user/1000/podman/podman.sock:/tmp/docker.sock:ro",
			certs + ":/etc/nginx/certs:z",
		},
		SecurityOpt:   []string{"label=disable"},
		RestartPolicy: "unless-stopped",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spec:\n got %+v\nwant %+v", got, want)
	}

	s := settings()
	s.Image = ""
	if got := Spec(s).Image; got != "dontfreakout/dev-proxy:latest" {
		t.Errorf("empty image: %q", got)
	}

	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if got := ImageName(getenv); got != "dontfreakout/dev-proxy:latest" {
		t.Errorf("default image %q", got)
	}
	env["DEV_PROXY_IMAGE"] = "ghcr.io/dontfreakout/dev-proxy:dev"
	if got := ImageName(getenv); got != "ghcr.io/dontfreakout/dev-proxy:dev" {
		t.Errorf("DEV_PROXY_IMAGE: %q", got)
	}
	s.Image = ImageName(getenv)
	if got := Spec(s).Image; got != "ghcr.io/dontfreakout/dev-proxy:dev" {
		t.Errorf("spec with DEV_PROXY_IMAGE: %q", got)
	}
}

func TestStartCreatesNetworkPullsOnceThenCreates(t *testing.T) {
	x := newFixture()
	if err := x.p.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"network create dp_unit_net",
		"pull dontfreakout/dev-proxy:latest",
		"create dp-unit-proxy",
		"start dp-unit-proxy",
	}
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls:\n got %q\nwant %q", got, want)
	}
	wantOut := []string{
		"Network dp_unit_net not found. Creating...",
		"Container dp-unit-proxy not found. Creating...",
		"Pulling image dontfreakout/dev-proxy:latest",
	}
	if got := lines(x.out.String()); !reflect.DeepEqual(got, wantOut) {
		t.Errorf("output:\n got %q\nwant %q", got, wantOut)
	}
	c := x.fake.Containers["dp-unit-proxy"]
	if c.State != "running" || c.RestartPolicy != "unless-stopped" || c.Env["HTTPS_PORT"] != "8443" {
		t.Errorf("container %+v", c)
	}
}

func TestStartStartsStoppedContainer(t *testing.T) {
	x := newFixture()
	x.running()
	c := x.fake.Containers["dp-unit-proxy"]
	c.State = "exited"
	x.fake.Containers["dp-unit-proxy"] = c
	if err := x.p.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, []string{"start dp-unit-proxy"}) {
		t.Errorf("calls %q", got)
	}
	if got := x.out.String(); got != "Container dp-unit-proxy not running. Starting...\n" {
		t.Errorf("output %q", got)
	}
}

func TestStartAlreadyRunning(t *testing.T) {
	x := newFixture()
	x.running()
	if err := x.p.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := x.fake.Recorded(); len(got) != 0 {
		t.Errorf("calls %q", got)
	}
	if got := x.out.String(); got != "Container dp-unit-proxy already running\n" {
		t.Errorf("output %q", got)
	}
}

func TestStartFailureReturnsError(t *testing.T) {
	x := newFixture()
	x.fake.Errors["start"] = errors.New("port 8443 is in use")
	err := x.p.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "port 8443 is in use") {
		t.Errorf("error %v", err)
	}
}

// A failed pull (offline) is no error: the container is created from the
// local image.
func TestFailedPullIsWarning(t *testing.T) {
	x := newFixture()
	x.fake.Errors["pull"] = errors.New("dial tcp: lookup registry-1.docker.io: no such host")
	if err := x.p.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	errLines := lines(x.err.String())
	if len(errLines) != 2 ||
		errLines[0] != "dial tcp: lookup registry-1.docker.io: no such host" ||
		errLines[1] != "Could not pull dontfreakout/dev-proxy:latest: using the local image." {
		t.Errorf("stderr %q", errLines)
	}
	if x.fake.Containers["dp-unit-proxy"].State != "running" {
		t.Error("container not started after a failed pull")
	}
}

func TestNoPullHookSkipsPull(t *testing.T) {
	x := newFixture()
	log := filepath.Join(t.TempDir(), "calls.log")
	x.p.Hooks = testhooks.Hooks{NoPull: true, CallLog: log}
	x.p.Pull(context.Background())
	if got := x.fake.Recorded(); len(got) != 0 {
		t.Errorf("calls %q", got)
	}
	if got := x.out.String(); got != "Pulling image dontfreakout/dev-proxy:latest\n" {
		t.Errorf("output %q", got)
	}
	b, _ := os.ReadFile(log)
	if string(b) != "engine pull dontfreakout/dev-proxy:latest\n" {
		t.Errorf("call log %q", b)
	}
}

func TestPullLogsRealPull(t *testing.T) {
	x := newFixture()
	log := filepath.Join(t.TempDir(), "calls.log")
	x.p.Hooks = testhooks.Hooks{CallLog: log}
	x.p.Pull(context.Background())
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, []string{"pull dontfreakout/dev-proxy:latest"}) {
		t.Errorf("calls %q", got)
	}
	b, _ := os.ReadFile(log)
	if string(b) != "engine pull dontfreakout/dev-proxy:latest\n" {
		t.Errorf("call log %q", b)
	}
}

// "update" pulls before it removes anything: a slow, interrupted or failed
// pull leaves the old proxy running. Exactly one pull.
func TestUpdatePullsBeforeRemovingTheContainer(t *testing.T) {
	x := newFixture()
	x.running()
	if err := x.p.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := x.fake.Recorded()
	want := []string{
		"pull dontfreakout/dev-proxy:latest",
		"stop dp-unit-proxy",
		"remove dp-unit-proxy",
		"network remove dp_unit_net",
		"network create dp_unit_net",
		"create dp-unit-proxy",
		"start dp-unit-proxy",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("calls:\n got %q\nwant %q", got, want)
	}
	pulls, pullAt, removeAt := 0, -1, -1
	for i, c := range got {
		switch {
		case strings.HasPrefix(c, "pull "):
			pulls++
			pullAt = i
		case c == "remove dp-unit-proxy" && removeAt < 0:
			removeAt = i
		}
	}
	if pulls != 1 || pullAt < 0 || removeAt < 0 || pullAt > removeAt {
		t.Errorf("want one pull before the remove: %d pulls, pull at %d, remove at %d", pulls, pullAt, removeAt)
	}
	wantOut := []string{
		"Pulling image dontfreakout/dev-proxy:latest",
		"Stopping container dp-unit-proxy",
		"Removing container dp-unit-proxy",
		"Removing network dp_unit_net",
		"Network dp_unit_net not found. Creating...",
		"Container dp-unit-proxy not found. Creating...",
	}
	if got := lines(x.out.String()); !reflect.DeepEqual(got, wantOut) {
		t.Errorf("output:\n got %q\nwant %q", got, wantOut)
	}
	c := x.fake.Containers["dp-unit-proxy"]
	if c.State != "running" || c.Env["HTTPS_PORT"] != "8443" {
		t.Errorf("new container %+v", c)
	}
}

// A failed pull is only the warning: the container is replaced from the
// local image.
func TestUpdateFailedPullIsWarning(t *testing.T) {
	x := newFixture()
	x.running()
	x.fake.Errors["pull"] = errors.New("network is unreachable")
	if err := x.p.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(x.err.String(), "Could not pull dontfreakout/dev-proxy:latest: using the local image.\n") {
		t.Errorf("stderr %q", x.err.String())
	}
	if x.fake.Containers["dp-unit-proxy"].State != "running" {
		t.Errorf("container not replaced; calls %q", x.fake.Recorded())
	}
}

// A failed stop keeps the old container (after the pull), and creates nothing.
func TestUpdateFailedStopKeepsContainer(t *testing.T) {
	x := newFixture()
	x.running()
	x.fake.Errors["stop"] = errors.New("timeout")
	if err := x.p.Update(context.Background()); !errors.Is(err, ErrReported) {
		t.Fatalf("error %v", err)
	}
	want := []string{"pull dontfreakout/dev-proxy:latest", "stop dp-unit-proxy"}
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
}

// Without an old container, "update" creates one, with one pull.
func TestUpdateWithoutContainer(t *testing.T) {
	x := newFixture()
	if err := x.p.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"pull dontfreakout/dev-proxy:latest",
		"network create dp_unit_net",
		"create dp-unit-proxy",
		"start dp-unit-proxy",
	}
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
}

func TestStopMissingContainerDoesNothing(t *testing.T) {
	x := newFixture()
	if err := x.p.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := x.fake.Recorded(); len(got) != 0 {
		t.Errorf("calls %q", got)
	}
	if x.out.Len()+x.err.Len() != 0 {
		t.Errorf("output %q %q", x.out.String(), x.err.String())
	}
}

func TestStopRunningContainer(t *testing.T) {
	x := newFixture()
	x.running()
	if err := x.p.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := x.out.String(); got != "Stopping container dp-unit-proxy\n" {
		t.Errorf("output %q", got)
	}
	if x.fake.Containers["dp-unit-proxy"].State != "exited" {
		t.Error("not stopped")
	}
}

// A failed stop shows the error of the engine, then the message of bash 1.3.0,
// and returns ErrReported (the command exits 1).
func TestStopFailureReported(t *testing.T) {
	x := newFixture()
	x.running()
	x.fake.Errors["stop"] = errors.New("Error response from daemon: permission denied")
	err := x.p.Stop(context.Background())
	if !errors.Is(err, ErrReported) {
		t.Fatalf("error %v, want ErrReported", err)
	}
	want := []string{"Error response from daemon: permission denied", "Could not stop the container dp-unit-proxy."}
	if got := lines(x.err.String()); !reflect.DeepEqual(got, want) {
		t.Errorf("stderr %q, want %q", got, want)
	}
}

func TestUninstallRemovesContainerAndNetwork(t *testing.T) {
	x := newFixture()
	x.running()
	if err := x.p.Uninstall(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"stop dp-unit-proxy", "remove dp-unit-proxy", "network remove dp_unit_net"}
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls %q", got)
	}
	wantOut := []string{
		"Stopping container dp-unit-proxy",
		"Removing container dp-unit-proxy",
		"Removing network dp_unit_net",
	}
	if got := lines(x.out.String()); !reflect.DeepEqual(got, wantOut) {
		t.Errorf("output %q", got)
	}
}

func TestUninstallWithoutAnythingDoesNothing(t *testing.T) {
	x := newFixture()
	if err := x.p.Uninstall(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := x.fake.Recorded(); len(got) != 0 {
		t.Errorf("calls %q", got)
	}
}

// The network may still have other containers: its removal error is ignored.
func TestUninstallIgnoresNetworkError(t *testing.T) {
	x := newFixture()
	x.running()
	x.fake.Errors["network remove"] = errors.New("network has active endpoints")
	if err := x.p.Uninstall(context.Background()); err != nil {
		t.Fatalf("error %v", err)
	}
	if x.err.Len() != 0 {
		t.Errorf("stderr %q", x.err.String())
	}
	if _, ok := x.fake.Containers["dp-unit-proxy"]; ok {
		t.Error("container not removed")
	}
}

// "uninstall" does not remove a container that it could not stop.
func TestUninstallStopsAtFailedStop(t *testing.T) {
	x := newFixture()
	x.running()
	x.fake.Errors["stop"] = errors.New("timeout")
	if err := x.p.Uninstall(context.Background()); !errors.Is(err, ErrReported) {
		t.Fatalf("error %v", err)
	}
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, []string{"stop dp-unit-proxy"}) {
		t.Errorf("calls %q", got)
	}
}

func TestListNotRunningMessage(t *testing.T) {
	x := newFixture()
	if err := x.p.List(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := x.out.String(); got != "Service not running. You can start it with ./start-proxy.sh\n" {
		t.Errorf("output %q", got)
	}
	x.out.Reset()
	x.p.Styled = true
	_ = x.p.List(context.Background(), true)
	if got := x.out.String(); got != "Service not running. You can start it with \033[1m./start-proxy.sh\033[0m\n" {
		t.Errorf("styled output %q", got)
	}
}

// 47 dashes, as in bash 1.3.0.
const line47 = "-----------------------------------------------"

// The footer shows the ports of the running container, not the settings
// (an accepted difference to bash 1.3.0, which printed the option values).
func TestListFooterUsesContainerPorts(t *testing.T) {
	x := newFixture()
	x.running()
	c := x.fake.Containers["dp-unit-proxy"]
	c.Env = map[string]string{"HTTP_PORT": "18080", "HTTPS_PORT": "18443"}
	c.HostPorts = []string{"18080", "18443"}
	x.fake.Containers["dp-unit-proxy"] = c
	x.fake.ExecResults["/bin/bash -c /app/show-vhosts.sh"] = enginetest.ExecResult{Stdout: "https://app.localhost\n"}
	if err := x.p.List(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Showing available vhosts",
		line47,
		"https://app.localhost",
		line47,
		"You can see the list of vhosts at http://localhost:18080 or https://localhost:18443",
	}
	if got := lines(x.out.String()); !reflect.DeepEqual(got, want) {
		t.Errorf("output:\n got %q\nwant %q", got, want)
	}
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, []string{"exec dp-unit-proxy /bin/bash -c /app/show-vhosts.sh"}) {
		t.Errorf("calls %q", got)
	}
}

func TestListUsesTTYOnlyWhenAsked(t *testing.T) {
	x := newFixture()
	x.running()
	_ = x.p.List(context.Background(), true)
	if got := x.fake.Recorded(); !reflect.DeepEqual(got, []string{"exec -t dp-unit-proxy /bin/bash -c /app/show-vhosts.sh"}) {
		t.Errorf("calls %q", got)
	}
}

// show-vhosts.sh exits 1 when there are no vhosts, after its message.
func TestListZeroVhostsKeepsFooter(t *testing.T) {
	x := newFixture()
	x.running()
	x.fake.ExecResults["/bin/bash -c /app/show-vhosts.sh"] = enginetest.ExecResult{Stdout: "No vhosts found\n", Exit: 1}
	if err := x.p.List(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	out := x.out.String()
	if !strings.Contains(out, "No vhosts found\n"+line47+"\nYou can see the list of vhosts at http://localhost:8080 or https://localhost:8443\n") {
		t.Errorf("output %q", out)
	}
}

func rootCA(t *testing.T, line string) (stderr string, calls []string) {
	t.Helper()
	x := newFixture()
	x.running()
	x.fake.ExecResults["/app/check-root-ca.sh"] = enginetest.ExecResult{Stdout: line + "\n"}
	x.p.WarnRootCA(context.Background())
	if x.out.Len() != 0 {
		t.Errorf("stdout %q", x.out.String())
	}
	return x.err.String(), x.fake.Recorded()
}

func TestRootCAWarningOwnRoot(t *testing.T) {
	got, calls := rootCA(t, "status=expiring owner=dev-proxy not_after=Dec  9 12:00:00 2026 GMT")
	want := "WARNING: the dev-proxy root CA " + certs + "/RootCa.crt expires on Dec  9 12:00:00 2026 GMT.\n" +
		"To renew it: stop the proxy (./start-proxy.sh stop), delete RootCa.* in " + certs +
		", start the proxy (./start-proxy.sh), and import the new RootCa.crt into your browsers and systems.\n"
	if got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
	if !reflect.DeepEqual(calls, []string{"exec dp-unit-proxy /app/check-root-ca.sh"}) {
		t.Errorf("calls %q", calls)
	}
}

func TestRootCAWarningExternalRoot(t *testing.T) {
	got, _ := rootCA(t, "status=expired owner=external not_after=Jan  1 00:00:00 2026 GMT")
	want := "WARNING: the root CA " + certs + "/RootCa.crt has expired on Jan  1 00:00:00 2026 GMT. It is managed outside dev-proxy: renew it there.\n"
	if got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
}

func TestRootCAWarningUsesRootName(t *testing.T) {
	got, _ := rootCA(t, "status=expiring owner=dev-proxy name=MyCa not_after=Dec  9 12:00:00 2026 GMT")
	want := "WARNING: the dev-proxy root CA " + certs + "/MyCa.crt expires on Dec  9 12:00:00 2026 GMT.\n" +
		"To renew it: stop the proxy (./start-proxy.sh stop), delete MyCa.* in " + certs +
		", start the proxy (./start-proxy.sh), and import the new MyCa.crt into your browsers and systems.\n"
	if got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
	got, _ = rootCA(t, "status=expired owner=external name=MyCa not_after=Jan  1 00:00:00 2026 GMT")
	want = "WARNING: the root CA " + certs + "/MyCa.crt has expired on Jan  1 00:00:00 2026 GMT. It is managed outside dev-proxy: renew it there.\n"
	if got != want {
		t.Errorf("external stderr:\n got %q\nwant %q", got, want)
	}
}

func TestRootCASilentWhenOK(t *testing.T) {
	for _, line := range []string{
		"status=ok owner=dev-proxy not_after=Dec  1 00:00:00 2036 GMT",
		"status=missing owner=external not_after=unknown",
	} {
		if got, _ := rootCA(t, line); got != "" {
			t.Errorf("%q: stderr %q", line, got)
		}
	}
}

// Images 1.2.x have no check script: the exec fails, and nothing is printed.
func TestRootCASilentForOldImage(t *testing.T) {
	x := newFixture()
	x.running()
	x.fake.ExecResults["/app/check-root-ca.sh"] = enginetest.ExecResult{
		Stderr: "Error: crun: executable file `/app/check-root-ca.sh` not found in $PATH", Exit: 127,
	}
	x.p.WarnRootCA(context.Background())
	if x.out.Len()+x.err.Len() != 0 {
		t.Errorf("output %q %q", x.out.String(), x.err.String())
	}
	x.fake.ExecResults["/app/check-root-ca.sh"] = enginetest.ExecResult{Err: errors.New("OCI runtime exec failed")}
	x.p.WarnRootCA(context.Background())
	if x.out.Len()+x.err.Len() != 0 {
		t.Errorf("output %q %q", x.out.String(), x.err.String())
	}
}

func TestRootCALogsCheckCall(t *testing.T) {
	x := newFixture()
	x.running()
	log := filepath.Join(t.TempDir(), "calls.log")
	x.p.Hooks = testhooks.Hooks{CallLog: log}
	x.p.WarnRootCA(context.Background())
	b, _ := os.ReadFile(log)
	if string(b) != "engine exec dp-unit-proxy /app/check-root-ca.sh\n" {
		t.Errorf("call log %q", b)
	}
}
