# shellcheck shell=bash
# Integration test harness: settings, assertions and dp_* helpers.
# tests/run.sh sources this file, then one case from tests/cases/, in a new
# shell with "set -e" for each case run.
#
# Test objects: proxy container $DP_CONTAINER, app containers dp-app-<name>,
# network $DP_NETWORK. dp_teardown removes exactly these.

DP_REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
DP_ENGINE=${DP_ENGINE:-docker}
DP_IMAGE=${DP_IMAGE:-dev-proxy:test}
# shellcheck disable=SC2034 # used by cases
DP_REF_IMAGE=docker.io/dontfreakout/dev-proxy:1.2.12
# Name of the root certificate files in the certs folder (the ROOTCA setting).
DP_ROOTCA=${DP_ROOTCA:-RootCa}
DP_LAUNCHER=${DP_LAUNCHER:-new}
DP_SCRIPTS=${DP_SCRIPTS:-1.0.11 1.0.14 1.1.0 1.2.9 1.3.0 new}
DP_HTTP_PORT=${DP_HTTP_PORT:-}
DP_HTTPS_PORT=${DP_HTTPS_PORT:-}

# The Go launcher of the tests. tests/run.sh builds it once per run into the
# folder DP_BUILD (dp_build_init), with a test key that self-update trusts.
DP_BUILD=${DP_BUILD:-}
# A plain version that is newer than every real one. Master serves a bootstrap
# of this version when a case tests an update to a newer launcher (bash 1.3.0
# hands over only to a plain X.Y.Z version).
DP_NEXT_VERSION=9.9.9

# dp_setup saves the original image IDs of the two names below in this file
# before it tags them, and the next dp_setup restores them if a run died.
DP_TAG_STATE=${DP_TAG_STATE:-${XDG_STATE_HOME:-$HOME/.local/state}/dev-proxy-tests/tags}

# Image names that the scripts start; dp_setup points them to DP_IMAGE.
# (DP_NO_TAGS=1 leaves the names alone: for tools that start images directly.)
DP_LATEST_REF=docker.io/dontfreakout/dev-proxy:latest
DP_DEV_REF=ghcr.io/dontfreakout/dev-proxy:dev
DP_APP_IMAGE=docker.io/traefik/whoami
DP_PHP_IMAGE=docker.io/library/php:8.4-fpm-alpine

# shellcheck source=tests/lib/sandbox.sh
. "$DP_REPO/tests/lib/sandbox.sh"

############################### Assertions ####################################

fail() { # <msg>
	echo "FAIL: $1" >&2
	exit 1
}

assert_eq() { # <expected> <actual> <msg>
	if [ "$1" = "$2" ]; then
		echo "ok: $3"
	else
		fail "$3"$'\n'"  expected: $1"$'\n'"  actual:   $2"
	fi
}

assert_ne() { # <unexpected> <actual> <msg>
	if [ "$1" != "$2" ]; then
		echo "ok: $3"
	else
		fail "$3"$'\n'"  both values: $1"
	fi
}

assert_contains() { # <haystack> <needle> <msg>
	case "$1" in
	*"$2"*) echo "ok: $3" ;;
	*) fail "$3"$'\n'"  expected to contain: $2"$'\n'"  actual: $1" ;;
	esac
}

# (carriage returns and colour codes of the text are removed first)
assert_line() { # <text> <line> <msg>: the text has a line that is exactly <line>
	if printf '%s\n' "$1" | tr -d '\r' | sed $'s/\033\\[[0-9;]*m//g' | grep -qxF -- "$2"; then
		echo "ok: $3"
	else
		fail "$3"$'\n'"  expected a line: $2"$'\n'"  actual: $1"
	fi
}

assert_not_contains() { # <haystack> <needle> <msg>
	case "$1" in
	*"$2"*) fail "$3"$'\n'"  expected not to contain: $2"$'\n'"  actual: $1" ;;
	*) echo "ok: $3" ;;
	esac
}

############################### Setup and teardown ############################

