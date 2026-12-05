# shellcheck shell=bash
# Unit tests for the bootstrap start-proxy.sh (run by tests/unit/run.sh).
#
# Each test calls _bs_setup: it makes a copy of the bootstrap in $UNIT_TMP with
# the four checksum lines set to the checksum of a fake binary, and sets PATH to
# $UNIT_TMP/bin only: links to the host tools that the bootstrap uses, plus the
# stubs uname and curl. The fake binary is a sh script. The stub curl "downloads"
# it from $UNIT_TMP/release. HOME and XDG_DATA_HOME are in $UNIT_TMP, so no test
# can reach the real cache folder or the network.
#
# Environment of the stubs (all optional):
#   STUB_UNAME_S, STUB_UNAME_M   output of uname -s and uname -m
#   STUB_CURL_FAIL               curl exits 22
#   STUB_CURL_KILL               curl sends this signal (INT, TERM, HUP) to the bootstrap
#   STUB_VERSION_OUT             the --version output of the fake binary
#   STUB_VERSION_ERR             --version prints this line and one more to stderr, exits 126
#   RUN_LOG (set by _bs_setup)   every call of the fake binary, also --version
#   STUB_BIN_STATUS              exit code of the fake binary for other arguments
# shellcheck disable=SC2329 # tests replace functions of the script

BOOTSTRAP_UNDER_TEST=$DP_REPO/start-proxy.sh
BS_OLD_URL=https://raw.githubusercontent.com/dontfreakout/dev-proxy/v1.3.0/start-proxy.sh
RELEASE_URL_DEFAULT=https://github.com/dontfreakout/dev-proxy/releases/download
# Not linked: sha256sum in the shasum test, perl, readlink.
BS_TOOLS="cat chmod cp cut dirname grep id mkdir mktemp mv rm sed tr"

_bs_version() {
	grep -m 1 'VERSION=' "$BOOTSTRAP_UNDER_TEST" | cut -d = -f 2
}

_bs_setup() { # [0: no sha256sum, only shasum]
	local tool path sum
	BS_VERSION=$(_bs_version)
	mkdir -p "$UNIT_TMP/bin" "$UNIT_TMP/release" "$UNIT_TMP/self" "$UNIT_TMP/home" "$UNIT_TMP/data"
	for tool in $BS_TOOLS; do
		if path=$(type -P "$tool"); then
			ln -s "$path" "$UNIT_TMP/bin/$tool"
		fi
	done
	BS_SHA256SUM=$(type -P sha256sum)
	if [ "${1-1}" = 1 ]; then
		ln -s "$BS_SHA256SUM" "$UNIT_TMP/bin/sha256sum"
	else
		# Only shasum: it prints the same format as sha256sum.
		printf '#!/bin/sh\nshift 2\nexec %s "$@"\n' "$BS_SHA256SUM" >"$UNIT_TMP/bin/shasum"
		chmod +x "$UNIT_TMP/bin/shasum"
	fi
	cat >"$UNIT_TMP/release/fake" <<'FAKE'
#!/bin/sh
echo "run:$*" >>"$RUN_LOG"
case "$1" in
--version)
	if [ -n "${STUB_VERSION_ERR-}" ]; then
		echo "$STUB_VERSION_ERR" >&2
		echo "second error line" >&2
		exit 126
	fi
	echo "${STUB_VERSION_OUT:-dev-proxy version @VERSION@}"
	exit 0
	;;
esac
{
	echo "script:${DEV_PROXY_SCRIPT-unset}"
	for a in "$@"; do echo "arg:$a"; done
} >>"$BIN_LOG"
exit "${STUB_BIN_STATUS:-0}"
FAKE
	sed "s/@VERSION@/$BS_VERSION/" "$UNIT_TMP/release/fake" >"$UNIT_TMP/release/dev-proxy-linux-amd64"
	rm "$UNIT_TMP/release/fake"
	for tool in linux-arm64 darwin-amd64 darwin-arm64; do
		cp "$UNIT_TMP/release/dev-proxy-linux-amd64" "$UNIT_TMP/release/dev-proxy-$tool"
	done
	sum=$("$BS_SHA256SUM" "$UNIT_TMP/release/dev-proxy-linux-amd64" | cut -d ' ' -f 1)
	sed -e "s/^\(SHA256_[a-z0-9_]*\)=.*/\1=$sum/" "$BOOTSTRAP_UNDER_TEST" >"$UNIT_TMP/self/start-proxy.sh"
	BS_SCRIPT=$UNIT_TMP/self/start-proxy.sh

	cat >"$UNIT_TMP/bin/uname" <<'STUB'
