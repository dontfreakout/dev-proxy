// Package testhooks reads the test-only environment variables of the
// launcher. The bash integration harness sets them; they are never
// documented for users.
package testhooks

import "os"

// Hooks holds the test-only settings. The zero value means "no tests".
type Hooks struct {
	// NoPull skips the image pull (DEV_PROXY_TEST_NO_PULL), like the
	// engine shim of the harness: the image under test stays.
	NoPull bool
	// CallLog is the file that Log appends to (DEV_PROXY_TEST_CALL_LOG).
	CallLog string
	// DefaultContainer and DefaultNetwork replace the default names
	// dev-proxy and proxy_network (DEV_PROXY_TEST_DEFAULT_CONTAINER and
	// DEV_PROXY_TEST_DEFAULT_NETWORK), so a test can use the config file
	// without the user's real proxy.
	DefaultContainer, DefaultNetwork string
	// Offline makes every update check request fail (DEV_PROXY_TEST_OFFLINE).
	Offline bool
	// ScriptURL, TagsURL and ReleaseURL replace the master script URL, the
	// Docker Hub tags URL and the release download base URL
	// (DEV_PROXY_TEST_SCRIPT_URL, DEV_PROXY_TEST_TAGS_URL,
	// DEV_PROXY_TEST_RELEASE_URL).
	ScriptURL, TagsURL, ReleaseURL string
}

// FromEnv reads the hooks. An empty value counts as not set.
func FromEnv(getenv func(string) string) Hooks {
	return Hooks{
		NoPull:           getenv("DEV_PROXY_TEST_NO_PULL") != "",
		CallLog:          getenv("DEV_PROXY_TEST_CALL_LOG"),
		DefaultContainer: getenv("DEV_PROXY_TEST_DEFAULT_CONTAINER"),
		DefaultNetwork:   getenv("DEV_PROXY_TEST_DEFAULT_NETWORK"),
		Offline:          getenv("DEV_PROXY_TEST_OFFLINE") != "",
		ScriptURL:        getenv("DEV_PROXY_TEST_SCRIPT_URL"),
		TagsURL:          getenv("DEV_PROXY_TEST_TAGS_URL"),
		ReleaseURL:       getenv("DEV_PROXY_TEST_RELEASE_URL"),
	}
}

// Log appends line to CallLog, in the format of the harness shims
// (tests/shims/engine, tests/shims/curl), so that dp_shim_calls finds it:
//
//	engine pull <image>
//	engine exec <container> /app/check-root-ca.sh
//	curl <url> match=master|hub|none
//
// Without CallLog it does nothing. Errors are ignored: the log is for tests.
func (h Hooks) Log(line string) {
	if h.CallLog == "" {
		return
	}
	f, err := os.OpenFile(h.CallLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line + "\n")
	_ = f.Close()
}
