# shellcheck shell=bash
# Unit tests for start-proxy.sh (run by tests/unit/run.sh).
#
# Each test calls _load first: it sources the script (the source guard skips
# main) with the config folder in $UNIT_TMP, and sets PATH to $UNIT_TMP/bin
# only: links to the host tools that the script uses, plus the stubs that the
# test writes there (engine, curl, ping). So no test can reach the real
# engine, the network or the user's config folder.
# shellcheck disable=SC2329 # tests replace functions of the script

SCRIPT_UNDER_TEST=$DP_REPO/start-proxy.sh
UNIT_TOOLS="awk cat chmod cut grep id mkdir mv perl sed sort tail tr"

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
	export ENGINE_LOG=$UNIT_TMP/engine.log
	: >"$ENGINE_LOG"

	export XDG_CONFIG_HOME=$UNIT_TMP/config
	unset SECURE_PORT INSECURE_PORT DEV_PROXY_IMAGE
	# shellcheck source=start-proxy.sh
	. "$SCRIPT_UNDER_TEST"
	case "$CONFIG_DIR" in
	"$UNIT_TMP"/*) ;;
	*) fail "CONFIG_DIR is not in UNIT_TMP: $CONFIG_DIR" ;;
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
#   STUB_CONTAINER     empty: no container; else its state (running, exited)
#   STUB_NETWORK       empty: no network
#   STUB_EXEC_OUTPUT   output of "exec"
#   STUB_EXEC_STATUS   exit code of "exec"
# "inspect" of a missing object fails, like the real engine.
_stub_engine() { # <name>
	_stub "$1" <<'EOF'
echo "$*" >>"$ENGINE_LOG"
case "$1" in
inspect | container)
	if [ -z "${STUB_CONTAINER-}" ]; then
		echo "Error: no such container" >&2
		exit 125
	fi
	case "$*" in
	*State.Status*) echo "$STUB_CONTAINER" ;;
	*Labels.version*) echo 1.2.12 ;;
	esac
	;;
network)
	if [ "$2" = inspect ] && [ -z "${STUB_NETWORK-}" ]; then
		echo "Error: no such network" >&2
		exit 125
	fi
	;;
exec)
	echo "${STUB_EXEC_OUTPUT-}"
	exit "${STUB_EXEC_STATUS:-0}"
	;;
run)
	echo 0123456789ab
	;;
esac
exit 0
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
	_maybe_check_for_updates() { :; }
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
	_maybe_check_for_updates() { :; }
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

# C1: under "set -e", "VAR=$($RUNNER inspect <missing container>)" ended old
# scripts without a message on a first start.
test_first_start_survives_missing_container() {
	local out status log
	_load
	_stub_engine podman
	_stub ping <<'EOF'
exit 0
EOF
	_stub curl <<'EOF'
case "$*" in
*hub.docker.com*) echo '{"count":2,"results":[{"name":"latest"},{"name":"1.2.12"}]}' ;;
*start-proxy.sh*) echo 'VERSION=1.3.0-dev.1' ;;
*) exit 7 ;;
esac
EOF
	_is_podman_rootless() { return 0; }
	_check_socket() { :; }
	_maybe_check_for_updates() { _check_for_updates; }
	_run main -c dp-unit-proxy -n dp_unit_net
	assert_eq 0 "$status" "exit code; output: $out"
	log=$(cat "$ENGINE_LOG")
	assert_line "$log" "inspect --format={{.Config.Labels.version}} dp-unit-proxy" "image check reads the missing container"
	assert_line "$log" "pull dontfreakout/dev-proxy:latest" "first start pulls the image"
	assert_line "$log" "network create dp_unit_net" "network created"
	assert_line "$log" "run -d --name dp-unit-proxy --net dp_unit_net --security-opt label=disable -p 8080:8080 -p 8443:8443 -e HTTP_PORT=8080 -e HTTPS_PORT=8443 -e AUTOCERT=shared -v /run/user/$USER_ID/podman/podman.sock:/tmp/docker.sock:ro -v $CONFIG_DIR/certs:/etc/nginx/certs:z dontfreakout/dev-proxy:latest" "container started"
	[ -d "$CONFIG_DIR/certs" ] || fail "no certs dir $CONFIG_DIR/certs"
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

############################### Script file ###################################

test_first_version_line_is_canonical() {
	_load
	assert_eq "VERSION=$VERSION" "$(grep -m1 'VERSION=' "$SCRIPT_UNDER_TEST")" "first VERSION= line"
}

test_executed_script_runs_main() {
	_load
	assert_eq "dev-proxy version $VERSION" "$("$BASH" "$SCRIPT_UNDER_TEST" --version)" "script file"
	assert_eq "dev-proxy version $VERSION" "$("$BASH" -s -- --version <"$SCRIPT_UNDER_TEST")" "script from stdin"
}