#!/bin/sh
case "$1" in
-s) echo "${STUB_UNAME_S:-Linux}" ;;
-m) echo "${STUB_UNAME_M:-x86_64}" ;;
esac
STUB
	cat >"$UNIT_TMP/bin/curl" <<'STUB'
#!/bin/sh
echo "$*" >>"$CURL_LOG"
[ -z "${STUB_CURL_FAIL-}" ] || exit 22
[ -z "${STUB_CURL_KILL-}" ] || kill "-$STUB_CURL_KILL" "$PPID"
out=
url=
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out=$2; shift ;;
	--connect-timeout | --max-time) shift ;;
	-*) ;;
	*) url=$1 ;;
	esac
	shift
done
cp "$RELEASE_DIR/${url##*/}" "$out"
STUB
	chmod +x "$UNIT_TMP/bin/uname" "$UNIT_TMP/bin/curl"

	PATH=$UNIT_TMP/bin
	export CURL_LOG=$UNIT_TMP/curl.log BIN_LOG=$UNIT_TMP/bin.log RUN_LOG=$UNIT_TMP/run.log RELEASE_DIR=$UNIT_TMP/release
	: >"$CURL_LOG"
	: >"$BIN_LOG"
	: >"$RUN_LOG"
	export HOME=$UNIT_TMP/home XDG_DATA_HOME=$UNIT_TMP/data
	unset DEV_PROXY_TEST_RELEASE_URL STUB_CURL_KILL STUB_CURL_FAIL STUB_VERSION_OUT STUB_VERSION_ERR STUB_BIN_STATUS STUB_UNAME_S STUB_UNAME_M
	BS_CACHE=$XDG_DATA_HOME/dev-proxy/bin
	BS_BIN=$BS_CACHE/dev-proxy-$BS_VERSION-linux-amd64
}

# Runs the bootstrap as a script. Sets out and status.
_bs_run() { # <args>
	status=0
	out=$("$BASH" "$BS_SCRIPT" "$@" 2>&1) || status=$?
}

