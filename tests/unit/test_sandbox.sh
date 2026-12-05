# shellcheck shell=bash
# Unit tests for the integration harness: the curl shim and the pty run.

# A sandbox with only what these tests need. The "real curl" is a stub that
# prints its arguments.
_sb_setup() {
	DP_TMP=$UNIT_TMP/dp
	mkdir -p "$DP_TMP/bin"
	DP_REAL_CURL=$UNIT_TMP/real-curl
	printf '#!/bin/sh\necho "real:$*"\n' >"$DP_REAL_CURL"
	chmod +x "$DP_REAL_CURL"
	DP_MASTER_SCRIPT=$UNIT_TMP/master.sh
	echo "master body" >"$DP_MASTER_SCRIPT"
	export DP_TMP DP_REAL_CURL DP_MASTER_SCRIPT
	unset DP_OFFLINE
}

_sb_curl() { # <curl arguments>
	status=0
	out=$("$DP_REPO/tests/shims/curl" "$@" 2>&1) || status=$?
}

test_curl_shim_file_urls_go_to_real_curl() {
	local status out
	_sb_setup
	_sb_curl -fsSL -o /dev/null file:///a/b
	assert_eq 0 "$status" "exit code"
	assert_contains "$out" "real:-fsSL -o /dev/null file:///a/b" "real curl got the call"
	assert_contains "$(cat "$DP_TMP/shim-calls.log")" "match=file" "logged as file"
}

test_curl_shim_mixed_urls_do_not_reach_real_curl() {
	local status out
	_sb_setup
	_sb_curl file:///a/b https://example.invalid/x
	assert_eq 7 "$status" "exit code"
	assert_not_contains "$out" "real:" "real curl did not run"
	assert_contains "$(cat "$DP_TMP/shim-calls.log")" "match=none" "logged as none"
	assert_not_contains "$(cat "$DP_TMP/shim-calls.log")" "match=file" "not logged as file"
}

test_curl_shim_still_serves_master() {
	local status out
	_sb_setup
	_sb_curl -fsSL https://raw.githubusercontent.com/dontfreakout/dev-proxy/master/start-proxy.sh
	assert_eq 0 "$status" "exit code"
	assert_eq "master body" "$out" "master body"
}

test_sandbox_tty_run_is_limited_by_timeout() {
	local status=0 out
	command -v timeout >/dev/null || command -v gtimeout >/dev/null || return 0
	command -v python3 >/dev/null || return 0
	_sb_setup
	ln -s "$(type -P bash)" "$DP_TMP/bin/bash"
	ln -s "$(type -P sleep)" "$DP_TMP/bin/sleep"
	DP_REAL_ENGINE=none DP_IMAGE_LABEL=x
	export DP_REAL_ENGINE DP_IMAGE_LABEL
	# shellcheck source=tests/lib/sandbox.sh
	. "$DP_REPO/tests/lib/sandbox.sh"
	DP_TTY_TIMEOUT=1 dp_sandbox_run_tty sleep 30 || status=$?
	assert_eq 124 "$status" "the run is stopped by timeout"
}
