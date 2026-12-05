package cli

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func noEnv(string) string { return "" }

func mustParse(t *testing.T, args ...string) Invocation {
	t.Helper()
	inv, err := Parse(args, noEnv)
	if err != nil {
		t.Fatalf("Parse(%q): unexpected error %v", args, err)
	}
	return inv
}

func parseErr(t *testing.T, args ...string) string {
	t.Helper()
	_, err := Parse(args, noEnv)
	var ue *UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("Parse(%q): want *UsageError, got %v", args, err)
	}
	return ue.Msg
}

func TestCommandAfterOptions(t *testing.T) {
	inv := mustParse(t, "-s", "8443", "stop")
	if inv.HTTPSPort != 8443 || inv.Command != "stop" {
		t.Errorf("got %+v", inv)
	}
}

func TestCommandBeforeOptions(t *testing.T) {
	inv := mustParse(t, "list", "-c", "x", "-n", "y")
	if inv.Command != "list" || inv.Container != "x" || inv.Network != "y" {
		t.Errorf("got %+v", inv)
	}
}

func TestLongOptionsTakeValues(t *testing.T) {
	inv := mustParse(t, "--network", "foo", "--container", "bar", "--secure", "9443", "--insecure", "9080")
	if inv.Network != "foo" || inv.Container != "bar" || inv.HTTPSPort != 9443 || inv.HTTPPort != 9080 || inv.Command != "start" {
		t.Errorf("got %+v", inv)
	}
}

func TestLongOptionEquals(t *testing.T) {
	inv := mustParse(t, "--secure=9443", "--insecure=9080", "--network=foo", "--container=bar", "uninstall")
	if inv.Network != "foo" || inv.Container != "bar" || inv.HTTPSPort != 9443 || inv.HTTPPort != 9080 || inv.Command != "uninstall" {
		t.Errorf("got %+v", inv)
	}
}

func TestShortOptionAttachedValue(t *testing.T) {
	inv := mustParse(t, "-s9443", "-i9080", "-nfoo", "-cbar")
	if inv.Network != "foo" || inv.Container != "bar" || inv.HTTPSPort != 9443 || inv.HTTPPort != 9080 {
		t.Errorf("got %+v", inv)
	}
}

func TestNoArgumentsKeepDefaults(t *testing.T) {
	inv := mustParse(t)
	want := Invocation{Command: "start"}
	if !reflect.DeepEqual(inv, want) {
		t.Errorf("got %+v, want %+v", inv, want)
	}
}

func TestUnknownOptionFails(t *testing.T) {
	if got := parseErr(t, "--bogus"); got != "unknown option --bogus" {
		t.Errorf("got %q", got)
	}
	if got := parseErr(t, "-x"); got != "unknown option -x" {
		t.Errorf("got %q", got)
	}
}

func TestMissingValueFails(t *testing.T) {
	for _, o := range []string{"-s", "--secure", "-i", "--insecure", "-n", "--network", "-c", "--container", "--engine"} {
		if got := parseErr(t, o); got != "option "+o+" needs a value" {
			t.Errorf("%s: got %q", o, got)
		}
	}
	if got := parseErr(t, "--secure="); got != "option --secure needs a value" {
		t.Errorf("--secure=: got %q", got)
	}
	if got := parseErr(t, "-n", ""); got != "option -n needs a value" {
		t.Errorf("empty network: got %q", got)
	}
}

func TestDoubleDashIsAccepted(t *testing.T) {
	if inv := mustParse(t, "--"); inv.Command != "start" {
		t.Errorf("lone --: %+v", inv)
	}
	if inv := mustParse(t, "-s", "9443", "--", "stop"); inv.Command != "stop" || inv.HTTPSPort != 9443 {
		t.Errorf("command after --: %+v", inv)
	}
	if inv := mustParse(t, "list", "--", "-c", "x"); inv.Command != "list" || inv.Container != "x" {
		t.Errorf("option after --: %+v", inv)
	}
}