# Number of entries (also hidden ones) in <dir>.
_bs_count() { # <dir>
	local n=0 f
	for f in "$1"/* "$1"/.[!.]*; do
		[ ! -e "$f" ] || n=$((n + 1))
	done
	echo "$n"
}

# Puts the fake binary in the cache.
_bs_cache() {
	mkdir -p "$BS_CACHE"
	cp "$UNIT_TMP/release/dev-proxy-linux-amd64" "$BS_BIN"
	chmod 755 "$BS_BIN"
}

test_bootstrap_first_version_line_is_canonical() {
	local first
	first=$(grep -m 1 'VERSION=' "$BOOTSTRAP_UNDER_TEST")
	case "$first" in
	VERSION=[0-9]*.[0-9]*.[0-9]*) echo "ok: $first" ;;
	*) fail "the first VERSION= line is not canonical: $first" ;;
	esac
	assert_eq "#!/usr/bin/env bash" "$(sed -n 1p "$BOOTSTRAP_UNDER_TEST")" "first line"
}

test_bootstrap_format_matches_go_parser() {
	local out
	out=$("$DP_REPO/ci/check-version.sh" --bootstrap 2>&1) ||
		fail "check-version --bootstrap failed: $out"
	assert_contains "$out" "ok" "check-version result"
}

test_bootstrap_bash_n() {
	"$BASH" -n "$BOOTSTRAP_UNDER_TEST"
	assert_eq 0 $? "bash -n"
}

test_bootstrap_parses_in_posix_mode() {
	"$BASH" --posix -n "$BOOTSTRAP_UNDER_TEST"
	assert_eq 0 $? "bash --posix -n"
}

_bs_platform() { # <uname -s> <uname -m>
	STUB_UNAME_S=$1 STUB_UNAME_M=$2 _platform
}

test_bootstrap_platform_mapping() {
	local status=0 out
	_bs_setup
	# shellcheck source=start-proxy.sh
	. "$BS_SCRIPT"
	assert_eq "linux amd64" "$(_bs_platform Linux x86_64)" "Linux x86_64"
	assert_eq "linux amd64" "$(_bs_platform Linux amd64)" "Linux amd64"
	assert_eq "linux arm64" "$(_bs_platform Linux aarch64)" "Linux aarch64"
	assert_eq "darwin arm64" "$(_bs_platform Darwin arm64)" "Darwin arm64"
	assert_eq "darwin amd64" "$(_bs_platform Darwin x86_64)" "Darwin x86_64"
	out=$(_bs_platform FreeBSD amd64 2>&1) || status=$?
	assert_eq 1 "$status" "FreeBSD fails"
	assert_contains "$out" "Linux" "message names Linux"
	assert_contains "$out" "macOS" "message names macOS"
	assert_contains "$out" "$BS_OLD_URL" "message names the bash 1.3.0 URL"
	assert_eq 1 "$(printf '%s\n' "$out" | grep -c .)" "one line"
	status=0
	out=$(_bs_platform Linux riscv64 2>&1) || status=$?
	assert_eq 1 "$status" "riscv64 fails"
}

test_bootstrap_downloads_checks_and_caches() {
	local status out
	_bs_setup
	_bs_run --some arg
	assert_eq 0 "$status" "exit code: $out"
	[ -x "$BS_BIN" ] || fail "binary is not cached and executable: $BS_BIN"
	assert_contains "$(cat "$CURL_LOG")" "https://github.com/dontfreakout/dev-proxy/releases/download/v$BS_VERSION/dev-proxy-linux-amd64" "asset URL"
	assert_contains "$(cat "$CURL_LOG")" "-fsSL" "curl flags"
	assert_contains "$(cat "$CURL_LOG")" "--connect-timeout 10" "connect timeout"
	assert_contains "$(cat "$CURL_LOG")" "--max-time 600" "total limit"
	assert_eq 1 "$(_bs_count "$BS_CACHE")" "only the binary is in the cache folder"
}

test_bootstrap_checksum_mismatch_removes_temp_and_fails() {
	local status out
	_bs_setup
	echo tampered >>"$UNIT_TMP/release/dev-proxy-linux-amd64"
	_bs_run
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "checksum" "message names the step"
	assert_contains "$out" "dev-proxy-linux-amd64" "message names the asset URL"
	_bs_assert_manual_line
	assert_eq 0 "$(_bs_count "$BS_CACHE")" "cache folder is empty"
	assert_eq "" "$(cat "$RUN_LOG")" "the unverified binary never ran (not even --version)"
}

test_bootstrap_download_error_fails() {
	local status out
	_bs_setup
	export STUB_CURL_FAIL=1
	_bs_run
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "download" "message names the step"
	assert_contains "$out" "/v$BS_VERSION/dev-proxy-linux-amd64" "message names the asset URL"
	_bs_assert_manual_line
	assert_eq 0 "$(_bs_count "$BS_CACHE")" "cache folder is empty"
}

test_bootstrap_test_run_failure_names_min_os_and_old_url() {
	local status out
	_bs_setup
	export STUB_VERSION_OUT="something else"
	_bs_run
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "may need macOS 13" "minimum macOS, not a sure cause"
	assert_contains "$out" "kernel 3.2" "minimum Linux kernel"
	assert_contains "$out" "$BS_OLD_URL" "bash 1.3.0 URL"
	assert_contains "$out" "/v$BS_VERSION/dev-proxy-linux-amd64" "asset URL"
	assert_contains "$out" "something else" "the output of the failed run"
	assert_eq 1 "$(_bs_error_lines | grep -c .)" "one line: $out"
	assert_eq 0 "$(_bs_count "$BS_CACHE")" "cache folder is empty"
}

# A binary that cannot run (for example "Permission denied" on a noexec home):
# the first stderr line of the test run comes before the hint.
test_bootstrap_test_run_failure_prints_first_error_line() {
	local status out
	_bs_setup
	export STUB_VERSION_ERR="stub: Permission denied"
	_bs_run
	assert_eq 1 "$status" "exit code"
	assert_eq 1 "$(_bs_error_lines | grep -c .)" "one line: $out"
	assert_contains "$out" "test run failed for $RELEASE_URL_DEFAULT/v$BS_VERSION/dev-proxy-linux-amd64: stub: Permission denied. It may need macOS 13" "the error line, then the hint"
	assert_not_contains "$out" "second error line" "only the first error line"
	assert_eq 0 "$(_bs_count "$BS_CACHE")" "cache folder is empty"
}

# A file that is no program for this system: the shell's own message.
test_bootstrap_test_run_failure_of_a_foreign_binary() {
	local status out sum
	_bs_setup
	printf 'not\000a\000program\n' >"$UNIT_TMP/release/dev-proxy-linux-amd64"
	sum=$("$BS_SHA256SUM" "$UNIT_TMP/release/dev-proxy-linux-amd64" | cut -d ' ' -f 1)
	sed -i.bak -e "s/^\(SHA256_linux_amd64\)=.*/\1=$sum/" "$BS_SCRIPT"
	# The shell message in English.
	export LC_ALL=C
	_bs_run
	assert_eq 1 "$status" "exit code"
	assert_eq 1 "$(_bs_error_lines | grep -c .)" "one line: $out"
	assert_contains "$out" "cannot execute binary file" "the shell message"
	assert_contains "$out" "may need macOS 13" "the hint"
}