dp_setup() {
	# A second dp_setup in one case starts again from a clean state.
	if [ -n "${DP_TMP-}" ]; then
		dp_teardown
	fi

	DP_TMP=$(mktemp -d "${TMPDIR:-/tmp}/dp-test.XXXXXX")
	DP_CONTAINER=dp-test
	DP_NETWORK=dp_test_net
	trap dp_teardown EXIT

	DP_USER_CONFIG_HOME=${DP_USER_CONFIG_HOME:-${XDG_CONFIG_HOME:-$HOME/.config}}
	export XDG_CONFIG_HOME=$DP_TMP/config
	DP_CERTS=$XDG_CONFIG_HOME/dev-proxy/certs
	mkdir -p "$XDG_CONFIG_HOME"
	# Podman reads its own settings from $XDG_CONFIG_HOME/containers.
	if [ -d "$DP_USER_CONFIG_HOME/containers" ]; then
		ln -s "$DP_USER_CONFIG_HOME/containers" "$XDG_CONFIG_HOME/containers"
	fi

	_dp_restore_saved_tags # left over from a run that died
	_dp_remove_test_objects # left over from an interrupted run
	DP_IMAGE_LABEL=$(_dp_image_label) || fail "image $DP_IMAGE not found: build or pull it first"
	dp_ensure_image "$DP_APP_IMAGE" # every proxy start runs it (_dp_wait_for_events)
	if [ -z "${DP_NO_TAGS-}" ]; then
		DP_SAVED_LATEST_ID=$(_dp_image_id "$DP_LATEST_REF") || fail "cannot read the image $DP_LATEST_REF"
		DP_SAVED_DEV_ID=$(_dp_image_id "$DP_DEV_REF") || fail "cannot read the image $DP_DEV_REF"
		# Save the IDs outside DP_TMP before the first tag changes.
		mkdir -p "$(dirname "$DP_TAG_STATE")"
		printf 'latest=%s\ndev=%s\n' "$DP_SAVED_LATEST_ID" "$DP_SAVED_DEV_ID" >"$DP_TAG_STATE.new"
		mv "$DP_TAG_STATE.new" "$DP_TAG_STATE"
		DP_TAGGED=1
		"$DP_ENGINE" tag "$DP_IMAGE" "$DP_LATEST_REF"
		"$DP_ENGINE" tag "$DP_IMAGE" "$DP_DEV_REF"
	fi

	dp_sandbox_init
}

dp_teardown() {
	[ -n "${DP_TMP-}" ] || return 0
	_dp_remove_test_objects
	if [ -n "${DP_TAGGED-}" ]; then
		_dp_restore_saved_tags || true # warns, and keeps the state file
	fi
	_dp_remove_tmp
	export XDG_CONFIG_HOME=$DP_USER_CONFIG_HOME
	DP_TMP=
	DP_TAGGED=
}

# Pulls <image> when the engine does not have it (a new CI runner has no test
# images). Calls the real engine, never the sandbox shim, which skips pulls.
dp_ensure_image() { # <image>
	"$DP_ENGINE" image inspect "$1" >/dev/null 2>&1 && return 0
	echo "pulling $1"
	"$DP_ENGINE" pull "$1" >/dev/null || fail "cannot pull $1"
}

# Prints the ID of an image, or nothing when the image does not exist.
# Returns an error when the engine fails: then nobody may change a tag.
_dp_image_id() { # <image>
	"$DP_ENGINE" images -q --no-trunc "$1" | head -n 1 | tr -d '\r'
	[ "${PIPESTATUS[0]}" -eq 0 ]
}

_dp_image_label() {
	"$DP_ENGINE" image inspect --format '{{.Config.Labels.version}}' "$DP_IMAGE" 2>/dev/null
}

# Puts the saved image IDs back on the two names, then deletes the state file.
_dp_restore_saved_tags() {
	[ -f "$DP_TAG_STATE" ] || return 0
	local saved_latest saved_dev status=0
	saved_latest=$(sed -n 's/^latest=//p' "$DP_TAG_STATE")
	saved_dev=$(sed -n 's/^dev=//p' "$DP_TAG_STATE")
	_dp_restore_tag "$DP_LATEST_REF" "$saved_latest" || status=1
	_dp_restore_tag "$DP_DEV_REF" "$saved_dev" || status=1
	if [ "$status" -eq 0 ]; then
		rm -f "$DP_TAG_STATE"
	else
		echo "WARNING: kept $DP_TAG_STATE: restore the image tags by hand" >&2
	fi
	return "$status"
}