func TestTwoCommandsFail(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"stop", "list"}, "only one command is allowed: stop, list"},
		{[]string{"stop", "-s", "1", "stop"}, "only one command is allowed: stop, stop"},
		{[]string{"start", "list"}, "only one command is allowed: start, list"},
		{[]string{"foo", "stop"}, "only one command is allowed: foo, stop"},
	}
	for _, c := range cases {
		if got := parseErr(t, c.args...); got != c.want {
			t.Errorf("%q: got %q, want %q", c.args, got, c.want)
		}
	}
}

func TestStartWordStarts(t *testing.T) {
	inv := mustParse(t, "start")
	if inv.Command != "start" || len(inv.Warnings) != 0 {
		t.Errorf("got %+v", inv)
	}
}

func TestUnknownWordWarnsAndStarts(t *testing.T) {
	inv := mustParse(t, "restart", "-c", "x")
	if inv.Command != "start" || inv.Container != "x" {
		t.Errorf("got %+v", inv)
	}
	want := []string{"Unknown command 'restart', starting the proxy (see --help)."}
	if !reflect.DeepEqual(inv.Warnings, want) {
		t.Errorf("warnings %q, want %q", inv.Warnings, want)
	}
}

func TestVersionFlag(t *testing.T) {
	if inv := mustParse(t, "-v"); !inv.Version {
		t.Errorf("-v: %+v", inv)
	}
	if inv := mustParse(t, "stop", "--version"); !inv.Version {
		t.Errorf("--version: %+v", inv)
	}
}

func TestHelpFlag(t *testing.T) {
	if inv := mustParse(t, "-h"); !inv.Help {
		t.Errorf("-h: %+v", inv)
	}
	if inv := mustParse(t, "--help"); !inv.Help {
		t.Errorf("--help: %+v", inv)
	}
	// Bash exits at the flag: an earlier bad option still fails, later ones are not read.
	if got := parseErr(t, "--bogus", "-h"); got != "unknown option --bogus" {
		t.Errorf("got %q", got)
	}
	if inv := mustParse(t, "-h", "--bogus", "stop", "list"); !inv.Help {
		t.Errorf("later arguments: %+v", inv)
	}
	if inv := mustParse(t, "-v", "--bogus"); !inv.Version {
		t.Errorf("-v then bad option: %+v", inv)
	}
}

func TestNewCommands(t *testing.T) {
	for _, c := range []string{"status", "cert-install", "self-update", "list", "stop", "update", "uninstall"} {
		inv := mustParse(t, c)
		if inv.Command != c || len(inv.Warnings) != 0 {
			t.Errorf("%s: got %+v", c, inv)
		}
	}
}

func TestEngineOption(t *testing.T) {
	for _, args := range [][]string{{"--engine", "podman"}, {"--engine=podman"}} {
		if inv := mustParse(t, args...); inv.Engine != "podman" {
			t.Errorf("%q: %+v", args, inv)
		}
	}
	if inv := mustParse(t, "status", "--engine", "docker"); inv.Engine != "docker" || inv.Command != "status" {
		t.Errorf("docker: %+v", inv)
	}
	if got := parseErr(t, "--engine", "lxc"); !strings.Contains(got, "lxc") {
		t.Errorf("got %q", got)
	}
}

func TestDryRunOnlyWithCertInstall(t *testing.T) {
	if inv := mustParse(t, "cert-install", "--dry-run"); !inv.DryRun || inv.Command != "cert-install" {
		t.Errorf("got %+v", inv)
	}
	if inv := mustParse(t, "--dry-run", "cert-install"); !inv.DryRun {
		t.Errorf("before the command: %+v", inv)
	}
	for _, args := range [][]string{{"--dry-run"}, {"stop", "--dry-run"}} {
		if got := parseErr(t, args...); got != "option --dry-run works only with cert-install" {
			t.Errorf("%q: got %q", args, got)
		}
	}
}

func TestPrepareUpdateHidden(t *testing.T) {
	if strings.Contains(Usage("dev-proxy", false), "prepare-update") {
		t.Error("Usage names --prepare-update")
	}
	inv := mustParse(t, "--prepare-update")
	if !inv.PrepareUpdate {
		t.Errorf("got %+v", inv)
	}
}

