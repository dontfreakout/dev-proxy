package enginetest

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dontfreakout/dev-proxy/internal/engine"
)

func TestFakeLifecycleAndCalls(t *testing.T) {
	ctx := context.Background()
	f := New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.CreateNetwork(ctx, "net"))
	must(f.Pull(ctx, "img:1"))
	must(f.Create(ctx, engine.CreateSpec{Name: "c", Image: "img:1", Network: "net",
		Env: []string{"HTTP_PORT=80", "X=a=b"}, Ports: []int{80, 443}, RestartPolicy: "unless-stopped"}))
	must(f.Start(ctx, "c"))
	f.ExecResults["echo hi"] = ExecResult{Stdout: "hi\n", Stderr: "w\n", Exit: 3}
	var out, errb bytes.Buffer
	code, err := f.Exec(ctx, "c", []string{"echo", "hi"}, false, &out, &errb)
	must(err)
	if code != 3 || out.String() != "hi\n" || errb.String() != "w\n" {
		t.Errorf("exec: %d %q %q", code, out.String(), errb.String())
	}
	c, ok, err := f.Container(ctx, "c")
	must(err)
	if !ok || c.State != "running" || c.Env["X"] != "a=b" || !reflect.DeepEqual(c.HostPorts, []string{"80", "443"}) {
		t.Errorf("container: %+v", c)
	}
	must(f.Stop(ctx, "c"))
	must(f.Remove(ctx, "c"))
	must(f.RemoveNetwork(ctx, "net"))
	if _, ok, _ := f.Container(ctx, "c"); ok {
		t.Error("container still there")
	}
	want := []string{"network create net", "pull img:1", "create c", "start c", "exec c echo hi",
		"stop c", "remove c", "network remove net"}
	if got := f.Recorded(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls:\n got %q\nwant %q", got, want)
	}
}

func TestFakeConfiguredErrors(t *testing.T) {
	ctx := context.Background()
	f := New()
	boom := errors.New("boom")
	f.Errors["pull"] = boom
	if err := f.Pull(ctx, "x"); err != boom {
		t.Errorf("pull: %v", err)
	}
	f.Errors["create"] = boom
	if err := f.Create(ctx, engine.CreateSpec{Name: "c"}); err != boom {
		t.Errorf("create: %v", err)
	}
	if _, ok, _ := f.Container(ctx, "c"); ok {
		t.Error("a failed create must not add a container")
	}
	if got := f.Recorded(); !reflect.DeepEqual(got, []string{"pull x", "create c"}) {
		t.Errorf("calls %q", got)
	}
	if err := f.Start(ctx, "missing"); err == nil {
		t.Error("start of a missing container must fail")
	}
}