_dp_restore_tag() { # <ref> <saved image id or empty>
	local current
	current=$(_dp_image_id "$1") || {
		echo "WARNING: cannot read the image $1" >&2
		return 1
	}
	if [ -n "$2" ]; then
		[ "$current" = "$2" ] || "$DP_ENGINE" tag "$2" "$1"
	elif [ -z "$current" ]; then
		return 0
	elif [ "$DP_ENGINE" = podman ]; then
		podman untag "$current" "$1"
	else
		docker rmi "$1" >/dev/null # removes only this tag: DP_IMAGE keeps its own
	fi || {
		echo "WARNING: could not restore the image tag $1" >&2
		return 1
	}
}

_dp_remove_test_objects() {
	local name
	for name in $("$DP_ENGINE" ps -a --format '{{.Names}}'); do
		case "$name" in
		"$DP_CONTAINER" | dp-app-*) _dp_remove_container "$name" ;;
		esac
	done
	"$DP_ENGINE" network rm "$DP_NETWORK" >/dev/null 2>&1 || true
}

_dp_remove_container() { # <name>
	"$DP_ENGINE" kill "$1" >/dev/null 2>&1 || true
	"$DP_ENGINE" rm -f "$1" >/dev/null 2>&1 || true
}

_dp_remove_tmp() {
	rm -rf "$DP_TMP" 2>/dev/null && return 0
	# A rootful engine creates files as root in the certs folder: remove them
	# through a container.
	"$DP_ENGINE" run --rm --security-opt label=disable --entrypoint /bin/rm \
		-v "$DP_TMP:/dp_tmp" "$DP_IMAGE" -rf /dp_tmp/config >/dev/null 2>&1 || true
	rm -rf "$DP_TMP" || echo "WARNING: could not remove $DP_TMP" >&2
}

############################### Launcher build ################################

# Prints the version of start-proxy.sh, read the way old scripts read it.
dp_repo_version() {
	grep -m 1 'VERSION=' "$DP_REPO/start-proxy.sh" | cut -d = -f 2 | tr -d '"'
}

# Prints the platform of this host as the bootstrap names it (uname -s and
# uname -m): <os>_<arch>, for example linux_amd64.
dp_platform() {
	local os arch
	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) fail "unsupported platform $(uname -s)" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "unsupported CPU $(uname -m)" ;;
	esac
	echo "${os}_$arch"
}

_dp_sha256() { # <file>
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	else
		shasum -a 256 "$1" | cut -d ' ' -f 1
	fi
}

# Runs go in the repository, with the user's config home (dp_setup moves
# XDG_CONFIG_HOME, where go keeps its own settings).
_dp_go() { # <go arguments...>
	(cd "$DP_REPO" && XDG_CONFIG_HOME=${DP_USER_CONFIG_HOME:-${XDG_CONFIG_HOME-}} go "$@")
}

# Fills the folder DP_BUILD (tests/run.sh creates it): a new test key pair
# (tools/keygen), the signing tool (tools/sign), and the launchers of the
# version of start-proxy.sh and of DP_NEXT_VERSION. Needs Go (go.mod names
# the version; GOTOOLCHAIN=auto lets go download it).
dp_build_init() {
	local keys
	[ -n "$DP_BUILD" ] && [ -d "$DP_BUILD" ] || fail "DP_BUILD is not a folder"
	command -v go >/dev/null 2>&1 || fail "go not found: the integration tests build the launcher (see go.mod)"
	keys=$(_dp_go run ./tools/keygen) || fail "go run ./tools/keygen failed"
	(
		umask 077
		printf '%s\n' "$keys" | sed -n 's/^PRIVATE_KEY_SEED_BASE64=//p' >"$DP_BUILD/test-key"
	)
	printf '%s\n' "$keys" | sed -n 's/^PUBLIC_KEY_HEX=//p' >"$DP_BUILD/test-key.pub"
	[ -s "$DP_BUILD/test-key" ] && [ -s "$DP_BUILD/test-key.pub" ] || fail "tools/keygen printed no key pair"
	_dp_go build -o "$DP_BUILD/sign" ./tools/sign || fail "cannot build tools/sign"
	dp_build_launcher "$(dp_repo_version)" >/dev/null
	dp_build_launcher "$DP_NEXT_VERSION" >/dev/null
}

