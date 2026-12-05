# shellcheck shell=bash
# Sandbox for start-proxy.sh runs (sourced by tests/lib/common.sh).
#
# A script in the sandbox sees a PATH with only $DP_TMP/bin: links to the host
# tools that the scripts use, plus the shims from tests/shims/. The engine shim
# has the name $DP_ENGINE only, so "command -v podman" fails in Docker jobs.

DP_SANDBOX_TOOLS="bash sh env awk sed grep sort tail head cut tr cat mkdir mv cp rm chmod sleep id mktemp dirname basename date uname perl jq getopt tput"

# Creates $DP_TMP/bin. Needs DP_TMP, DP_ENGINE and DP_REPO.
dp_sandbox_init() {
	local bin=$DP_TMP/bin tool path missing=
	mkdir -p "$bin"
	for tool in $DP_SANDBOX_TOOLS; do
		if path=$(type -P "$tool"); then
			ln -s "$path" "$bin/$tool"
		else
			missing="$missing $tool"
		fi
	done
	[ -z "$missing" ] || fail "tools missing on this host:$missing"

	DP_REAL_ENGINE=$(type -P "$DP_ENGINE") || fail "$DP_ENGINE not found in PATH"
	ln -s "$DP_REPO/tests/shims/engine" "$bin/$DP_ENGINE"
	ln -s "$DP_REPO/tests/shims/curl" "$bin/curl"
	ln -s "$DP_REPO/tests/shims/ping" "$bin/ping"
}

# Runs a command in the sandbox. The DP_* variables configure the shims.
# DP_MASTER_SCRIPT must be set by the caller (see dp_run_script).
# DP_OFFLINE=1 makes the ping and curl shims fail like a host without internet.
dp_sandbox_run() {
	[ -n "${DP_TMP-}" ] || fail "call dp_setup first"
	env DP_TMP="$DP_TMP" PATH="$DP_TMP/bin" TERM=xterm SHELL="$DP_TMP/bin/bash" \
		DP_HOST_PATH="$PATH" DP_REAL_ENGINE="$DP_REAL_ENGINE" \
		DP_IMAGE_LABEL="$DP_IMAGE_LABEL" DP_MASTER_SCRIPT="$DP_MASTER_SCRIPT" \
		DP_OFFLINE="${DP_OFFLINE-}" \
		"$@"
}

# Like dp_sandbox_run, but with a pseudo-terminal, as in a user's terminal
# (old scripts run "exec -it", which Docker refuses without a terminal).
# Its stdin is /dev/null, so the pseudo-terminal never changes the mode of the
# user's own terminal.
# Uses Python's pty module; falls back to script(1) from util-linux where
# python3 is not installed. Both run the command through bash -c.
dp_sandbox_run_tty() {
	local command tty_tool
	command=$(printf '%q ' "$@")
	# Python first: on stdin EOF, pty.spawn only stops reading stdin. util-linux
	# script(1) writes a character into the terminal at EOF; with "docker exec
	# -it" the container's terminal echoes it as "^@" into the output. A BSD
	# script(1) (macOS) has no -qec, so only util-linux script is a fallback.
	if tty_tool=$(type -P python3); then
		dp_sandbox_run "$tty_tool" -c 'import os, pty, sys; sys.exit(os.waitstatus_to_exitcode(pty.spawn(sys.argv[1:])))' \
			"$DP_TMP/bin/bash" -c "$command" </dev/null
	elif tty_tool=$(type -P script) && "$tty_tool" --version 2>/dev/null | grep -q util-linux; then
		dp_sandbox_run "$tty_tool" -qec "$command" /dev/null </dev/null
	else
		fail "a run with a terminal needs python3 or script (util-linux)"
	fi
}
