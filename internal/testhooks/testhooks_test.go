package testhooks

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFromEnv(t *testing.T) {
	env := map[string]string{
		"DEV_PROXY_TEST_NO_PULL":           "1",
		"DEV_PROXY_TEST_CALL_LOG":          "/tmp/x.log",
		"DEV_PROXY_TEST_DEFAULT_CONTAINER": "dp-test-proxy",
		"DEV_PROXY_TEST_DEFAULT_NETWORK":   "dp_test_net",
		"DEV_PROXY_TEST_OFFLINE":           "1",
		"DEV_PROXY_TEST_SCRIPT_URL":        "file:///m.sh",
		"DEV_PROXY_TEST_TAGS_URL":          "file:///t.json",
		"DEV_PROXY_TEST_RELEASE_URL":       "file:///r",
	}
	got := FromEnv(func(k string) string { return env[k] })
	want := Hooks{
		NoPull: true, CallLog: "/tmp/x.log",
		DefaultContainer: "dp-test-proxy", DefaultNetwork: "dp_test_net",
		Offline: true, ScriptURL: "file:///m.sh", TagsURL: "file:///t.json", ReleaseURL: "file:///r",
	}
	if got != want {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

// The harness sets DEV_PROXY_TEST_OFFLINE=$DP_OFFLINE, which is often empty:
// an empty value means "not set", like [ -n ... ] in bash.
func TestFromEnvEmptyValuesAreOff(t *testing.T) {
	env := map[string]string{"DEV_PROXY_TEST_OFFLINE": "", "DEV_PROXY_TEST_NO_PULL": ""}
	if got := FromEnv(func(k string) string { return env[k] }); got != (Hooks{}) {
		t.Errorf("got %+v, want no hooks", got)
	}
}

// Log appends one line per call, in the format of the bash test shims
// (tests/shims/engine and tests/shims/curl), so dp_shim_calls finds it.
func TestCallLogFormat(t *testing.T) {
	p := filepath.Join(t.TempDir(), "shim-calls.log")
	if err := os.WriteFile(p, []byte("engine network inspect n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := Hooks{CallLog: p}
	h.Log("engine pull dontfreakout/dev-proxy:latest")
	h.Log("engine exec dp-test-proxy /app/check-root-ca.sh")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	want := "engine network inspect n\n" +
		"engine pull dontfreakout/dev-proxy:latest\n" +
		"engine exec dp-test-proxy /app/check-root-ca.sh\n"
	if string(b) != want {
		t.Errorf("log:\n%s\nwant:\n%s", b, want)
	}
}

func TestLogWithoutFileDoesNothing(t *testing.T) {
	Hooks{}.Log("engine pull x") // must not panic or write anywhere
}