# Prints the path of the launcher of <version> for this host, built like
# "make launcher" plus the test public key (update.extraKeyHex), with its
# signature file <path>.sig. Builds it once per run.
dp_build_launcher() { # <version>
	local version=$1 bin
	[ -n "$DP_BUILD" ] && [ -s "$DP_BUILD/test-key.pub" ] ||
		fail "no launcher build: run the cases through tests/run.sh"
	bin=$DP_BUILD/v$version/dev-proxy
	if [ ! -f "$bin.sig" ]; then
		mkdir -p "$DP_BUILD/v$version"
		CGO_ENABLED=0 _dp_go build -trimpath -buildvcs=false -ldflags "-s -w \
-X github.com/dontfreakout/dev-proxy/internal/buildinfo.Version=$version \
-X github.com/dontfreakout/dev-proxy/internal/update.extraKeyHex=$(cat "$DP_BUILD/test-key.pub")" \
			-o "$bin" ./cmd/dev-proxy >&2 || fail "cannot build the launcher $version"
		DP_TEST_SIGNING_KEY=$(cat "$DP_BUILD/test-key") "$DP_BUILD/sign" -key-env DP_TEST_SIGNING_KEY "$bin" >/dev/null ||
			fail "cannot sign the launcher $version"
	fi
	echo "$bin"
}

