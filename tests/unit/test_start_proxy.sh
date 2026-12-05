# shellcheck shell=bash
# Unit tests for start-proxy.sh (run by tests/unit/run.sh).
#
# Each test calls _load first: it sources the script (the source guard skips
# main) with the config folder in $UNIT_TMP, and sets PATH to $UNIT_TMP/bin
# only: links to the host tools that the script uses, plus the stubs that the
# test writes there (engine, curl, ping). So no test can reach the real
# engine, the network or the user's config folder. The file that "update"
# replaces (SCRIPT_PATH) is a copy in $UNIT_TMP: when sourced, $0 is the
# test runner.
# shellcheck disable=SC2329 # tests replace functions of the script

SCRIPT_UNDER_TEST=$DP_REPO/start-proxy.sh
# Not linked: perl, sort, getopt. The script must not use them (no "sort -V"
# and no long options in BSD getopt on macOS).
UNIT_TOOLS="awk cat chmod cp cut dirname grep id mkdir mktemp mv rm sed tr"

_load() {
	local tool path
	# PATH first: sourcing must never reach the real engine.
	if [ ! -d "$UNIT_TMP/bin" ]; then
		mkdir "$UNIT_TMP/bin"
		for tool in $UNIT_TOOLS; do
			if path=$(type -P "$tool"); then
				ln -s "$path" "$UNIT_TMP/bin/$tool"
			fi
		done
	fi
	PATH=$UNIT_TMP/bin
	export ENGINE_LOG=$UNIT_TMP/engine.log CURL_LOG=$UNIT_TMP/curl.log
	: >"$ENGINE_LOG"
	rm -f "$ENGINE_LOG.removed"
	: >"$CURL_LOG"

	export XDG_CONFIG_HOME=$UNIT_TMP/config
	unset SECURE_PORT INSECURE_PORT DEV_PROXY_IMAGE
	# shellcheck source=start-proxy.sh
	. "$SCRIPT_UNDER_TEST"
	case "$CONFIG_DIR" in
	"$UNIT_TMP"/*) ;;
	*) fail "CONFIG_DIR is not in UNIT_TMP: $CONFIG_DIR" ;;
	esac
	mkdir -p "$UNIT_TMP/self"
	cp "$SCRIPT_UNDER_TEST" "$UNIT_TMP/self/start-proxy.sh"
	SCRIPT_PATH=$UNIT_TMP/self/start-proxy.sh
}

# Stops a test that would run "update" with a script that replaces "$0" (the
# test runner) instead of SCRIPT_PATH.
_require_script_path() {
	case "$(declare -f _update_script)" in
	*SCRIPT_PATH*) ;;
	*) fail "_update_script does not use SCRIPT_PATH: the test would replace $0" ;;
	esac
}

# Writes the executable stub $UNIT_TMP/bin/<name>; its sh code comes from stdin.
_stub() { # <name>
	{
		echo '#!/bin/sh'
		cat
	} >"$UNIT_TMP/bin/$1"
	chmod +x "$UNIT_TMP/bin/$1"
}

# Engine stub <name> (podman or docker). It logs the arguments of every call
# (one line) in $ENGINE_LOG. Its state comes from exported variables:
#   STUB_CONTAINER     empty: no container; else its state (running, exited);
#                      the container is gone after "rm"
#   STUB_LABEL         version label of the container (default 1.2.12)
#   STUB_ENV           environment of the container (lines NAME=value),
#                      the answer to "inspect" of .Config.Env
#   STUB_NETWORK       empty: no network
#   STUB_EXEC_OUTPUT   output of "exec"
#   STUB_EXEC_ERROR    error output (stderr) of "exec"
#   STUB_EXEC_STATUS   exit code of "exec"
#   STUB_STOP_OUTPUT   output of "stop"
#   STUB_STOP_ERROR    error output (stderr) of "stop"
#   STUB_STOP_STATUS   exit code of "stop"
# "inspect" of a missing object fails, like the real engine.
_stub_engine() { # <name>
	_stub "$1" <<'EOF'
echo "$*" >>"$ENGINE_LOG"
case "$1" in
inspect | container)
	if [ -z "${STUB_CONTAINER-}" ] || [ -e "$ENGINE_LOG.removed" ]; then
		echo "Error: no such container" >&2
		exit 125
	fi
	case "$*" in
	*State.Status*) echo "$STUB_CONTAINER" ;;
	*Labels.version*) echo "${STUB_LABEL:-1.2.12}" ;;
	*.Config.Env*) [ -z "${STUB_ENV-}" ] || echo "$STUB_ENV" ;;
	esac
	;;
network)
	if [ "$2" = inspect ] && [ -z "${STUB_NETWORK-}" ]; then
		echo "Error: no such network" >&2
		exit 125
	fi
	;;
exec)
	[ -z "${STUB_EXEC_ERROR-}" ] || echo "$STUB_EXEC_ERROR" >&2
	[ -z "${STUB_EXEC_OUTPUT-}" ] || echo "$STUB_EXEC_OUTPUT"
	exit "${STUB_EXEC_STATUS:-0}"
	;;
rm)
	: >"$ENGINE_LOG.removed"
	;;
stop)
	[ -z "${STUB_STOP_ERROR-}" ] || echo "$STUB_STOP_ERROR" >&2
	[ -z "${STUB_STOP_OUTPUT-}" ] || echo "$STUB_STOP_OUTPUT"
	exit "${STUB_STOP_STATUS:-0}"
	;;
run)
	echo 0123456789ab
	;;
esac
exit 0
EOF
}

# curl stub. It logs the arguments of every call (one line) in $CURL_LOG and
# writes its body to the file of "-o FILE", else to stdout:
#   STUB_TAGS          body for a Docker Hub URL (hub.docker.com)
#   STUB_BODY          body for every other URL (the master script)
#   STUB_CURL_STATUS   when set: exit with this code and write nothing
_stub_curl() {
	_stub curl <<'EOF'
echo "$*" >>"$CURL_LOG"
[ -z "${STUB_CURL_STATUS-}" ] || exit "$STUB_CURL_STATUS"
case "$*" in
*hub.docker.com*) body=${STUB_TAGS-} ;;
*) body=${STUB_BODY-} ;;
esac
out=
while [ $# -gt 0 ]; do
	[ "$1" != -o ] || out=$2
	shift
done
if [ -n "$out" ]; then
	printf '%s\n' "$body" >"$out"
else
	printf '%s\n' "$body"
fi
EOF
}

# Runs <command...> in a subshell with "set -e", as in the script. Sets $out
# (stdout and stderr) and $status (exit code).
_run() { # <command...>
	set +e
	(
		set -e
		"$@"
	) >"$UNIT_TMP/out" 2>&1
	status=$?
	set -e
	out=$(cat "$UNIT_TMP/out")
}

############################### Arguments #####################################

test_command_after_options() {
	_load
	_parse_args -s 8443 stop
	assert_eq 8443 "$SECURE_PORT" "secure port"
	# shellcheck disable=SC2153 # set by main
	assert_eq stop "$COMMAND" "command"
}

test_command_before_options() {
	_load
	_parse_args list -c x -n y
	assert_eq list "$COMMAND" "command"
	assert_eq x "$CONTAINER_NAME" "container"
	assert_eq y "$NETWORK_NAME" "network"
}

test_long_options_take_values() {
	_load
	_parse_args --network foo --container bar --secure 9443 --insecure 9080
	assert_eq foo "$NETWORK_NAME" "network"
	assert_eq bar "$CONTAINER_NAME" "container"
	assert_eq 9443 "$SECURE_PORT" "secure port"
	assert_eq 9080 "$INSECURE_PORT" "insecure port"
	assert_eq "" "$COMMAND" "no command"
}

test_long_option_equals() {
	_load
	_parse_args --secure=9443 --insecure=9080 --network=foo --container=bar uninstall
	assert_eq 9443 "$SECURE_PORT" "secure port"
	assert_eq 9080 "$INSECURE_PORT" "insecure port"
	assert_eq foo "$NETWORK_NAME" "network"
	assert_eq bar "$CONTAINER_NAME" "container"
	assert_eq uninstall "$COMMAND" "command"
}

test_short_option_attached_value() {
	_load
	_parse_args -s9443 -i9080 -nfoo -cbar
	assert_eq 9443 "$SECURE_PORT" "secure port"
	assert_eq 9080 "$INSECURE_PORT" "insecure port"
	assert_eq foo "$NETWORK_NAME" "network"
	assert_eq bar "$CONTAINER_NAME" "container"
}

test_no_arguments_keep_defaults() {
	local out status
	_load
	_parse_args
	assert_eq "" "$COMMAND" "no command"
	assert_eq "" "${SECURE_PORT-}" "secure port not set"
	assert_eq "" "${INSECURE_PORT-}" "insecure port not set"
	assert_eq proxy_network "$NETWORK_NAME" "network"
	assert_eq dev-proxy "$CONTAINER_NAME" "container"
}

test_unknown_option_fails() {
	local out status
	_load
	_run _parse_args --bogus
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "--bogus" "message names the option"
}

test_missing_value_fails() {
	local out status option
	_load
	for option in -s --secure -i -n -c --container; do
		_run _parse_args "$option"
		assert_eq 1 "$status" "exit code for $option without a value"
	done
	_run _parse_args --secure=
	assert_eq 1 "$status" "exit code for --secure="
	_run _parse_args -n ""
	assert_eq 1 "$status" "exit code for an empty network name"
}

# GNU getopt of old scripts accepted "--" (the end of the options).
test_double_dash_is_accepted() {
	local out status
	_load
	_run _parse_args --
	assert_eq 0 "$status" "exit code for a lone --; output: $out"
	_parse_args --
	assert_eq "" "$COMMAND" "no command"
	_parse_args -s 9443 -- stop
	assert_eq stop "$COMMAND" "command after --"
	assert_eq 9443 "$SECURE_PORT" "option before --"
	_parse_args list -- -c x
	assert_eq list "$COMMAND" "command before --"
	assert_eq x "$CONTAINER_NAME" "option after --"
}

test_two_commands_fail() {
	local out status
	_load
	_run _parse_args stop list
	assert_eq 1 "$status" "exit code"
	_run _parse_args stop -s 1 stop
	assert_eq 1 "$status" "exit code for a repeated command"
	_run _parse_args start list
	assert_eq 1 "$status" "exit code for start and a command"
	_run _parse_args foo stop
	assert_eq 1 "$status" "exit code for an unknown word and a command"
}

# "start" is a silent alias of "no command".
test_start_word_starts() {
	local out status log
	_load
	_parse_args start 2>"$UNIT_TMP/err"
	assert_eq start "$COMMAND" "command"
	assert_eq "" "$(cat "$UNIT_TMP/err")" "no warning"

	_stub_engine docker
	_check_socket() { :; }
	_check_for_updates() { :; }
	_run main start -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_not_contains "$out" "Unknown command" "no warning"
	log=$(cat "$ENGINE_LOG")
	assert_contains "$log" "run -d --name dp-unit-proxy --net dp_unit_net" "proxy started"
}

# Old scripts started the proxy for any unknown word (users' scripts may run
# "start-proxy.sh up"): keep that, with a warning.
test_unknown_word_warns_and_starts() {
	local out status log
	_load
	_parse_args restart -c x 2>"$UNIT_TMP/err" >"$UNIT_TMP/stdout"
	assert_eq start "$COMMAND" "command resolves to start"
	assert_eq x "$CONTAINER_NAME" "options after the word still count"
	assert_eq "Unknown command 'restart', starting the proxy (see --help)." "$(cat "$UNIT_TMP/err")" "warning on stderr"
	assert_eq "" "$(cat "$UNIT_TMP/stdout")" "nothing on stdout"

	_load
	_stub_engine docker
	_check_socket() { :; }
	_check_for_updates() { :; }
	_run main up -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$out" "Unknown command 'up', starting the proxy (see --help)." "warning"
	log=$(cat "$ENGINE_LOG")
	assert_contains "$log" "run -d --name dp-unit-proxy --net dp_unit_net" "proxy started"
}

# Colours only for a terminal: help in a pipe or a file is plain text.
test_usage_has_no_escape_codes() {
	local out
	_load
	out=$(_usage)
	assert_contains "$out" "Usage: " "usage text"
	assert_not_contains "$out" '\033' "no \\033 text"
	assert_not_contains "$out" $'\033' "no ESC byte"
	out=$("$BASH" "$SCRIPT_UNDER_TEST" -h)
	assert_contains "$out" "Usage: " "usage text of -h"
	assert_not_contains "$out" '\033' "no \\033 text from -h"
	assert_not_contains "$out" $'\033' "no ESC byte from -h"
}

test_version_flag() {
	local out status
	_load
	_run _parse_args -v
	assert_eq 0 "$status" "exit code"
	assert_eq "dev-proxy version $VERSION" "$out" "output of -v"
	_run _parse_args stop --version
	assert_eq "dev-proxy version $VERSION" "$out" "output of --version"
}

test_help_flag() {
	local out status
	_load
	_run _parse_args -h
	assert_eq 0 "$status" "exit code"
	assert_contains "$out" "Usage:" "usage text"
	assert_contains "$out" "  list                     List currently available vhost urls" "list line aligned"
	assert_contains "$out" "  stop                     Stop the container" "stop line"
}

############################### Runtime #######################################

test_docker_defaults() {
	_load
	_stub_engine docker
	_runtime_config
	assert_eq docker "$RUNNER" "runner"
	assert_eq /var/run/docker.sock "$SOCKET" "socket"
	assert_eq 80 "$INSECURE_PORT" "insecure port"
	assert_eq 443 "$SECURE_PORT" "secure port"
}

test_rootful_podman_defaults() {
	_load
	_stub_engine podman
	_stub_engine docker
	_is_podman_rootless() { return 1; }
	_runtime_config
	assert_eq podman "$RUNNER" "podman is preferred"
	assert_eq /run/podman/podman.sock "$SOCKET" "socket"
	assert_eq 80 "$INSECURE_PORT" "insecure port"
	assert_eq 443 "$SECURE_PORT" "secure port"
}

test_rootless_podman_defaults() {
	_load
	_stub_engine podman
	_is_podman_rootless() { return 0; }
	_runtime_config
	assert_eq podman "$RUNNER" "runner"
	assert_eq "/run/user/$USER_ID/podman/podman.sock" "$SOCKET" "socket"
	assert_eq 8080 "$INSECURE_PORT" "insecure port"
	assert_eq 8443 "$SECURE_PORT" "secure port"
}

test_options_win_over_defaults() {
	_load
	_stub_engine docker
	_parse_args -s 1443
	_runtime_config
	assert_eq 1443 "$SECURE_PORT" "secure port (docker)"
	assert_eq 80 "$INSECURE_PORT" "insecure port (docker)"

	_load
	_stub_engine podman
	_is_podman_rootless() { return 0; }
	_parse_args -i 1080
	_runtime_config
	assert_eq 8443 "$SECURE_PORT" "secure port (rootless podman)"
	assert_eq 1080 "$INSECURE_PORT" "insecure port (rootless podman)"
}

test_no_engine_fails() {
	local out status
	_load
	_run _runtime_config
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "Neither podman nor docker" "message"
}

test_check_socket_fails_without_socket() {
	local out status
	_load
	SOCKET=$UNIT_TMP/missing.sock
	_run _check_socket
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "Socket $UNIT_TMP/missing.sock not found" "message"
}

test_init_creates_certs_dir() {
	_load
	_stub_engine docker
	_check_socket() { :; }
	_init
	[ -d "$CONFIG_DIR/certs" ] || fail "no certs dir $CONFIG_DIR/certs"
}

############################### Run command ###################################

test_run_args_contract() {
	_load
	RUNNER=docker SOCKET=/var/run/docker.sock SECURE_PORT=443 INSECURE_PORT=80
	NETWORK_NAME=proxy_network CONTAINER_NAME=dev-proxy
	_compose_run_args
	assert_eq "run -d --name dev-proxy --net proxy_network --security-opt label=disable -p 80:80 -p 443:443 -e HTTP_PORT=80 -e HTTPS_PORT=443 -e AUTOCERT=shared -v /var/run/docker.sock:/tmp/docker.sock:ro -v $CONFIG_DIR/certs:/etc/nginx/certs:z dontfreakout/dev-proxy:latest" "${RUN_ARGS[*]}" "run command"
}

test_run_args_keep_spaces() {
	_load
	SOCKET=/var/run/docker.sock SECURE_PORT=443 INSECURE_PORT=80
	CONFIG_DIR="$UNIT_TMP/my config"
	_compose_run_args
	assert_eq 23 "${#RUN_ARGS[@]}" "number of arguments"
	assert_eq "$UNIT_TMP/my config/certs:/etc/nginx/certs:z" "${RUN_ARGS[21]}" "certs volume is one argument"
}

test_dev_image_override() {
	_load
	assert_eq dontfreakout/dev-proxy:latest "$(_image_name)" "default image"
	DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:dev
	assert_eq ghcr.io/dontfreakout/dev-proxy:dev "$(_image_name)" "image from DEV_PROXY_IMAGE"
	SOCKET=/var/run/docker.sock SECURE_PORT=443 INSECURE_PORT=80
	_compose_run_args
	assert_eq ghcr.io/dontfreakout/dev-proxy:dev "${RUN_ARGS[22]}" "run command uses the override"
}

test_exec_tty_flag_without_tty() {
	_load
	assert_eq "" "$(_exec_tty_flag)" "stdout is a pipe"
	assert_eq "" "$({ _exec_tty_flag 3; } 3>/dev/null)" "fd 3 is not a terminal"
}

############################### Commands ######################################

# Number of lines of $ENGINE_LOG that start with <text>.
_count_calls() { # <text>
	awk -v text="$1" 'index($0, text) == 1 { n++ } END { print n + 0 }' "$ENGINE_LOG"
}

# Number of the first line of $ENGINE_LOG that starts with <text>; 0 for none.
_first_call() { # <text>
	awk -v text="$1" 'index($0, text) == 1 { print NR; found = 1; exit } END { if (!found) print 0 }' "$ENGINE_LOG"
}

# C1: under "set -e", "VAR=$($RUNNER inspect <missing container>)" ended old
# scripts without a message on a first start. (The stub keeps no state, so
# the container is still missing when the update check runs after the start.)
test_first_start_survives_missing_container() {
	local out status log
	_load
	_stub_engine podman
	_stub_curl
	export STUB_BODY='VERSION=1.3.0-dev.1'
	export STUB_TAGS='{"count":2,"results":[{"name":"latest"},{"name":"1.2.12"}]}'
	_is_podman_rootless() { return 0; }
	_check_socket() { :; }
	_run main -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	log=$(cat "$ENGINE_LOG")
	assert_line "$log" "inspect --format={{.Config.Labels.version}} dp-unit-proxy" "image check reads the missing container"
	assert_line "$log" "pull dontfreakout/dev-proxy:latest" "first start pulls the image"
	assert_line "$log" "network create dp_unit_net" "network created"
	assert_line "$log" "run -d --name dp-unit-proxy --net dp_unit_net --security-opt label=disable -p 8080:8080 -p 8443:8443 -e HTTP_PORT=8080 -e HTTPS_PORT=8443 -e AUTOCERT=shared -v /run/user/$USER_ID/podman/podman.sock:/tmp/docker.sock:ro -v $CONFIG_DIR/certs:/etc/nginx/certs:z dontfreakout/dev-proxy:latest" "container started"
	[ -d "$CONFIG_DIR/certs" ] || fail "no certs dir $CONFIG_DIR/certs"
}

# Pulls happen only on a first start and on "update" (Task 9 review).
test_first_start_pulls_once_before_run() {
	local out status pull run
	_load
	_stub_engine docker
	_stub_curl
	_check_socket() { :; }
	_run main -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_eq 1 "$(_count_calls "pull ")" "one pull; calls: $(cat "$ENGINE_LOG")"
	pull=$(_first_call "pull dontfreakout/dev-proxy:latest")
	run=$(_first_call "run -d ")
	[ "$pull" -gt 0 ] && [ "$run" -gt "$pull" ] ||
		fail "pull (line $pull) must come before run (line $run): $(cat "$ENGINE_LOG")"
	echo "ok: pull before run"
}

test_commands_without_container_never_pull() {
	local out status command
	for command in stop list uninstall; do
		_load
		_stub_engine docker
		_stub_curl
		_stub ping <<'EOF'
exit 0
EOF
		export STUB_BODY='VERSION=9.0.0'
		export STUB_TAGS='{"count":2,"results":[{"name":"latest"},{"name":"9.0.0"}]}'
		_check_socket() { :; }
		_run main "$command" -c dp-unit-proxy -n dp_unit_net
		assert_eq 0 "$status" "exit code of $command; output: $out"
		assert_eq 0 "$(_count_calls "pull ")" "$command does not pull; calls: $(cat "$ENGINE_LOG")"
		assert_eq 0 "$(_count_calls "run ")" "$command does not start a container"
	done
}

# A newer image on Docker Hub gives a note, never a pull.
test_start_with_old_image_never_pulls() {
	local out status
	_load
	_stub_engine docker
	_stub_curl
	export STUB_CONTAINER=running STUB_NETWORK=1 STUB_LABEL=1.2.12
	export STUB_BODY='VERSION=1.0.0'
	export STUB_TAGS='{"count":3,"results":[{"name":"latest"},{"name":"1.3.0"},{"name":"1.2.12"}]}'
	_check_socket() { :; }
	_run main -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_line "$out" "A newer dev-proxy image (1.3.0) is available. Run '$0 update'." "image note"
	assert_eq 0 "$(_count_calls "pull ")" "no pull; calls: $(cat "$ENGINE_LOG")"
}

test_update_pulls_once_and_replaces_script() {
	local out status pull run
	_load
	_require_script_path
	_stub_engine docker
	_stub_curl
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.2.12\necho new script'
	_check_socket() { :; }
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_line "$out" "Script updated to version 1.2.12" "message"
	assert_eq "VERSION=1.2.12" "$(grep -m1 'VERSION=' "$SCRIPT_PATH")" "script replaced"
	[ -x "$SCRIPT_PATH" ] || fail "new script is not executable"
	assert_eq 1 "$(_count_calls "pull ")" "one pull; calls: $(cat "$ENGINE_LOG")"
	pull=$(_first_call "pull dontfreakout/dev-proxy:latest")
	run=$(_first_call "run -d ")
	[ "$pull" -gt 0 ] && [ "$run" -gt "$pull" ] ||
		fail "pull (line $pull) must come before run (line $run): $(cat "$ENGINE_LOG")"
	echo "ok: pull before run"
}

# "update" keeps the ports of the old container when no option or variable
# gives them. The new script of an old container needs no hand-over here:
# the master script has version 1.2.12.
_update_ports_setup() {
	_load
	_stub_engine "${1:-docker}"
	_stub_curl
	_check_socket() { :; }
	export STUB_CONTAINER=running STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.2.12'
}

test_update_keeps_container_ports() {
	local out status
	_update_ports_setup
	export STUB_ENV=$'HTTP_PORT=18080\nHTTPS_PORT=18443\nAUTOCERT=shared'
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$(cat "$ENGINE_LOG")" "-p 18080:18080 -p 18443:18443 -e HTTP_PORT=18080 -e HTTPS_PORT=18443" "ports of the old container"
}

test_update_keeps_raw_port_value() {
	local out status
	_update_ports_setup
	export STUB_ENV=$'HTTP_PORT=080\nHTTPS_PORT=443'
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$(cat "$ENGINE_LOG")" "-p 080:080" "raw value in -p"
	assert_contains "$(cat "$ENGINE_LOG")" "-e HTTP_PORT=080" "raw value in -e"
}

test_update_option_wins_over_container_port() {
	local out status
	_update_ports_setup
	export STUB_ENV=$'HTTP_PORT=18080\nHTTPS_PORT=18443'
	_run main update -c dp-unit-proxy -n dp_unit_net -s 9443
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$(cat "$ENGINE_LOG")" "-p 18080:18080 -p 9443:9443" "option for one port, container for the other"
}

test_update_env_port_counts_as_given() {
	local out status
	_update_ports_setup
	export STUB_ENV=$'HTTP_PORT=18080\nHTTPS_PORT=18443'
	export SECURE_PORT=7443
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$(cat "$ENGINE_LOG")" "-p 7443:7443" "the variable wins"
}

test_update_without_port_env_uses_defaults() {
	local out status
	_update_ports_setup
	export STUB_ENV=AUTOCERT=shared
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$(cat "$ENGINE_LOG")" "-p 80:80 -p 443:443" "default ports"
}

test_update_empty_port_env_uses_default() {
	local out status
	_update_ports_setup
	export STUB_ENV=$'HTTP_PORT=\nHTTPS_PORT='
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$(cat "$ENGINE_LOG")" "-p 80:80 -p 443:443" "default ports"
}

test_start_ignores_container_ports() {
	local out status
	_load
	_stub_engine docker
	_stub_curl
	_check_socket() { :; }
	_check_for_updates() { :; }
	export STUB_ENV=$'HTTP_PORT=18080\nHTTPS_PORT=18443'
	_run main start -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_not_contains "$(cat "$ENGINE_LOG")" ".Config.Env" "no read of the container environment"
	assert_contains "$(cat "$ENGINE_LOG")" "-p 80:80 -p 443:443" "default ports"
}

# A failed download keeps the old script, and the image update goes on.
test_update_keeps_script_on_bad_download() {
	local out status before
	_load
	_require_script_path
	_stub_engine docker
	_stub_curl
	export STUB_BODY='<html><body>Not Found</body></html>'
	_check_socket() { :; }
	before=$(cat "$SCRIPT_PATH")
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$out" "Could not update the script" "error message"
	assert_eq "$before" "$(cat "$SCRIPT_PATH")" "old script kept"
	assert_eq 1 "$(_count_calls "run -d ")" "proxy started"
}

# Read from stdin ("curl ... | bash -s update"), $0 is "bash": no file to replace.
test_update_script_needs_a_file() {
	local out status
	_load
	_require_script_path
	_stub_curl
	export STUB_BODY=$'VERSION=9.1.0\necho new script'
	SCRIPT_PATH=$UNIT_TMP/self/bash
	_run _update_script
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$out" "Could not update the script" "error message"
	[ ! -e "$SCRIPT_PATH" ] || fail "a file was created"
}

############################### Hand-over #####################################

# A new script that records its --prepare-update calls in $UNIT_TMP/prepare
# (all its arguments) and exits with <status> there. Its body uses shell builtins only.
_handover_body() { # <version> [prepare status]
	# shellcheck disable=SC2016 # the body expands $1 when it runs
	printf '#!/usr/bin/env bash\nVERSION=%s\nif [ "${1-}" = --prepare-update ]; then\n\techo "$*" >>"%s/prepare"\n\texit %s\nfi\n' \
		"$1" "$UNIT_TMP" "${2:-0}"
}

# Common setup of the hand-over tests. _handover records and returns.
_handover_setup() { # <version> [prepare status]
	_load
	_require_script_path
	_stub_engine docker
	_stub_curl
	: >"$UNIT_TMP/prepare"
	STUB_BODY=$(_handover_body "$@")
	export STUB_BODY
	_check_socket() { :; }
	_handover() { echo "DEV_PROXY_HANDOVER=1 ${MAIN_ARGS[*]+"${MAIN_ARGS[*]}"}" >"$UNIT_TMP/handover"; }
}

test_prepare_update_option_exits_zero() {
	local out status
	_load
	_stub_engine docker
	_run main --prepare-update
	assert_eq 0 "$status" "exit code; output: $out"
	assert_eq "" "$out" "no output"
	assert_eq "" "$(cat "$ENGINE_LOG")" "no engine call"
	# The original arguments follow it: they never cause a usage error.
	_run main --prepare-update update -c x
	assert_eq 0 "$status" "exit code with arguments; output: $out"
	assert_eq "" "$out" "no output with arguments"
	assert_eq "" "$(cat "$ENGINE_LOG")" "no engine call with arguments"
}

test_prepare_update_not_in_usage() {
	_load
	assert_not_contains "$(_usage)" "prepare-update" "usage"
}

test_is_newer_version() {
	_load
	_is_newer_version 1.3.0 1.3.0-dev.2 || fail "1.3.0 is newer than 1.3.0-dev.2"
	_is_newer_version 1.3.1 1.3.0 || fail "1.3.1 is newer than 1.3.0"
	! _is_newer_version 1.3.0 1.3.0 || fail "1.3.0 is not newer than 1.3.0"
	! _is_newer_version 1.2.12 1.3.0-dev.2 || fail "1.2.12 is not newer than 1.3.0-dev.2"
	_is_newer_version 1.4.0 1.3.0-dev.2 || fail "1.4.0 is newer than 1.3.0-dev.2"
}

test_update_hands_over_to_newer_version() {
	local out status log
	_handover_setup 9.1.0
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_eq "VERSION=9.1.0" "$(grep -m1 'VERSION=' "$SCRIPT_PATH")" "script replaced"
	assert_eq 1 "$(awk 'END { print NR }' "$UNIT_TMP/prepare")" "one prepare call"
	assert_eq "--prepare-update update -c dp-unit-proxy -n dp_unit_net" "$(cat "$UNIT_TMP/prepare")" "prepare call with the original arguments"
	assert_eq "DEV_PROXY_HANDOVER=1 update -c dp-unit-proxy -n dp_unit_net" "$(cat "$UNIT_TMP/handover")" "hand-over"
	assert_line "$out" "Script updated to version 9.1.0" "message"
	# Whole engine calls: "inspect" calls may be there, nothing that changes.
	for log in "stop " "rm " "network rm " "pull " "run "; do
		assert_eq 0 "$(_count_calls "$log")" "no '${log% }' call; calls: $(cat "$ENGINE_LOG")"
	done
}

test_update_handover_keeps_argument_forms() {
	local out status
	_handover_setup 9.1.0
	_run main --secure=8443 -c dp-unit-proxy update -n dp_unit_net -i8080
	assert_eq 0 "$status" "exit code; output: $out"
	assert_eq "DEV_PROXY_HANDOVER=1 --secure=8443 -c dp-unit-proxy update -n dp_unit_net -i8080" "$(cat "$UNIT_TMP/handover")" "arguments"
}

# The real exec replaces only the _run subshell. The body uses builtins only
# (the PATH holds no other tools).
test_update_handover_real_exec() {
	local out status
	_load
	_require_script_path
	_stub_engine docker
	_stub_curl
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=9.1.0\n[ "${1-}" = --prepare-update ] && exit 0\necho "new: $DEV_PROXY_HANDOVER $*"'
	_check_socket() { :; }
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_line "$out" "new: 1 update -c dp-unit-proxy -n dp_unit_net" "new script ran"
}

test_update_failed_prepare_keeps_script() {
	local out status before
	_handover_setup 9.1.0 1
	before=$(cat "$SCRIPT_PATH")
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_eq "$before" "$(cat "$SCRIPT_PATH")" "old script kept"
	assert_eq "start-proxy.sh" "$(_files_in "$UNIT_TMP/self")" "no temporary file"
	assert_contains "$out" "Could not prepare version 9.1.0: kept version $VERSION." "message"
	[ ! -e "$UNIT_TMP/handover" ] || fail "handed over"
	assert_eq 1 "$(_count_calls "pull ")" "one pull; calls: $(cat "$ENGINE_LOG")"
	assert_eq 1 "$(_count_calls "run -d ")" "proxy started"
}

# No INT/TERM trap stays after the prepare call (success or failure).
test_update_leaves_no_signal_trap() {
	local out status
	_handover_setup 9.1.0
	_check() { _update_script; trap -p INT TERM; }
	_run _check
	assert_eq 0 "$status" "exit code; output: $out"
	assert_not_contains "$out" "trap --" "trap after a prepare that succeeds"
	_handover_setup 9.1.0 1
	_run _check
	assert_not_contains "$out" "trap --" "trap after a prepare that fails"
}

# Ctrl-C during the prepare call removes the temporary file and ends the run.
test_update_interrupt_during_prepare_cleans_up() {
	local out status
	_handover_setup 9.1.0
	# shellcheck disable=SC2016 # the body expands $PPID when it runs
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=9.1.0\nif [ "${1-}" = --prepare-update ]; then\n\tkill -INT $PPID\n\texit 0\nfi'
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 130 "$status" "exit code; output: $out"
	assert_eq "start-proxy.sh" "$(_files_in "$UNIT_TMP/self")" "no temporary file"
	assert_eq 0 "$(_count_calls "run -d ")" "proxy not started"
	[ ! -e "$UNIT_TMP/handover" ] || fail "handed over"
}

test_update_older_version_no_handover() {
	local out status
	_handover_setup 1.2.12
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_eq "VERSION=1.2.12" "$(grep -m1 'VERSION=' "$SCRIPT_PATH")" "script replaced"
	assert_eq 0 "$(awk 'END { print NR }' "$UNIT_TMP/prepare")" "no prepare call"
	[ ! -e "$UNIT_TMP/handover" ] || fail "handed over"
	assert_eq 1 "$(_count_calls "pull ")" "one pull; calls: $(cat "$ENGINE_LOG")"
	assert_eq 1 "$(_count_calls "run -d ")" "proxy started"
}

test_update_with_handover_env_skips_download() {
	local out status
	_handover_setup 9.1.0
	export DEV_PROXY_HANDOVER=1
	_run main update -c dp-unit-proxy -n dp_unit_net
	unset DEV_PROXY_HANDOVER
	assert_eq 0 "$status" "exit code; output: $out"
	assert_not_contains "$(cat "$CURL_LOG")" "$SCRIPT_URL" "master not asked"
	assert_eq 1 "$(_count_calls "pull ")" "one pull; calls: $(cat "$ENGINE_LOG")"
	assert_eq 1 "$(_count_calls "run -d ")" "proxy started"
}

test_update_from_stdin_no_handover() {
	local out status
	_handover_setup 9.1.0
	SCRIPT_PATH=$UNIT_TMP/self/bash
	_run main update -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$out" "Could not update the script" "message"
	assert_not_contains "$(cat "$CURL_LOG")" "$SCRIPT_URL" "master not asked"
	[ ! -e "$UNIT_TMP/handover" ] || fail "handed over"
	assert_eq 1 "$(_count_calls "run -d ")" "proxy started"
}

test_update_unwritable_dir_no_handover() {
	local out status T=$UNIT_TMP/ro
	_handover_setup 9.1.0
	mkdir "$T"
	cp "$SCRIPT_PATH" "$T/start-proxy.sh"
	SCRIPT_PATH=$T/start-proxy.sh
	chmod 555 "$T"
	_run main update -c dp-unit-proxy -n dp_unit_net
	chmod 755 "$T"
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$out" "Cannot write to the directory $T." "message"
	assert_contains "$out" "Could not update the script: kept version" "message"
	[ ! -e "$UNIT_TMP/handover" ] || fail "handed over"
	assert_eq 1 "$(_count_calls "run -d ")" "proxy started"
}

test_start_starts_stopped_container() {
	local out status log
	_load
	_stub_engine docker
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy NETWORK_NAME=dp_unit_net
	export STUB_CONTAINER=exited STUB_NETWORK=1
	_run _start
	assert_eq 0 "$status" "exit code; output: $out"
	log=$(cat "$ENGINE_LOG")
	assert_line "$log" "start dp-unit-proxy" "container started"
	assert_not_contains "$log" "network create" "network exists"
	assert_not_contains "$log" "run " "no new container"
}

test_uninstall_does_not_create_network() {
	local out status log
	_load
	_stub_engine docker
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy NETWORK_NAME=dp_unit_net
	_run _uninstall
	assert_eq 0 "$status" "exit code; output: $out"
	log=$(cat "$ENGINE_LOG")
	assert_line "$log" "network inspect dp_unit_net" "network checked"
	assert_not_contains "$log" "network create" "network not created"
	assert_not_contains "$log" "network rm" "no network to remove"
}

test_uninstall_removes_container_and_network() {
	local out status log
	_load
	_stub_engine docker
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy NETWORK_NAME=dp_unit_net
	export STUB_CONTAINER=running STUB_NETWORK=1
	_run _uninstall
	assert_eq 0 "$status" "exit code; output: $out"
	log=$(cat "$ENGINE_LOG")
	assert_line "$log" "stop dp-unit-proxy" "container stopped"
	assert_line "$log" "rm -f dp-unit-proxy" "container removed"
	assert_line "$log" "network rm dp_unit_net" "network removed"
}

# A failed stop shows the error of the engine and ends with its exit code.
test_stop_failure_prints_engine_error() {
	local out status
	_load
	_stub_engine docker
	_check_socket() { :; }
	export STUB_CONTAINER=running STUB_STOP_STATUS=125 STUB_STOP_ERROR="Error: stop dp-unit-proxy: permission denied"
	_run main stop -c dp-unit-proxy -n dp_unit_net
	assert_eq 125 "$status" "exit code of the engine; output: $out"
	assert_line "$out" "Error: stop dp-unit-proxy: permission denied" "error of the engine"
	assert_line "$out" "Could not stop the container dp-unit-proxy." "message"
}

# "uninstall" does not remove a container that it could not stop.
test_uninstall_stops_at_failed_stop() {
	local out status
	_load
	_stub_engine docker
	_check_socket() { :; }
	export STUB_CONTAINER=running STUB_NETWORK=1 STUB_STOP_STATUS=125 STUB_STOP_ERROR="Error: timeout"
	_run main uninstall -c dp-unit-proxy -n dp_unit_net
	assert_eq 125 "$status" "exit code of the engine; output: $out"
	assert_line "$out" "Error: timeout" "error of the engine"
	assert_eq 0 "$(_count_calls "rm ")" "container not removed; calls: $(cat "$ENGINE_LOG")"
}

# A successful stop keeps the output of the engine and hides its warnings.
test_stop_success_hides_engine_warnings() {
	local out status
	_load
	_stub_engine docker
	_check_socket() { :; }
	export STUB_CONTAINER=running STUB_STOP_OUTPUT=dp-unit-proxy STUB_STOP_ERROR="WARN[0010] StopSignal SIGTERM failed to stop the container in 10 seconds"
	_run main stop -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_line "$out" "Stopping container dp-unit-proxy" "message"
	assert_line "$out" "dp-unit-proxy" "output of the engine"
	assert_not_contains "$out" "WARN" "no warning of the engine"
}

# The image's show-vhosts.sh exits non-zero when there are no vhosts.
test_list_without_vhosts() {
	local out status
	_load
	_stub_engine docker
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy INSECURE_PORT=80 SECURE_PORT=443
	export STUB_CONTAINER=running STUB_EXEC_STATUS=1 STUB_EXEC_OUTPUT="No vhosts found"
	_run _show_vhosts
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$out" "No vhosts found" "output of the image"
	assert_contains "$out" "You can see the list of vhosts at http://localhost:80 or https://localhost:443" "final line"
	assert_line "$(cat "$ENGINE_LOG")" "exec dp-unit-proxy /bin/bash -c /app/show-vhosts.sh" "exec without -t"
}

# In a terminal, "list" runs exec with -t. Needs a pseudo-terminal: script(1)
# from util-linux or Python's pty module; else the test is skipped.
test_list_in_terminal_uses_tty() {
	local script_tool python_tool
	script_tool=$(type -P script) || script_tool=
	python_tool=$(type -P python3) || python_tool=
	_load
	_stub_engine docker
	export STUB_CONTAINER=running
	cat >"$UNIT_TMP/driver.sh" <<EOF
set -e
PATH="$UNIT_TMP/bin"
. "$SCRIPT_UNDER_TEST"
RUNNER=docker CONTAINER_NAME=dp-unit-proxy INSECURE_PORT=80 SECURE_PORT=443
_show_vhosts
EOF
	if [ -n "$script_tool" ] && "$script_tool" --version 2>&1 | grep -q util-linux; then
		SHELL=$BASH "$script_tool" -qec "$BASH $UNIT_TMP/driver.sh" /dev/null </dev/null >/dev/null
	elif [ -n "$python_tool" ]; then
		"$python_tool" -c 'import os, pty, sys; sys.exit(os.waitstatus_to_exitcode(pty.spawn(sys.argv[1:])))' \
			"$BASH" "$UNIT_TMP/driver.sh" </dev/null >/dev/null
	else
		echo "SKIP: no util-linux script and no python3"
		return 0
	fi
	assert_line "$(cat "$ENGINE_LOG")" "exec -t dp-unit-proxy /bin/bash -c /app/show-vhosts.sh" "exec with -t"
}

############################### Update checks #################################

# Names of all files in <dir>, hidden ones too.
_files_in() { # <dir>
	(
		cd "$1" || exit 1
		shopt -s nullglob dotglob
		echo *
	)
}

test_newest_stable_ignores_prereleases() {
	_load
	assert_eq 1.3.0 "$(printf '%s' '{"results":[{"name":"latest"},{"name":"dev"},{"name":"1.3.0-dev.2"},{"name":"1.2.12"},{"name":"1.3.0"}]}' | _newest_stable_tag)" "newest stable tag"
}

test_newest_stable_without_release() {
	_load
	assert_eq 1.2.12 "$(printf '%s' '{"results":[{"name":"1.3.0-dev.2"},{"name":"1.2.12"},{"name":"1.2.9"}]}' | _newest_stable_tag)" "newest stable tag"
}

test_newest_stable_edge_cases() {
	local out status
	_load
	assert_eq 1.10.0 "$(printf '%s' '{"results":[{"name": "1.9.9"},{"name": "1.10.0"},{"name":"1.2"},{"name":"1.2.3.4"},{"name":"v1.11.0"}]}' | _newest_stable_tag)" "numeric order, spaces after the colon, X.Y.Z only"
	_run _newest_stable_tag <<<'{"results":[{"name":"latest"},{"name":"1.4.0-dev.1"}]}'
	assert_eq 0 "$status" "exit code without a stable tag"
	assert_eq "" "$out" "no stable tag"
	_run _newest_stable_tag </dev/null
	assert_eq 0 "$status" "exit code for empty input"
	assert_eq "" "$out" "empty input"
}

# The download path of "update": _download_temp, then _install_downloaded (it
# renames the temporary file over SCRIPT_PATH). Sets SCRIPT_PATH to <dest>.
_download_to() { # <url> <dest>
	SCRIPT_PATH=$2
	_download_temp "$1" "$2" || return 1
	_install_downloaded "$(_script_version "$TMP_SCRIPT")" >/dev/null
}

test_download_rejects_html() {
	local out status
	_load
	_stub_curl
	export STUB_BODY='<html>'
	_run _download_to u "$UNIT_TMP/dest"
	assert_ne 0 "$status" "exit code; output: $out"
	[ ! -e "$UNIT_TMP/dest" ] || fail "dest written"
	echo "ok: dest not written"
}

test_download_rejects_dev_version() {
	local out status
	_load
	_stub_curl
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.4.0-dev.1\necho ok'
	_run _download_to u "$UNIT_TMP/dest"
	assert_ne 0 "$status" "exit code; output: $out"
	[ ! -e "$UNIT_TMP/dest" ] || fail "dest written"
	echo "ok: dest not written"
}

test_download_rejects_syntax_error() {
	local out status
	_load
	_stub_curl
	export STUB_BODY=$'VERSION=1.4.0\nif then'
	_run _download_to u "$UNIT_TMP/dest"
	assert_ne 0 "$status" "exit code; output: $out"
	[ ! -e "$UNIT_TMP/dest" ] || fail "dest written"
	echo "ok: dest not written"
}

# The first VERSION= line is the version (old copies read it with grep -m 1).
test_download_rejects_missing_or_late_version() {
	local out status
	_load
	_stub_curl
	export STUB_BODY=$'#!/usr/bin/env bash\necho ok'
	_run _download_to u "$UNIT_TMP/dest"
	assert_ne 0 "$status" "exit code without VERSION=; output: $out"
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.4.0-dev.1\nVERSION=1.4.0'
	_run _download_to u "$UNIT_TMP/dest"
	assert_ne 0 "$status" "exit code for a pre-release in the first VERSION= line; output: $out"
	[ ! -e "$UNIT_TMP/dest" ] || fail "dest written"
	echo "ok: dest not written"
}

test_download_accepts_valid() {
	local out status T=$UNIT_TMP/t
	_load
	_stub_curl
	mkdir "$T"
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.4.0\necho ok'
	_run _download_to u "$T/dest"
	assert_eq 0 "$status" "exit code; output: $out"
	grep -q 'VERSION=1.4.0' "$T/dest" || fail "content"
	[ -x "$T/dest" ] || fail "dest is not executable"
	assert_line "$(cat "$CURL_LOG")" "-fsS --max-time 10 -o $(awk '{ print $5 }' "$CURL_LOG") u" "curl arguments"
	assert_eq dest "$(_files_in "$T")" "no temporary file left"
}

# The temporary file is next to <dest> (same file system, so mv is a rename).
test_download_temp_file_is_next_to_dest() {
	local out status T=$UNIT_TMP/t tmp
	_load
	_stub_curl
	mkdir "$T"
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.4.0\necho ok'
	_run _download_to u "$T/dest"
	assert_eq 0 "$status" "exit code; output: $out"
	tmp=$(awk '{ print $5 }' "$CURL_LOG")
	case "$tmp" in
	"$T"/.start-proxy.*) echo "ok: temporary file $tmp" ;;
	*) fail "temporary file is not next to dest: $tmp" ;;
	esac
}

# A directory that the user cannot write to: one clear line, no raw mktemp error.
test_download_unwritable_dir_prints_one_line() {
	local out status T=$UNIT_TMP/ro
	_load
	_stub_curl
	mkdir "$T"
	echo old >"$T/dest"
	chmod 555 "$T"
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.4.0\necho ok'
	_run _download_to u "$T/dest"
	chmod 755 "$T"
	assert_eq 1 "$status" "exit code; output: $out"
	assert_eq "Cannot write to the directory $T." "$out" "message"
	assert_eq old "$(cat "$T/dest")" "old file kept"
	assert_eq "" "$(cat "$CURL_LOG")" "no download"
}

test_download_curl_failure() {
	local out status
	_load
	_stub_curl
	export STUB_CURL_STATUS=22
	_run _download_to u "$UNIT_TMP/dest"
	assert_ne 0 "$status" "exit code; output: $out"
	[ ! -e "$UNIT_TMP/dest" ] || fail "dest written"
	echo "ok: dest not written"
}

test_download_failure_keeps_existing_file() {
	local out status
	_load
	_stub_curl
	mkdir "$UNIT_TMP/dir"
	echo old >"$UNIT_TMP/dir/start-proxy.sh"
	export STUB_BODY='<html>'
	_run _download_to u "$UNIT_TMP/dir/start-proxy.sh"
	assert_ne 0 "$status" "exit code; output: $out"
	assert_eq old "$(cat "$UNIT_TMP/dir/start-proxy.sh")" "old file kept"
	assert_eq start-proxy.sh "$(_files_in "$UNIT_TMP/dir")" "no temporary file left"
}

# A failed rename removes the temporary file and keeps the old script.
test_install_downloaded_failure_keeps_old_file() {
	local out status T=$UNIT_TMP/t
	_load
	_stub_curl
	mkdir "$T"
	echo old >"$T/start-proxy.sh"
	SCRIPT_PATH=$T/start-proxy.sh
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.4.0\necho ok'
	_download_temp u "$SCRIPT_PATH"
	[ -f "$TMP_SCRIPT" ] || fail "no temporary file"
	# The tool is a link to the host tool: remove it before the stub.
	rm -f "$UNIT_TMP/bin/mv"
	_stub mv <<<'exit 1'
	_run _install_downloaded 1.4.0
	assert_eq 1 "$status" "exit code; output: $out"
	assert_contains "$out" "Could not update the script: kept version $VERSION." "message"
	assert_eq old "$(cat "$T/start-proxy.sh")" "old file kept"
	assert_eq start-proxy.sh "$(_files_in "$T")" "temporary file removed"
}

test_script_check_reports_newer_master() {
	local out status
	_load
	_stub_curl
	VERSION=1.3.0
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.3.1'
	_run _check_script_version
	assert_eq 0 "$status" "exit code"
	assert_eq "Script is out of date. Run '$0 update' to update." "$out" "message"
	assert_line "$(cat "$CURL_LOG")" "-fs --connect-timeout 1 --max-time 3 $SCRIPT_URL" "curl arguments (1 s to connect, 3 s limit)"
}

# A pre-release script is older than the stable script with the same number.
test_script_check_dev_version_is_older_than_same_stable() {
	local out status
	_load
	_stub_curl
	VERSION=1.3.0-dev.1
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.3.0'
	_run _check_script_version
	assert_eq 0 "$status" "exit code"
	assert_eq "Script is out of date. Run '$0 update' to update." "$out" "message"
}

test_tags_url_asks_for_100_tags() {
	_load
	case "$CONTAINER_TAGS_URL" in
	*\?page_size=100) ;;
	*) fail "CONTAINER_TAGS_URL has no page_size=100: $CONTAINER_TAGS_URL" ;;
	esac
}

# A pre-release (tester) script is not older than the stable script on master.
test_script_check_dev_version_is_not_out_of_date() {
	local out status
	_load
	_stub_curl
	VERSION=1.3.0-dev.1
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.2.9'
	_run _check_script_version
	assert_eq 0 "$status" "exit code"
	assert_eq "" "$out" "no message"
	VERSION=1.3.0
	export STUB_BODY=$'#!/usr/bin/env bash\nVERSION=1.3.0'
	_run _check_script_version
	assert_eq "" "$out" "no message for the same version"
}

test_script_check_silent_on_failure() {
	local out status
	_load
	_stub_curl
	VERSION=1.3.0
	export STUB_CURL_STATUS=7
	_run _check_script_version
	assert_eq 1 "$status" "exit code when curl fails (offline)"
	assert_eq "" "$out" "no message when curl fails"
	unset STUB_CURL_STATUS
	export STUB_BODY='<html>VERSION=</html>'
	_run _check_script_version
	assert_eq 0 "$status" "exit code for a page without a version"
	assert_eq "" "$out" "no message for a page without a version"
	rm "$UNIT_TMP/bin/curl"
	_run _check_script_version
	assert_eq 1 "$status" "exit code without curl"
	assert_eq "" "$out" "no message without curl"
}

test_image_check_reports_newer_stable() {
	local out status
	_load
	_stub_engine docker
	_stub_curl
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy
	export STUB_CONTAINER=running STUB_LABEL=1.2.12
	export STUB_TAGS='{"count":4,"results":[{"name":"latest"},{"name":"1.4.0-dev.1"},{"name":"1.3.0"},{"name":"1.2.12"}]}'
	_run _check_image_version
	assert_eq 0 "$status" "exit code"
	assert_eq "A newer dev-proxy image (1.3.0) is available. Run '$0 update'." "$out" "message"
	assert_line "$(cat "$CURL_LOG")" "-fs --connect-timeout 1 --max-time 2 $CONTAINER_TAGS_URL" "curl arguments (1 s to connect, 2 s limit)"
	assert_eq 0 "$(_count_calls "pull ")" "no pull"
}

test_image_check_silent_when_current_or_offline() {
	local out status
	_load
	_stub_engine docker
	_stub_curl
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy
	export STUB_CONTAINER=running STUB_LABEL=1.3.0
	export STUB_TAGS='{"count":2,"results":[{"name":"latest"},{"name":"1.3.0"}]}'
	_run _check_image_version
	assert_eq "" "$out" "no message for the newest image"
	export STUB_LABEL=1.3.0-dev.1
	export STUB_TAGS='{"count":2,"results":[{"name":"latest"},{"name":"1.2.12"}]}'
	_run _check_image_version
	assert_eq "" "$out" "no message for a pre-release image newer than the stable one"
	export STUB_CURL_STATUS=7
	_run _check_image_version
	assert_eq 0 "$status" "exit code offline"
	assert_eq "" "$out" "no message offline"
	unset STUB_CONTAINER STUB_CURL_STATUS
	_run _check_image_version
	assert_eq 0 "$status" "exit code without a container"
	assert_eq "" "$out" "no message without a container"
}

# Testers who run a DEV_PROXY_IMAGE do not get notes about the stable image.
test_image_check_skipped_for_dev_image() {
	local out status
	_load
	_stub_engine docker
	_stub_curl
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy
	export STUB_CONTAINER=running STUB_LABEL=1.2.12
	export STUB_TAGS='{"count":2,"results":[{"name":"latest"},{"name":"9.0.0"}]}'
	# shellcheck disable=SC2034 # read by the script under test
	DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:dev
	_run _check_image_version
	assert_eq 0 "$status" "exit code"
	assert_eq "" "$out" "no message"
	assert_not_contains "$(cat "$CURL_LOG")" "hub.docker.com" "Docker Hub not asked"
}

test_update_check_needs_no_ping() {
	local out status
	_load
	_stub_engine docker
	_stub_curl
	_stub ping <<'EOF'
echo "ping $*" >>"$ENGINE_LOG"
exit 1
EOF
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy VERSION=1.3.0
	export STUB_CONTAINER=running STUB_LABEL=1.2.12
	export STUB_BODY='VERSION=1.3.1'
	export STUB_TAGS='{"count":2,"results":[{"name":"latest"},{"name":"1.3.0"}]}'
	_run _check_for_updates
	assert_eq 0 "$status" "exit code; output: $out"
	assert_line "$out" "Script is out of date. Run '$0 update' to update." "script note"
	assert_line "$out" "A newer dev-proxy image (1.3.0) is available. Run '$0 update'." "image note"
	assert_eq 0 "$(_count_calls "ping")" "no ping"
}

# Offline the script request fails, and the Docker Hub request is skipped:
# an offline start or "list" waits for one connection time limit (1 s) only.
test_update_check_offline_skips_image_request() {
	local out status
	_load
	_stub_engine docker
	_stub_curl
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy VERSION=1.3.0
	export STUB_CONTAINER=running STUB_LABEL=1.2.12 STUB_CURL_STATUS=28
	_run _check_for_updates
	assert_eq 0 "$status" "exit code; output: $out"
	assert_eq "" "$out" "no message offline"
	assert_eq 1 "$(awk 'END { print NR }' "$CURL_LOG")" "one request; requests: $(cat "$CURL_LOG")"
	assert_line "$(cat "$CURL_LOG")" "-fs --connect-timeout 1 --max-time 3 $SCRIPT_URL" "the script request"
	assert_not_contains "$(cat "$CURL_LOG")" "hub.docker.com" "Docker Hub not asked"
}

############################### Root CA #######################################

test_root_ca_warning_own_root() {
	local out status
	_load
	_stub_engine docker
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy
	export STUB_EXEC_OUTPUT="status=expiring owner=dev-proxy not_after=Dec  9 12:00:00 2026 GMT"
	_run _warn_root_ca
	assert_eq 0 "$status" "exit code"
	assert_contains "$out" "WARNING: the dev-proxy root CA $CONFIG_DIR/certs/RootCa.crt expires on Dec  9 12:00:00 2026 GMT." "warning"
	assert_contains "$out" "stop the proxy" "renewal steps"
	assert_contains "$out" "delete RootCa.* in $CONFIG_DIR/certs" "renewal steps: files"
	assert_contains "$out" "import the new RootCa.crt" "renewal steps: import"
	assert_line "$(cat "$ENGINE_LOG")" "exec dp-unit-proxy /app/check-root-ca.sh" "check runs in the container"
}

test_root_ca_warning_external_root() {
	local out status
	_load
	_stub_engine docker
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy
	export STUB_EXEC_OUTPUT="status=expired owner=external not_after=Jan  1 00:00:00 2026 GMT"
	_run _warn_root_ca
	assert_eq 0 "$status" "exit code"
	assert_contains "$out" "WARNING: the root CA $CONFIG_DIR/certs/RootCa.crt has expired on Jan  1 00:00:00 2026 GMT." "warning"
	assert_contains "$out" "managed outside dev-proxy" "managed elsewhere"
	assert_not_contains "$out" "dev-proxy root CA" "no renewal steps"
}

# A root renamed with ROOTCA in the container: the warning names its files.
test_root_ca_warning_uses_root_name() {
	local out status
	_load
	_stub_engine docker
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy
	export STUB_EXEC_OUTPUT="status=expiring owner=dev-proxy name=MyCa not_after=Dec  9 12:00:00 2026 GMT"
	_run _warn_root_ca
	assert_eq 0 "$status" "exit code"
	assert_contains "$out" "WARNING: the dev-proxy root CA $CONFIG_DIR/certs/MyCa.crt expires on Dec  9 12:00:00 2026 GMT." "warning names the renamed root"
	assert_contains "$out" "delete MyCa.* in $CONFIG_DIR/certs" "renewal steps: renamed files"
	assert_contains "$out" "import the new MyCa.crt" "renewal steps: renamed import"
	assert_not_contains "$out" "RootCa" "no default name"

	export STUB_EXEC_OUTPUT="status=expired owner=external name=MyCa not_after=Jan  1 00:00:00 2026 GMT"
	_run _warn_root_ca
	assert_contains "$out" "WARNING: the root CA $CONFIG_DIR/certs/MyCa.crt has expired on Jan  1 00:00:00 2026 GMT." "external warning names the renamed root"
}

# Images 1.2.x have no check script: no output at all.
test_root_ca_silent_when_ok_or_old_image() {
	local out status
	_load
	_stub_engine docker
	RUNNER=docker CONTAINER_NAME=dp-unit-proxy
	export STUB_EXEC_OUTPUT="status=ok owner=dev-proxy not_after=Dec  1 00:00:00 2036 GMT"
	_run _warn_root_ca
	assert_eq 0 "$status" "exit code for an ok root"
	assert_eq "" "$out" "no output for an ok root"
	export STUB_EXEC_OUTPUT="status=missing owner=external not_after=unknown"
	_run _warn_root_ca
	assert_eq "" "$out" "no output for a missing root"
	export STUB_EXEC_OUTPUT='' STUB_EXEC_STATUS=127
	# shellcheck disable=SC2016 # the engine's message, literally
	export STUB_EXEC_ERROR='Error: crun: executable file `/app/check-root-ca.sh` not found in $PATH'
	_run _warn_root_ca
	assert_eq 0 "$status" "exit code for an old image"
	assert_eq "" "$out" "no output for an old image"
}

test_start_warns_about_root_ca() {
	local out status
	_load
	_stub_engine docker
	_check_socket() { :; }
	_check_for_updates() { :; }
	export STUB_CONTAINER=running STUB_NETWORK=1
	export STUB_EXEC_OUTPUT="status=expiring owner=dev-proxy not_after=Dec  9 12:00:00 2026 GMT"
	_run main -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	assert_contains "$out" "WARNING: the dev-proxy root CA" "warning at start"
}

############################### Script file ###################################

test_first_version_line_is_canonical() {
	_load
	assert_eq "VERSION=$VERSION" "$(grep -m1 'VERSION=' "$SCRIPT_UNDER_TEST")" "first VERSION= line"
}

# "sh start-proxy.sh" on macOS is bash 3.2 in POSIX mode: it rejects
# constructs such as "< <(...)". (Bash 5.1 and newer accept them: the macOS
# CI job catches it.)
test_script_parses_in_posix_mode() {
	local out status
	_run "$BASH" --posix -n "$SCRIPT_UNDER_TEST"
	assert_eq 0 "$status" "exit code; output: $out"
}

test_executed_script_runs_main() {
	_load
	assert_eq "dev-proxy version $VERSION" "$("$BASH" "$SCRIPT_UNDER_TEST" --version)" "script file"
	assert_eq "dev-proxy version $VERSION" "$("$BASH" -s -- --version <"$SCRIPT_UNDER_TEST")" "script from stdin"
}

test_script_found_through_path_runs_main() {
	_load
	local bindir="$UNIT_TMP/pathbin"
	mkdir -p "$bindir"
	cp "$SCRIPT_UNDER_TEST" "$bindir/dev-proxy"
	assert_eq "dev-proxy version $VERSION" \
		"$(cd "$UNIT_TMP" && PATH="$bindir:$PATH" "$BASH" dev-proxy --version)" "script found through PATH"
}

test_script_runs_main_in_posix_mode() {
	_load
	assert_eq "dev-proxy version $VERSION" "$("$BASH" --posix "$SCRIPT_UNDER_TEST" --version)" "posix mode"
	assert_eq "dev-proxy version $VERSION" "$("$BASH" --posix -s -- --version <"$SCRIPT_UNDER_TEST")" "posix mode, stdin"
}
