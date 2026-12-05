package proxy

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dontfreakout/dev-proxy/internal/buildinfo"
	"github.com/dontfreakout/dev-proxy/internal/engine"
	"github.com/dontfreakout/dev-proxy/internal/engine/enginetest"
)

func statusFixture(t *testing.T) fixture {
	t.Helper()
	x := newFixture()
	x.running()
	c := x.fake.Containers["dp-unit-proxy"]
	c.Image = "dontfreakout/dev-proxy:latest"
	c.Labels = map[string]string{"version": "1.3.0"}
	c.RestartPolicy = "unless-stopped"
	x.fake.Containers["dp-unit-proxy"] = c
	x.p.ConfigPath = "/home/u/.config/dev-proxy/config.yaml"
	x.p.ConfigExists = true
	x.fake.ExecResults["/app/show-vhosts.sh --list"] = enginetestExec("a.localhost\nb.localhost\n", 0)
	x.fake.ExecResults["/app/check-root-ca.sh"] = enginetestExec("status=ok owner=dev-proxy name=RootCa not_after=Dec 9 12:00:00 2030 GMT\n", 0)
	return x
}

func TestStatusRunning(t *testing.T) {
	x := statusFixture(t)
	var gotLabel string
	x.p.Notes = func(_ context.Context, label string) []string {
		gotLabel = label
		return []string{"Script is out of date. Run './start-proxy.sh update' to update."}
	}
	code, err := x.p.Status(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	want := []string{
		"launcher: " + buildinfo.Version,
		"engine: Podman (rootless)",
		"engine host: unix:///run/user/1000/podman/podman.sock",
		"container: dp-unit-proxy",
		"state: running",
		"image: dontfreakout/dev-proxy:latest",
		"image version: 1.3.0",
		"http port: 8080",
		"https port: 8443",
		"restart policy: unless-stopped",
		"vhosts: 2",
		"root CA: status=ok owner=dev-proxy name=RootCa not_after=Dec 9 12:00:00 2030 GMT",
		"config file: /home/u/.config/dev-proxy/config.yaml (exists)",
		"update: Script is out of date. Run './start-proxy.sh update' to update.",
	}
	got := lines(x.out.String())
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if gotLabel != "1.3.0" {
		t.Errorf("label %q", gotLabel)
	}
	if x.err.Len() != 0 {
		t.Errorf("stderr %q", x.err.String())
	}
	for _, c := range x.fake.Recorded() {
		if strings.HasPrefix(c, "pull") || strings.HasPrefix(c, "create") || strings.HasPrefix(c, "start") || strings.HasPrefix(c, "stop") {
			t.Errorf("status changed something: %q", c)
		}
	}
}

func TestStatusNoVhostsAndMissingConfig(t *testing.T) {
	x := statusFixture(t)
	x.p.ConfigExists = false
	x.fake.ExecResults["/app/show-vhosts.sh --list"] = enginetestExec("No server names found in the nginx configuration.\n", 1)
	code, err := x.p.Status(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	out := x.out.String()
	for _, w := range []string{"vhosts: 0\n", "config file: /home/u/.config/dev-proxy/config.yaml (missing)\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in\n%s", w, out)
		}
	}
}

func TestStatusStopped(t *testing.T) {
	x := statusFixture(t)
	c := x.fake.Containers["dp-unit-proxy"]
	c.State = "exited"
	x.fake.Containers["dp-unit-proxy"] = c
	code, err := x.p.Status(context.Background())
	if err != nil || code != 3 {
		t.Fatalf("code %d err %v", code, err)
	}
	out := x.out.String()
	if !strings.Contains(out, "state: exited\n") || strings.Contains(out, "vhosts:") || strings.Contains(out, "root CA:") {
		t.Errorf("output:\n%s", out)
	}
	for _, c := range x.fake.Recorded() {
		if strings.HasPrefix(c, "exec") {
			t.Errorf("exec in a stopped container: %q", c)
		}
	}
}

func TestStatusNoContainerExitsThree(t *testing.T) {
	x := newFixture()
	called := ""
	x.p.Notes = func(_ context.Context, label string) []string { called = "yes:" + label; return nil }
	code, err := x.p.Status(context.Background())
	if err != nil || code != 3 {
		t.Fatalf("code %d err %v", code, err)
	}
	if !strings.Contains(x.out.String(), "state: not found\n") {
		t.Errorf("output:\n%s", x.out.String())
	}
	if called != "yes:" {
		t.Errorf("notes called %q: want a call without a label", called)
	}
}

func TestStatusEngineErrorExitsOne(t *testing.T) {
	x := newFixture()
	x.fake.Errors["container"] = errors.New("engine is down")
	code, err := x.p.Status(context.Background())
	if err == nil || code != 1 {
		t.Fatalf("code %d err %v", code, err)
	}
	if !strings.Contains(err.Error(), "engine is down") {
		t.Errorf("err %v", err)
	}
}

// Images 1.2.x have no check-root-ca.sh: the exec fails, and no line shows.
func TestStatusOldImageHasNoRootCALine(t *testing.T) {
	x := statusFixture(t)
	delete(x.fake.ExecResults, "/app/check-root-ca.sh")
	x.fake.ExecResults["/app/check-root-ca.sh"] = enginetestExec("", 127)
	code, err := x.p.Status(context.Background())
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	if strings.Contains(x.out.String(), "root CA") {
		t.Errorf("output:\n%s", x.out.String())
	}
	x.out.Reset()
	x.fake.ExecResults["/app/check-root-ca.sh"] = enginetestExecErr(errors.New("executable file not found"))
	if code, _ := x.p.Status(context.Background()); code != 0 || strings.Contains(x.out.String(), "root CA") {
		t.Errorf("exec error: code %d output:\n%s", code, x.out.String())
	}
}

func TestStatusPortsFromHostPortsWithoutEnv(t *testing.T) {
	x := statusFixture(t)
	c := x.fake.Containers["dp-unit-proxy"]
	c.Env = nil
	c.HostPorts = []string{"18080", "18443"}
	x.fake.Containers["dp-unit-proxy"] = c
	x.p.Status(context.Background())
	if !strings.Contains(x.out.String(), "http port: 18080\nhttps port: 18443\n") {
		t.Errorf("output:\n%s", x.out.String())
	}
}

var _ = engine.Container{}

func enginetestExec(out string, exit int) enginetest.ExecResult {
	return enginetest.ExecResult{Stdout: out, Exit: exit}
}

func enginetestExecErr(err error) enginetest.ExecResult { return enginetest.ExecResult{Err: err} }