# Prepares a release of the launcher <version> (default: the version of
# start-proxy.sh) as GitHub serves its assets: <dir>/v<version>/
# dev-proxy-<os>-<arch> and its .sig. Writes a copy of start-proxy.sh with
# this version, and with the SHA-256 of the binary on the checksum line of this
# platform (the other lines get 64 zeros), to $DP_TMP/bootstrap.sh (the version
# of start-proxy.sh) or $DP_TMP/bootstrap-<version>.sh. Prints its path.
dp_prepare_release() { # <dir> [version]
	local dir=$1 version=${2:-$(dp_repo_version)} bin platform out p sum
	# (Often called in $(...), where "set -e" does not apply: check each step.)
	[ -n "${DP_TMP-}" ] || fail "call dp_setup first"
	bin=$(dp_build_launcher "$version") || fail "no launcher $version"
	platform=$(dp_platform) || fail "unknown platform"
	if ! { mkdir -p "$dir/v$version" &&
		cp "$bin" "$dir/v$version/dev-proxy-${platform/_/-}" &&
		cp "$bin.sig" "$dir/v$version/dev-proxy-${platform/_/-}.sig"; }; then
		fail "cannot write the release $version to $dir"
	fi

	if [ "$version" = "$(dp_repo_version)" ]; then
		out=$DP_TMP/bootstrap.sh
	else
		out=$DP_TMP/bootstrap-$version.sh
	fi
	awk -v v="$version" '!done && /^VERSION=/ { print "VERSION=" v; done = 1; next } { print }' \
		"$DP_REPO/start-proxy.sh" >"$out" || fail "cannot write $out"
	sum=$(_dp_sha256 "$bin") && [ ${#sum} -eq 64 ] || fail "cannot compute the SHA-256 of $bin"
	for p in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
		if [ "$p" = "$platform" ]; then
			echo "$p $sum"
		else
			echo "$p 0000000000000000000000000000000000000000000000000000000000000000"
		fi
	done >"$DP_TMP/sums-$version.txt"
	"$DP_REPO/ci/write-checksums.sh" "$out" "$DP_TMP/sums-$version.txt" >&2 ||
		fail "cannot write the checksums into $out"
	chmod +x "$out" || fail "cannot chmod $out"
	echo "$out"
}

############################### Scripts and proxy #############################

# Runs start-proxy.sh in the sandbox: an old version (a fixture), or "new" (a
# copy of $DP_TMP/bootstrap.sh, see dp_prepare_release, with --engine
# $DP_ENGINE). The command comes first, because old scripts ignore a command
# after options. Prints the output (stdout and stderr) and returns the
# script's exit code. Settings (environment):
#   DP_MASTER_SCRIPT   the file that master serves (default: the run's copy)
#   DP_OFFLINE=1       no internet (curl, ping and the launcher's requests fail)
#   DP_TTY=1           run in a pseudo-terminal (dp_sandbox_run_tty);
#                      DP_TTY_INPUT is then the text typed into it
#   DP_DEFAULT_NAMES=1 no -c and no -n: the launcher's default names are the
#                      test names (DEV_PROXY_TEST_DEFAULT_CONTAINER/_NETWORK).
#                      Only for a file that is a bootstrap: an old script would
#                      use the user's names dev-proxy and proxy_network.
dp_run_script() { # <version|new> [command]
	local version=$1 source copy status=0
	[ -n "${DP_TMP-}" ] || fail "call dp_setup first"
	shift
	if [ "$version" = new ]; then
		if [ ! -f "$DP_TMP/bootstrap.sh" ]; then
			dp_prepare_release "$DP_TMP/release" >/dev/null
		fi
		source=$DP_TMP/bootstrap.sh
	else
		source=$DP_REPO/tests/fixtures/scripts/start-proxy-$version.sh
	fi
	[ -f "$source" ] || fail "no start-proxy.sh for version $version"

	# A copy per test, because the scripts can replace their own file.
	copy=$DP_TMP/start-proxy-$version.sh
	if [ ! -f "$copy" ]; then
		cp "$source" "$copy"
		chmod +x "$copy"
	fi

	local args=("$@")
	if [ -n "${DP_DEFAULT_NAMES-}" ]; then
		grep -q '^SHA256_linux_amd64=' "$copy" ||
			fail "DP_DEFAULT_NAMES: $copy is not a bootstrap (an old script would use the user's default names)"
	else
		args+=(-c "$DP_CONTAINER" -n "$DP_NETWORK")
	fi
	if [ "$version" = new ]; then
		args+=(--engine "$DP_ENGINE")
	fi
	if [ -n "$DP_HTTPS_PORT" ]; then
		args+=(-s "$DP_HTTPS_PORT")
	fi
	if [ -n "$DP_HTTP_PORT" ]; then
		args+=(-i "$DP_HTTP_PORT")
	fi

	local DP_MASTER_SCRIPT=${DP_MASTER_SCRIPT:-$copy} DP_OFFLINE=${DP_OFFLINE-}
	if [ "$version" != new ]; then
		# 1.x scripts mount this folder but do not create it (Podman refuses a missing one).
		mkdir -p "$XDG_CONFIG_HOME/dev-proxy/certs"
		if ! "$DP_ENGINE" container inspect "$DP_CONTAINER" >/dev/null 2>&1; then
			_dp_old_script_first_start "$version"
		fi
	fi

	# Old scripts run "list" with "exec -it", which needs a terminal.
	if [ -n "${DP_TTY-}" ] || { [ "$version" != new ] && [ "${1-}" = list ]; }; then
		dp_sandbox_run_tty "$copy" "${args[@]}" >"$DP_TMP/script.out" 2>&1 || status=$?
	else
		dp_sandbox_run "$copy" "${args[@]}" >"$DP_TMP/script.out" 2>&1 || status=$?
	fi
	tr -d '\r' <"$DP_TMP/script.out"
	return "$status"
}

# Old scripts cannot create the container when it does not exist and they are
# online: under "set -e", "LOCAL_VERSION=$($RUNNER inspect <missing container>)"
# in their image check exits the script without a message. Prepare what a real
# user of that version has (DP_OFFLINE is local to dp_run_script):
_dp_old_script_first_start() { # <version>
	if [ "$1" = 1.0.11 ]; then
		# 1.0.11 runs the check on every run, so its users always have a
		# container from an earlier script. 1.0.11 replaces it on every run.
		"$DP_ENGINE" create --name "$DP_CONTAINER" "$DP_IMAGE" >/dev/null
	else
		# The others skip the check when offline (always 1.1.0, 50% 1.0.14 and 1.2.9).
		DP_OFFLINE=1
	fi
}

dp_proxy_up() {
	dp_run_script "$DP_LAUNCHER" || fail "start-proxy.sh $DP_LAUNCHER failed"
	dp_wait_proxy
}

# Fails when the test container exists (a run that must bind nothing created it).
dp_assert_no_container() { # <what>
	if "$DP_ENGINE" inspect "$DP_CONTAINER" >/dev/null 2>&1; then
		fail "the container $DP_CONTAINER exists after: $1"
	fi
}

# Waits until the proxy answers on https://localhost and docker-gen receives
# engine events (then a new app gets routed).
dp_wait_proxy() {
	_dp_wait_status 200 60 https localhost ||
		dp_fail_proxy "https://localhost did not answer within 60 s; last try: $(dp_status https localhost 2>&1)"
	dp_wait_events
}

# Waits until docker-gen in the proxy receives engine events.
dp_wait_events() {
	_dp_wait_for_events || dp_fail_proxy "docker-gen in $DP_CONTAINER receives no engine events"
}

# Fails with <msg> after it prints the state of the proxy container.
dp_fail_proxy() { # <msg>
	dp_dump_proxy
	fail "$1"
}

# Prints the state of the proxy container $DP_CONTAINER to stderr, for a wait
# that failed: the container state, the TCP ports that listen in the container,
# the listen lines of the nginx configuration on disk (when they have a port
# that does not listen, nginx did not load this configuration), the result of
# "nginx -t", the files of conf.d and certs, the processes and the last log
# lines. The nginx workers and their per-worker log notices (start, exit,
# signals 17 and 29) are left out, so the lines of docker-gen stay visible.
# Never fails.
dp_dump_proxy() {
	local esc worker_notices
	esc=$(printf '\033')
	worker_notices='\[notice\] [0-9]+#[0-9]+: (exit|exiting|gracefully shutting down|start worker process [0-9]+|worker process [0-9]+ exited with code [0-9]+|signal (17|29) .*)$'
	{
		echo "--- state of $DP_CONTAINER at $(date -u +%H:%M:%S) UTC"
		echo "container: $("$DP_ENGINE" inspect --format \
			'{{.State.Status}} started={{.State.StartedAt}} restarts={{.RestartCount}}' "$DP_CONTAINER" 2>&1)"
		echo "listening TCP ports in the container: $(_dp_listen_ports)"
		echo "listen lines of the nginx configuration on disk:"
		"$DP_ENGINE" exec "$DP_CONTAINER" nginx -T 2>/dev/null | grep -E '^[[:space:]]*listen[[:space:]]' | sort | uniq -c
		echo "nginx -t:"
		"$DP_ENGINE" exec "$DP_CONTAINER" nginx -t 2>&1
		echo "files:"
		"$DP_ENGINE" exec "$DP_CONTAINER" ls -l --full-time /etc/nginx/conf.d /etc/nginx/certs 2>&1
		echo "processes (without the nginx workers):"
		"$DP_ENGINE" top "$DP_CONTAINER" 2>&1 | grep -v 'nginx: worker process'
		echo "nginx workers: $("$DP_ENGINE" top "$DP_CONTAINER" 2>/dev/null | grep -c 'nginx: worker process')"
		echo "last 60 log lines (without the nginx notices of single workers):"
		"$DP_ENGINE" logs --timestamps "$DP_CONTAINER" 2>&1 | sed "s/$esc\[[0-9;]*m//g" |
			grep -vE "$worker_notices" | tail -n 60
		echo "--- end of the state of $DP_CONTAINER"
	} >&2 || true
}

# Prints the TCP ports that listen in the proxy container (from
# /proc/net/tcp and /proc/net/tcp6, state 0A), in decimal, or "none".
_dp_listen_ports() {
	local hex ports=
	for hex in $("$DP_ENGINE" exec "$DP_CONTAINER" cat /proc/net/tcp /proc/net/tcp6 2>/dev/null |
		awk '$4 == "0A" { n = split($2, a, ":"); print a[n] }' | sort -u); do
		ports="$ports $((16#$hex))"
	done
	ports=${ports# }
	echo "${ports:-none}"
}

# For the 1.2.12 image: it reloads nginx only when at least one vhost exists
# (its notify script fails with zero vhosts), so on an engine without other
# vhosts its vhost page answers only after the first app starts. Waits for
# events, starts <app> on <host>, waits for its route, then for the vhost page.
dp_wait_old_proxy_with_app() { # <app> <host>
	dp_wait_events
	dp_start_app "$1" "$2" -e VIRTUAL_PORT=80
	dp_wait_route "$2"
	_dp_wait_status 200 60 https localhost ||
		dp_fail_proxy "https://localhost did not answer within 60 s; last try: $(dp_status https localhost 2>&1)"
}

# Socket of the engine, as start-proxy.sh chooses it.
_dp_socket() {
	if [ "$DP_ENGINE" = podman ]; then
		if [ -S "/run/user/$(id -u)/podman/podman.sock" ]; then
			echo "/run/user/$(id -u)/podman/podman.sock"
		else
			echo /run/podman/podman.sock
		fi
	else
		echo /var/run/docker.sock
	fi
}

# Starts an image with the run command of the contract (see _full_start in
# start-proxy.sh), through the real engine and not a script. The network
# DP_NETWORK must exist. Extra arguments go before the image.
dp_start_image() { # <image> [engine run args...]
	local image=$1 http https
	shift
	http=$(_dp_port http)
	https=$(_dp_port https)
	"$DP_ENGINE" run -d --name "$DP_CONTAINER" --net "$DP_NETWORK" --security-opt label=disable 		-p "$http:$http" -p "$https:$https" -e HTTP_PORT="$http" -e HTTPS_PORT="$https" 		-e AUTOCERT=shared -v "$(_dp_socket):/tmp/docker.sock:ro" -v "$DP_CERTS:/etc/nginx/certs:z" \
		"$@" "$image" >/dev/null || fail "cannot start the proxy $image"
}

# docker-gen logs "Watching docker events" before its event stream is connected.
# An app that starts in that gap is never routed. So start probe containers
# (without VIRTUAL_HOST, so the config does not change) until docker-gen logs
# the start event of one.
_dp_wait_for_events() {
	local end=$((SECONDS + 30)) id
	while [ "$SECONDS" -lt "$end" ]; do
		id=$("$DP_ENGINE" run -d --name dp-app-events-probe "$DP_APP_IMAGE") || return 1
		for _ in 1 2 3 4 5 6; do
			if "$DP_ENGINE" logs "$DP_CONTAINER" 2>&1 |
				grep -q "Received event start for container ${id:0:12}"; then
				_dp_remove_container dp-app-events-probe
				return 0
			fi
			sleep 0.5
		done
		_dp_remove_container dp-app-events-probe
	done
	return 1
}

dp_exec() { # <command...>
	"$DP_ENGINE" exec "$DP_CONTAINER" "$@"
}

# True when a running container that is not a test object has a VIRTUAL_HOST.
# The test proxy's docker-gen sees every container on the engine, so then the
# proxy can never have zero vhosts (a developer machine; CI engines are clean).
dp_foreign_vhosts_present() {
	local ids names
	ids=$("$DP_ENGINE" ps -q) || fail "cannot list the running containers"
	[ -n "$ids" ] || return 1
	# shellcheck disable=SC2016,SC2086 # a Go template; one argument per ID
	names=$(set -o pipefail; "$DP_ENGINE" inspect --format \
		'{{$name := .Name}}{{range .Config.Env}}{{$name}}={{.}}{{println}}{{end}}' $ids |
		awk -F= '$2 == "VIRTUAL_HOST" && $3 != "" { sub(/^\//, "", $1); print $1 }') ||
		fail "cannot inspect the running containers"
	printf '%s\n' "$names" | grep -v -x -e "$DP_CONTAINER" -e 'dp-app-.*' -e '' >/dev/null
}

# True unless the label of DP_IMAGE is a released 1.0.x, 1.1.x or 1.2.x version.
dp_image_is_new() {
	case "${DP_IMAGE_LABEL:-$(_dp_image_label)}" in
	1.0.* | 1.1.* | 1.2.*) return 1 ;;
	esac
	return 0
}

# Prints the lines of the shim call log (every call of engine, curl and ping
# by a script in the sandbox) that match a pattern (grep -E); all lines without one.
dp_shim_calls() { # [pattern]
	[ -f "${DP_TMP-}/shim-calls.log" ] || return 0
	if [ $# -gt 0 ]; then
		grep -E -- "$1" "$DP_TMP/shim-calls.log" || true
	else
		cat "$DP_TMP/shim-calls.log"
	fi
}

# Empties the shim call log, so that dp_shim_calls shows the next runs only.
dp_shim_calls_clear() {
	[ -z "${DP_TMP-}" ] || : >"$DP_TMP/shim-calls.log"
}

############################### Apps ##########################################

dp_start_app() { # <name> <virtual_host> [engine run args...]
	local name=$1 virtual_host=$2
	shift 2
	"$DP_ENGINE" run -d --name "dp-app-$name" --net "$DP_NETWORK" \
		-e "VIRTUAL_HOST=$virtual_host" "$@" "$DP_APP_IMAGE" >/dev/null ||
		fail "cannot start app $name"
}

dp_start_php() { # <name> <virtual_host>
	dp_ensure_image "$DP_PHP_IMAGE"
	"$DP_ENGINE" run -d --name "dp-app-$1" --net "$DP_NETWORK" \
		-e "VIRTUAL_HOST=$2" -e VIRTUAL_PROTO=fastcgi -e VIRTUAL_PORT=9000 \
		--security-opt label=disable \
		-v "$DP_REPO/tests/fixtures/php-fpm-ping.conf:/usr/local/etc/php-fpm.d/zz-ping.conf:ro" \
		"$DP_PHP_IMAGE" >/dev/null ||
		fail "cannot start PHP app $1"
}

dp_stop_app() { # <name>
	_dp_remove_container "dp-app-$1"
}

dp_wait_route() { # <host> [path]
	_dp_wait_status 200 30 https "$1" "${2-}" ||
		dp_fail_proxy "https://$1${2-} did not return 200 within 30 s; last try: $(dp_status https "$1" "${2-}" 2>&1)"
}

############################### HTTP ##########################################

# Host port of the proxy: DP_HTTP_PORT/DP_HTTPS_PORT, else the scripts' default
# (8080/8443 for rootless Podman, 80/443 otherwise).
_dp_port() { # <http|https>
	local port http=80 https=443
	if [ "$DP_ENGINE" = podman ] && [ -S "/run/user/$(id -u)/podman/podman.sock" ]; then
		http=8080
		https=8443
	fi
	if [ "$1" = https ]; then
		port=${DP_HTTPS_PORT:-$https}
	else
		port=${DP_HTTP_PORT:-$http}
	fi
	echo $((10#$port))
}

# URL with the port only for non-default ports, as the proxy writes redirects.
dp_url() { # <scheme> <host> [path]
	local port
	port=$(_dp_port "$1")
	if [ "$1:$port" = http:80 ] || [ "$1:$port" = https:443 ]; then
		echo "$1://$2${3-}"
	else
		echo "$1://$2:$port${3-}"
	fi
}

# Real curl to the proxy on 127.0.0.1; prints the body.
dp_curl() { # <scheme> <host> [path] [curl args...]
	local scheme=$1 host=$2 path=${3-}
	shift 2
	if [ $# -gt 0 ]; then
		shift
	fi
	local args=(-sS --max-time 10 --resolve "$host:$(_dp_port "$scheme"):127.0.0.1")
	if [ "$scheme" = https ]; then
		args+=(--cacert "$DP_CERTS/$DP_ROOTCA.crt")
	fi
	command curl "${args[@]}" "$@" "$(dp_url "$scheme" "$host" "$path")"
}

dp_status() { # <scheme> <host> [path] [curl args...]
	local scheme=$1 host=$2 path=${3-}
	shift 2
	if [ $# -gt 0 ]; then
		shift
	fi
	dp_curl "$scheme" "$host" "$path" "$@" -o /dev/null -w '%{http_code}'
}

dp_location() { # <scheme> <host> [path] [curl args...]
	local scheme=$1 host=$2 path=${3-}
	shift 2
	if [ $# -gt 0 ]; then
		shift
	fi
	dp_curl "$scheme" "$host" "$path" "$@" -o /dev/null -D - |
		tr -d '\r' | awk 'tolower($1) == "location:" { print $2 }'
}

_dp_wait_status() { # <code> <seconds> <scheme> <host> [path]
	local code=$1 end=$((SECONDS + $2))
	shift 2
	while [ "$SECONDS" -lt "$end" ]; do
		if [ "$(dp_status "$@" 2>/dev/null)" = "$code" ]; then
			return 0
		fi
		sleep 1
	done
	return 1
}