test_bootstrap_cached_binary_runs_without_download() {
	local status out
	_bs_setup
	_bs_cache
	export STUB_VERSION_OUT="not checked on a normal run"
	_bs_run x
	assert_eq 0 "$status" "exit code: $out"
	assert_eq "" "$(cat "$CURL_LOG")" "no download"
	assert_contains "$(cat "$BIN_LOG")" "arg:x" "the binary ran"
}

test_bootstrap_exec_passes_args_and_script_path() {
	local status out
	_bs_setup
	_bs_cache
	_bs_run -s 8443 "two words" list
	assert_eq 0 "$status" "exit code: $out"
	assert_eq "script:$BS_SCRIPT
arg:-s
arg:8443
arg:two words
arg:list" "$(cat "$BIN_LOG")" "script path and arguments"
}

test_bootstrap_exec_keeps_exit_status() {
	local status out
	_bs_setup
	_bs_cache
	export STUB_BIN_STATUS=3
	_bs_run status
	assert_eq 3 "$status" "exit code of the binary"
}

test_bootstrap_stdin_has_empty_script() {
	local status=0 out
	_bs_setup
	_bs_cache
	out=$("$BASH" -s -- list <"$BS_SCRIPT" 2>&1) || status=$?
	assert_eq 0 "$status" "exit code: $out"
	assert_eq "script:
arg:list" "$(cat "$BIN_LOG")" "empty script path"
}

# "bash dev-proxy list": bash finds the script through PATH, from another
# folder. $0 is then "dev-proxy", but the binary must run and get the full path.
test_bootstrap_path_lookup_runs_with_full_script_path() {
	local status=0 out
	_bs_setup
	_bs_cache
	mkdir -p "$UNIT_TMP/pathbin" "$UNIT_TMP/elsewhere"
	cp "$BS_SCRIPT" "$UNIT_TMP/pathbin/dev-proxy"
	out=$(cd "$UNIT_TMP/elsewhere" && PATH=$UNIT_TMP/pathbin:$PATH "$BASH" dev-proxy list 2>&1) || status=$?
	assert_eq 0 "$status" "exit code: $out"
	assert_eq "script:$UNIT_TMP/pathbin/dev-proxy
arg:list" "$(cat "$BIN_LOG")" "the binary ran with the full script path"
}

# "sh start-proxy.sh" on macOS is bash 3.2 in POSIX mode.
test_bootstrap_posix_mode_runs_cached_binary() {
	local status=0 out
	_bs_setup
	_bs_cache
	out=$("$BASH" --posix "$BS_SCRIPT" -s 8443 list 2>&1) || status=$?
	assert_eq 0 "$status" "exit code: $out"
	assert_eq "script:$BS_SCRIPT
arg:-s
arg:8443
arg:list" "$(cat "$BIN_LOG")" "script path and arguments"
}

