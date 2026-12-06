//go:build engine

package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// These tests need a real engine. Set DP_TEST_ENGINE_HOST, for example
// unix:///run/user/1000/podman/podman.sock. They create only objects whose
// names start with dp-go-test-.

func testClient(t *testing.T) Client {
	t.Helper()
	host := os.Getenv("DP_TEST_ENGINE_HOST")
	if host == "" {
		t.Skip("DP_TEST_ENGINE_HOST is not set")
	}
	c, err := Connect(context.Background(), Endpoint{Kind: Podman, Host: host, Desc: "test engine"}, OSSystem())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func randomName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "dp-go-test-" + hex.EncodeToString(b)
}

func TestEngineNetworkLifecycle(t *testing.T) {
	c := testClient(t)
	ctx := context.Background()
	name := randomName(t)
	t.Cleanup(func() { _ = c.RemoveNetwork(ctx, name) })

	if ok, err := c.NetworkExists(ctx, name); err != nil || ok {
		t.Fatalf("before create: %v, %v", ok, err)
	}
	if err := c.CreateNetwork(ctx, name); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.NetworkExists(ctx, name); err != nil || !ok {
		t.Fatalf("after create: %v, %v", ok, err)
	}
	if err := c.RemoveNetwork(ctx, name); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.NetworkExists(ctx, name); err != nil || ok {
		t.Fatalf("after remove: %v, %v", ok, err)
	}
}

func TestEngineContainerLifecycle(t *testing.T) {
	c := testClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const image = "docker.io/library/alpine:3"
	netName, name := randomName(t), randomName(t)
	t.Cleanup(func() {
		bg := context.Background()
		_ = c.Remove(bg, name)
		_ = c.RemoveNetwork(bg, netName)
	})

	if err := c.Pull(ctx, image); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if err := c.CreateNetwork(ctx, netName); err != nil {
		t.Fatal(err)
	}
	const portA, portB = 28080, 28443
	spec := CreateSpec{
		Name: name, Image: image, Network: netName,
		Env:           []string{"HTTP_PORT=28080", "HTTPS_PORT=28443"},
		Ports:         []int{portA, portB},
		SecurityOpt:   []string{"label=disable"},
		RestartPolicy: "unless-stopped",
		Cmd:           []string{"sleep", "300"},
	}
	if err := c.Create(ctx, spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := c.Start(ctx, name); err != nil {
		t.Fatalf("start: %v", err)
	}

	got, ok, err := c.Container(ctx, name)
	if err != nil || !ok {
		t.Fatalf("container: %v, %v", ok, err)
	}
	if got.Name != name || got.State != "running" {
		t.Errorf("name/state: %+v", got)
	}
	if got.Env["HTTP_PORT"] != "28080" || got.Env["HTTPS_PORT"] != "28443" {
		t.Errorf("env: %v", got.Env)
	}
	if !reflect.DeepEqual(got.HostPorts, []string{"28080", "28443"}) {
		t.Errorf("host ports: %v", got.HostPorts)
	}
	if got.RestartPolicy != "unless-stopped" {
		t.Errorf("restart policy: %q", got.RestartPolicy)
	}

	var out, errb bytes.Buffer
	code, err := c.Exec(ctx, name, []string{"sh", "-c", "echo out; echo err >&2; exit 7"}, false, &out, &errb)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if code != 7 || strings.TrimSpace(out.String()) != "out" || strings.TrimSpace(errb.String()) != "err" {
		t.Errorf("exec: code %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	out.Reset()
	code, err = c.Exec(ctx, name, []string{"echo", "tty"}, true, &out, nil)
	if err != nil || code != 0 || strings.TrimSpace(out.String()) != "tty" {
		t.Errorf("exec tty: code %d, out %q, err %v", code, out.String(), err)
	}

	if err := c.Stop(ctx, name); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if got, _, _ := c.Container(ctx, name); got.State == "running" {
		t.Errorf("state after stop: %q", got.State)
	}
	if err := c.Remove(ctx, name); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, ok, err := c.Container(ctx, name); ok || err != nil {
		t.Errorf("after remove: %v, %v", ok, err)
	}
	if err := c.RemoveNetwork(ctx, netName); err != nil {
		t.Fatalf("network remove: %v", err)
	}
}