func TestPrepareUpdateReadsContainerLeniently(t *testing.T) {
	inv := mustParse(t, "--prepare-update", "update", "-c", "x", "--bogus")
	if !inv.PrepareUpdate || inv.Container != "x" {
		t.Errorf("got %+v", inv)
	}
	inv = mustParse(t, "--prepare-update", "stop", "list", "-n", "net", "--engine", "bad", "--dry-run", "-s")
	if !inv.PrepareUpdate || inv.Network != "net" || inv.Engine != "" {
		t.Errorf("got %+v", inv)
	}
	inv = mustParse(t, "--prepare-update", "update", "--engine", "podman", "-h")
	if !inv.PrepareUpdate || inv.Engine != "podman" || inv.Help {
		t.Errorf("got %+v", inv)
	}
}

func TestPortZeroPaddedAndInvalid(t *testing.T) {
	if inv := mustParse(t, "-s", "080"); inv.HTTPSPort != 80 {
		t.Errorf("080: %+v", inv)
	}
	for _, v := range []string{"0", "65536", "abc", "-1", "8o", "000"} {
		if got := parseErr(t, "-i", v); got != "invalid port "+v {
			t.Errorf("%s: got %q", v, got)
		}
	}
	if inv := mustParse(t, "-s", "65535"); inv.HTTPSPort != 65535 {
		t.Errorf("65535: %+v", inv)
	}
}

func TestEnvPortsCountAsGiven(t *testing.T) {
	env := func(k string) string {
		switch k {
		case "SECURE_PORT":
			return "7443"
		case "INSECURE_PORT":
			return "7080"
		}
		return ""
	}
	inv, err := Parse(nil, env)
	if err != nil || inv.HTTPSPort != 7443 || inv.HTTPPort != 7080 {
		t.Errorf("env only: %+v, %v", inv, err)
	}
	inv, err = Parse([]string{"-s", "9443"}, env)
	if err != nil || inv.HTTPSPort != 9443 || inv.HTTPPort != 7080 {
		t.Errorf("option wins: %+v, %v", inv, err)
	}
}

func TestInvalidEnvPortIsIgnoredWithWarning(t *testing.T) {
	bad := func(k string) string {
		if k == "SECURE_PORT" {
			return "x"
		}
		if k == "INSECURE_PORT" {
			return "70000"
		}
		return ""
	}
	inv, err := Parse([]string{"stop"}, bad)
	if err != nil || inv.HTTPSPort != 0 || inv.HTTPPort != 0 || inv.Command != "stop" {
		t.Fatalf("got %+v, %v", inv, err)
	}
	want := []string{"ignoring SECURE_PORT=x: not a valid port", "ignoring INSECURE_PORT=70000: not a valid port"}
	if !reflect.DeepEqual(inv.Warnings, want) {
		t.Errorf("warnings %q, want %q", inv.Warnings, want)
	}
	// An option wins: no warning for the port it set.
	inv, err = Parse([]string{"-s", "9443"}, bad)
	if err != nil || inv.HTTPSPort != 9443 || len(inv.Warnings) != 1 {
		t.Errorf("got %+v, %v", inv, err)
	}
	// A bad value from an option stays an error, whatever the environment says.
	if got := parseErr(t, "-s", "x"); got != "invalid port x" {
		t.Errorf("got %q", got)
	}
}

func TestUsageHasNoEscapeCodesWhenPlain(t *testing.T) {
	out := Usage("start-proxy.sh", false)
	if !strings.Contains(out, "Usage: start-proxy.sh [options] [command]") {
		t.Errorf("usage line missing:\n%s", out)
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, `\033`) {
		t.Error("plain usage has escape codes")
	}
	for _, w := range []string{"status", "cert-install", "self-update", "--engine <podman|docker>", "--dry-run", "Multiple hosts on one container:", "name: proxy_network"} {
		if !strings.Contains(out, w) {
			t.Errorf("usage lacks %q", w)
		}
	}
	styled := Usage("start-proxy.sh", true)
	if !strings.Contains(styled, "\x1b[1mUsage:\x1b[0m") || !strings.Contains(styled, "\x1b[3m") {
		t.Error("styled usage lacks bold or italic")
	}
}