test_bootstrap_posix_mode_prepare_update() {
	local status=0 out
	_bs_setup
	out=$("$BASH" --posix "$BS_SCRIPT" --prepare-update update 2>&1) || status=$?
	assert_eq 0 "$status" "exit code: $out"
	[ -x "$BS_BIN" ] || fail "binary is not cached"
	assert_eq "script:unset
arg:--prepare-update
arg:update" "$(cat "$BIN_LOG")" "the binary got --prepare-update"
}

test_bootstrap_prepare_update_exits_zero_when_ready() {
	local status out
	_bs_setup
	_bs_cache
	_bs_run --prepare-update
	assert_eq 0 "$status" "exit code: $out"
}

test_bootstrap_prepare_update_downloads_when_needed() {
	local status out
	_bs_setup
	_bs_run --prepare-update
	assert_eq 0 "$status" "exit code: $out"
	[ -x "$BS_BIN" ] || fail "binary is not cached"
}

test_bootstrap_prepare_update_passes_args_to_binary() {
	local status out
	_bs_setup
	_bs_cache
	export STUB_BIN_STATUS=7
	_bs_run --prepare-update -s 8443 list
	assert_eq 7 "$status" "exit code of the binary"
	assert_eq "script:unset
arg:--prepare-update
arg:-s
arg:8443
arg:list" "$(cat "$BIN_LOG")" "arguments, no script path"
}

test_bootstrap_prepare_update_fails_on_download_error() {
	local status out
	_bs_setup
	export STUB_CURL_FAIL=1
	_bs_run --prepare-update
	assert_eq 1 "$status" "exit code"
	assert_eq "" "$(cat "$BIN_LOG")" "binary never ran"
}

test_bootstrap_prepare_update_fails_when_binary_check_fails() {
	local status out
	_bs_setup
	_bs_cache
	export STUB_VERSION_OUT="dev-proxy version 0.0.1"
	_bs_run --prepare-update list
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "macOS 13" "message names the minimum systems"
	assert_eq "" "$(cat "$BIN_LOG")" "binary got no --prepare-update"
}

test_bootstrap_removes_other_versions() {
	local status out
	_bs_setup
	mkdir -p "$BS_CACHE"
	: >"$BS_CACHE/dev-proxy-0.9.0-linux-amd64"
	: >"$BS_CACHE/dev-proxy-1.2.3-darwin-arm64"
	: >"$BS_CACHE/other-file"
	_bs_run
	assert_eq 0 "$status" "exit code: $out"
	[ -x "$BS_BIN" ] || fail "new binary missing"
	[ ! -e "$BS_CACHE/dev-proxy-0.9.0-linux-amd64" ] || fail "old binary stays"
	[ ! -e "$BS_CACHE/dev-proxy-1.2.3-darwin-arm64" ] || fail "old binary stays"
	[ -e "$BS_CACHE/other-file" ] || fail "other file removed"
}

test_bootstrap_release_url_override() {
	local status out
	_bs_setup
	export DEV_PROXY_TEST_RELEASE_URL=http://stub.test/rel
	_bs_run
	assert_eq 0 "$status" "exit code: $out"
	assert_contains "$(cat "$CURL_LOG")" "http://stub.test/rel/v$BS_VERSION/dev-proxy-linux-amd64" "URL"
	assert_not_contains "$(cat "$CURL_LOG")" "github.com" "no default base"
}

test_bootstrap_shasum_fallback() {
	local status out
	_bs_setup 0
	[ ! -e "$UNIT_TMP/bin/sha256sum" ] || fail "sha256sum is on the test PATH"
	_bs_run
	assert_eq 0 "$status" "exit code: $out"
	[ -x "$BS_BIN" ] || fail "binary is not cached"
}

test_bootstrap_shasum_fallback_detects_mismatch() {
	local status out
	_bs_setup 0
	echo tampered >>"$UNIT_TMP/release/dev-proxy-linux-amd64"
	_bs_run
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "checksum" "message"
	assert_eq "" "$(cat "$RUN_LOG")" "the unverified binary never ran (not even --version)"
}

