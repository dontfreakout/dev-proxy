# shellcheck shell=bash
# Sandbox for start-proxy.sh runs (sourced by tests/lib/common.sh).
#
# A script in the sandbox sees a PATH with only $DP_TMP/bin: links to the host
# tools that the scripts and the bootstrap use, plus the shims from
# tests/shims/. The engine shim has the name $DP_ENGINE only, so
# "command -v podman" fails in Docker jobs. The Go launcher talks to the engine
# socket directly: the engine shim serves the old bash scripts only.

DP_SANDBOX_TOOLS="bash sh env awk sed grep sort tail head cut tr cat mkdir mv cp rm chmod sleep id mktemp dirname basename date uname perl jq getopt tput"
# The bootstrap checks the SHA-256 with one of these: at least one must exist.
DP_SANDBOX_SHA256_TOOLS="sha256sum shasum"

# Creates $DP_TMP/bin and the Docker Hub tag list of the image under test
# ($DP_TMP/hub-tags.json). Needs DP_TMP, DP_ENGINE, DP_REPO and DP_IMAGE_LABEL.
dp_sandbox_init() {
	local bin=$DP_TMP/bin tool path missing='' sha256=''
	mkdir -p "$bin"
	for tool in $DP_SANDBOX_TOOLS; do
		if path=$(type -P "$tool"); then
			ln -s "$path" "$bin/$tool"
		else
			missing="$missing $tool"
		fi
	done
	for tool in $DP_SANDBOX_SHA256_TOOLS; do
		if path=$(type -P "$tool"); then
			ln -s "$path" "$bin/$tool"
			sha256=1
		fi
	done
	[ -n "$sha256" ] || missing="$missing sha256sum-or-shasum"
	[ -z "$missing" ] || fail "tools missing on this host:$missing"

	DP_REAL_ENGINE=$(type -P "$DP_ENGINE") || fail "$DP_ENGINE not found in PATH"
	DP_REAL_CURL=$(type -P curl) || fail "curl not found in PATH"
	ln -s "$DP_REPO/tests/shims/engine" "$bin/$DP_ENGINE"
	ln -s "$DP_REPO/tests/shims/curl" "$bin/curl"
	ln -s "$DP_REPO/tests/shims/ping" "$bin/ping"

	# What Docker Hub answers: "latest" and the version label of the image
	# under test. The curl shim serves it to old scripts, the launcher reads it
	# through DEV_PROXY_TEST_TAGS_URL.
	printf '{"count":2,"results":[{"name":"latest"},{"name":"%s"}]}\n' "$DP_IMAGE_LABEL" >"$DP_TMP/hub-tags.json"
}

# Runs a command in the sandbox. The DP_* variables configure the shims, the
# DEV_PROXY_TEST_* variables the launcher (they replace the master script URL,
# the Docker Hub tags URL and the release download URL with local files, skip
# the pull, and log the launcher's pulls, root CA checks and requests in the
# shim call log). Old scripts get the same variables: they run the bootstrap
# after an update. The launcher keeps its binaries in $DP_TMP/data
# (XDG_DATA_HOME); the engine shim gives the real engine the user's value.
# DP_MASTER_SCRIPT must be set by the caller (see dp_run_script).
# DP_OFFLINE=1 makes the ping and curl shims and the launcher's requests fail
# like a host without internet.
# DP_DEFAULT_NAMES=1 makes DP_CONTAINER and DP_NETWORK the launcher's default
# names (see dp_run_script).
dp_sandbox_run() {
	[ -n "${DP_TMP-}" ] || fail "call dp_setup first"
	local default_container='' default_network=''
	if [ -n "${DP_DEFAULT_NAMES-}" ]; then
		default_container=$DP_CONTAINER
		default_network=$DP_NETWORK
	fi
	env DP_TMP="$DP_TMP" PATH="$DP_TMP/bin" TERM=xterm SHELL="$DP_TMP/bin/bash" \
		DP_HOST_PATH="$PATH" DP_REAL_ENGINE="$DP_REAL_ENGINE" DP_REAL_CURL="$DP_REAL_CURL" \
		DP_IMAGE_LABEL="$DP_IMAGE_LABEL" DP_MASTER_SCRIPT="$DP_MASTER_SCRIPT" \
		DP_OFFLINE="${DP_OFFLINE-}" \
		DP_HOST_XDG_DATA_HOME="${XDG_DATA_HOME-}" XDG_DATA_HOME="$DP_TMP/data" \
		DEV_PROXY_TEST_SCRIPT_URL="file://$DP_MASTER_SCRIPT" \
		DEV_PROXY_TEST_TAGS_URL="file://$DP_TMP/hub-tags.json" \
		DEV_PROXY_TEST_RELEASE_URL="file://$DP_TMP/release" \
		DEV_PROXY_TEST_OFFLINE="${DP_OFFLINE-}" \
		DEV_PROXY_TEST_NO_PULL=1 \
		DEV_PROXY_TEST_CALL_LOG="$DP_TMP/shim-calls.log" \
		DEV_PROXY_TEST_DEFAULT_CONTAINER="$default_container" \
		DEV_PROXY_TEST_DEFAULT_NETWORK="$default_network" \
		"$@"
}

# Like dp_sandbox_run, but with a pseudo-terminal, as in a user's terminal
# (old scripts run "exec -it", which Docker refuses without a terminal; the
# launcher asks its setup questions only in a terminal).
# Its stdin is /dev/null, or the text of DP_TTY_INPUT (the answers that a user
# types). Never the user's own terminal, so the pseudo-terminal never changes
# its mode.
# Uses Python's pty module; falls back to script(1) from util-linux where
# python3 is not installed. Both run the command through bash -c.
# The run is limited to DP_TTY_TIMEOUT seconds (default 120) when timeout (or
# gtimeout) exists: an unexpected question cannot block the suite. On a
# timeout the exit code is 124.
dp_sandbox_run_tty() {
	local command tty_tool input=/dev/null limit_tool
	local -a limit=()
	if limit_tool=$(type -P timeout) || limit_tool=$(type -P gtimeout); then
		limit=("$limit_tool" "${DP_TTY_TIMEOUT:-120}")
	fi
	command=$(printf '%q ' "$@")
	if [ -n "${DP_TTY_INPUT-}" ]; then
		input=$DP_TMP/tty-input
		printf '%s\n' "$DP_TTY_INPUT" >"$input"
	fi
	# Python first: on stdin EOF, pty.spawn only stops reading stdin. util-linux
	# script(1) writes a character into the terminal at EOF; with "docker exec
	# -it" the container's terminal echoes it as "^@" into the output. A BSD
	# script(1) (macOS) has no -qec, so only util-linux script is a fallback.
	if tty_tool=$(type -P python3); then
		dp_sandbox_run ${limit[@]+"${limit[@]}"} "$tty_tool" -c 'import os, pty, sys; sys.exit(os.waitstatus_to_exitcode(pty.spawn(sys.argv[1:])))' \
			"$DP_TMP/bin/bash" -c "$command" <"$input"
	elif tty_tool=$(type -P script) && "$tty_tool" --version 2>/dev/null | grep -q util-linux; then
		dp_sandbox_run ${limit[@]+"${limit[@]}"} "$tty_tool" -qec "$command" /dev/null <"$input"
	else
		fail "a run with a terminal needs python3 or script (util-linux)"
	fi
}
