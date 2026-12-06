package update

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestHandoverEnv(t *testing.T) {
	in := []string{"HOME=/home/u", "DEV_PROXY_HANDOVER=", "PATH=/usr/bin", "DEV_PROXY_HANDOVER=0", "A=b=c"}
	got := HandoverEnv(in)
	want := []string{"HOME=/home/u", "PATH=/usr/bin", "A=b=c", "DEV_PROXY_HANDOVER=1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if strings.Join(in, "|") != "HOME=/home/u|DEV_PROXY_HANDOVER=|PATH=/usr/bin|DEV_PROXY_HANDOVER=0|A=b=c" {
		t.Errorf("the input changed: %q", in)
	}
}

// The hand-over runs "bash <script> <args...>": bash from PATH, else
// /bin/bash. The arguments pass unchanged.
func TestHandoverCommand(t *testing.T) {
	args := []string{"update", "-c", "my proxy", "--", ""}
	path, argv, env := handoverCommand("/home/u/start-proxy.sh", args, []string{"X=1"},
		func(string) (string, error) { return "/usr/local/bin/bash", nil })
	if path != "/usr/local/bin/bash" {
		t.Errorf("path %q", path)
	}
	if want := append([]string{"/usr/local/bin/bash", "/home/u/start-proxy.sh"}, args...); !reflect.DeepEqual(argv, want) {
		t.Errorf("argv %q, want %q", argv, want)
	}
	if !reflect.DeepEqual(env, []string{"X=1", "DEV_PROXY_HANDOVER=1"}) {
		t.Errorf("env %q", env)
	}

	path, argv, _ = handoverCommand("s", nil, nil, func(string) (string, error) { return "", errors.New("not found") })
	if path != "/bin/bash" || !reflect.DeepEqual(argv, []string{"/bin/bash", "s"}) {
		t.Errorf("fallback: %q %q", path, argv)
	}
}