# Replaces the tool <name> on the test PATH with a stub that prints a message
# and fails.
_bs_break() { # <tool>
	rm -f "$UNIT_TMP/bin/$1"
	printf '#!/bin/sh\necho "stub-%s-error: tool message" >&2\nexit 1\n' "$1" >"$UNIT_TMP/bin/$1"
	/bin/chmod +x "$UNIT_TMP/bin/$1"
}

# The lines of $out that are not the download notice.
_bs_error_lines() {
	printf '%s\n' "$out" | grep -v '^Downloading '
}

_bs_assert_stop_cleans() { # <signal>
	local status out
	_bs_setup
	export STUB_CURL_KILL=$1
	_bs_run
	assert_eq 130 "$status" "exit code after $1"
	assert_eq 0 "$(_bs_count "$BS_CACHE")" "no temp file after $1"
	assert_eq "" "$(cat "$RUN_LOG")" "the binary never ran after $1"
}

test_bootstrap_term_during_download_removes_temp_file() { _bs_assert_stop_cleans TERM; }
test_bootstrap_int_during_download_removes_temp_file() { _bs_assert_stop_cleans INT; }
test_bootstrap_hup_during_download_removes_temp_file() { _bs_assert_stop_cleans HUP; }

test_bootstrap_no_signal_trap_after_download() {
	local traps
	_bs_setup
	# shellcheck source=start-proxy.sh
	. "$BS_SCRIPT"
	_ensure_binary
	[ -x "$BS_BIN" ] || fail "binary is not cached"
	traps=$(trap -p)
	assert_not_contains "$traps" "INT" "no INT trap"
	assert_not_contains "$traps" "TERM" "no TERM trap"
	assert_not_contains "$traps" "HUP" "no HUP trap"
}

# The second line of a download failure: the manual steps.
_bs_assert_manual_line() {
	local manual
	manual=$(_bs_error_lines | sed -n 2p)
	assert_contains "$manual" "by hand" "manual line: $out"
	assert_contains "$manual" "/v$BS_VERSION/dev-proxy-linux-amd64" "manual line names the asset URL"
	assert_contains "$manual" "$BS_BIN" "manual line names the cache file"
	assert_contains "$manual" "chmod +x" "manual line names chmod"
	assert_contains "$manual" "$BS_OLD_URL" "manual line names the bash 1.3.0 URL"
}

_bs_assert_step_and_manual_lines() { # <tool> <step text>
	local tool=$1
	_bs_setup
	_bs_break "$tool"
	_bs_run
	assert_eq 1 "$status" "$tool: exit code"
	assert_eq 2 "$(_bs_error_lines | grep -c .)" "$tool: the step line and the manual line: $out"
	assert_contains "$(_bs_error_lines | sed -n 1p)" "/v$BS_VERSION/dev-proxy-linux-amd64" "$tool: names the asset URL"
	assert_contains "$(_bs_error_lines | sed -n 1p)" "$2" "$tool: names the step"
	_bs_assert_manual_line
	assert_not_contains "$out" "stub-$tool-error" "$tool: the tool message is hidden"
	assert_eq 0 "$(_bs_count "$BS_CACHE")" "$tool: no temp file left"
}

test_bootstrap_mkdir_failure_names_step_and_manual_steps() {
	_bs_assert_step_and_manual_lines mkdir "cannot create the folder"
}

test_bootstrap_mktemp_failure_names_step_and_manual_steps() {
	_bs_assert_step_and_manual_lines mktemp "cannot write to the folder"
}

test_bootstrap_chmod_failure_names_step_and_manual_steps() {
	_bs_assert_step_and_manual_lines chmod "cannot make the binary executable"
}

test_bootstrap_mv_failure_names_step_and_manual_steps() {
	_bs_assert_step_and_manual_lines mv "cannot move the binary"
}

test_bootstrap_prints_download_line_on_first_run_only() {
	local status out
	_bs_setup
	_bs_run
	assert_eq 0 "$status" "exit code: $out"
	assert_eq 1 "$(printf '%s\n' "$out" | grep -c '^Downloading dev-proxy ')" "one download line"
	assert_contains "$out" "Downloading dev-proxy $BS_VERSION for linux/amd64 (first run of this version)" "download line"
	_bs_run
	assert_eq 0 "$status" "second run: exit code: $out"
	assert_not_contains "$out" "Downloading" "no line when the binary is cached"
}
