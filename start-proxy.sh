#!/usr/bin/env bash
set -e

VERSION=1.3.0-dev.2
NETWORK_NAME=proxy_network
CONTAINER_NAME=dev-proxy
CONFIG_DIR=${XDG_CONFIG_HOME:-$HOME/.config}/dev-proxy
USER_ID=$(id -u)
SCRIPT_URL=https://raw.githubusercontent.com/dontfreakout/dev-proxy/master/start-proxy.sh
CONTAINER_TAGS_URL="https://registry.hub.docker.com/v2/repositories/dontfreakout/dev-proxy/tags/?page_size=100"
# The file that "update" replaces.
SCRIPT_PATH=$0

# Text styles only for a terminal: in a pipe or a file the output is plain text.
if [ -t 1 ]; then
	bold=$'\033[1m'
	normal=$'\033[0m'
	italic=$'\033[3m'
else
	bold=
	normal=
	italic=
fi

_usage() {
	cat <<-EOF
	${bold}Usage:${normal} $0 [options] [command]
	Starts a dev-proxy container

	${bold}Commands:${normal}
	  list                     List currently available vhost urls
	  stop                     Stop the container
	  update                   Update the proxy container
	  uninstall                Remove the proxy container and network

	${bold}Options:${normal}
	  -s, --secure <port>      Secure port (defaults to 443)
	  -i, --insecure <port>    Insecure port (defaults to 80)
	  -n, --network <name>     Network name (defaults to proxy_network)
	  -c, --container <name>   Container name (defaults to dev-proxy)
	  -h, --help               Show this help
	  -v, --version            Show version

		${bold}docker-compose.yml configuration:${normal}
		add network to docker-compose.yml:
		-----------------------------------------
		${italic}
		networks:
		  proxy:
		    name: $NETWORK_NAME
		${normal}
		add network to services:
		-----------------------------------------
		${italic}
		services:
		  my-service:
		    networks:
		      proxy:
		${normal}
		add environment variables to services:
		-----------------------------------------
		${italic}
		services:
		  my-service:
		    environment:
		      VIRTUAL_HOST: example.localhost
		      VIRTUAL_PORT: 80 # port of the service
		      VIRTUAL_PROTO: http # (valid options are ${bold}https${normal} or ${bold}http${normal}) if using https, you probably want to use VIRTUAL_PORT: 443

		-----------------------------------------
		${bold}Multiple hosts on one container:${normal}
		Just separate the VIRTUAL_HOST values with a comma.
		Ex: ${italic}VIRTUAL_HOST: example.localhost,example2.localhost${normal}

	EOF
}
############################### Checks ########################################

# Prints the value of the first VERSION= line of a script (the file, else
# stdin), read the way old copies of this script read it.
_script_version() { # [file]
	grep -m 1 'VERSION=' "$@" | cut -d = -f 2 | tr -d '"'
}

# True for a plain X.Y.Z version (digits only), not for "latest", "dev" or a
# pre-release such as 1.3.0-dev.1.
_is_plain_version() { # <version>
	case "$1" in
	"" | *[!0-9.]* | .* | *. | *..* | *.*.*.*) return 1 ;;
	*.*.*) return 0 ;;
	esac
	return 1
}

# Prints the highest plain X.Y.Z tag of a Docker Hub tag list (JSON on
# stdin), or nothing. Stable users never get a pre-release.
_newest_stable_tag() {
	grep -o '"name": *"[^"]*"' | sed -e 's/^"name": *"//' -e 's/"$//' | {
		newest=
		while read -r tag; do
			_is_plain_version "$tag" || continue
			if [ -z "$newest" ] || [ "$(_version_compare "$tag")" -gt "$(_version_compare "$newest")" ]; then
				newest=$tag
			fi
		done
		[ -z "$newest" ] || echo "$newest"
	}
}

# True when the plain X.Y.Z version <a> is newer than <b>. <b> may be a
# pre-release: X.Y.Z-dev.N is older than the stable X.Y.Z, but newer than
# X.Y.(Z-1).
_is_newer_version() { # <a> <b>
	local base=${2%%-*}
	if [ "$(_version_compare "$base")" -lt "$(_version_compare "$1")" ]; then
		return 0
	fi
	[ "$base" != "$2" ] && [ "$(_version_compare "$base")" -eq "$(_version_compare "$1")" ]
}

# Prints a note when master has a newer script. Silent when the request
# fails, and then returns 1 (offline).
_check_script_version() {
	local body remote
	body=$(curl -fs --connect-timeout 1 --max-time 3 "$SCRIPT_URL" 2>/dev/null) || return 1
	remote=$(printf '%s\n' "$body" | _script_version)
	_is_plain_version "$remote" || return 0
	if _is_newer_version "$remote" "$VERSION"; then
		echo "Script is out of date. Run '${bold}$0 update${normal}' to update."
	fi
}

# Prints a note when Docker Hub has a newer stable image than the container.
# Never pulls ("update" does). Silent without a container, when the request
# fails, and for a DEV_PROXY_IMAGE (testers).
_check_image_version() {
	local local_version remote_version
	[ -z "${DEV_PROXY_IMAGE-}" ] || return 0
	local_version=$($RUNNER inspect --format="{{.Config.Labels.version}}" "$CONTAINER_NAME" 2>/dev/null) || return 0
	remote_version=$(curl -fs --connect-timeout 1 --max-time 2 "$CONTAINER_TAGS_URL" 2>/dev/null | _newest_stable_tag)
	[ -n "$remote_version" ] || return 0
	if [ "$(_version_compare "$local_version")" -lt "$(_version_compare "$remote_version")" ]; then
		echo "A newer dev-proxy image ($remote_version) is available. Run '${bold}$0 update${normal}'."
	fi
}

# Prints notes about a newer script or image. Never pulls and needs no ping.
# Each request waits at most 1 s for a connection (3 s and 2 s in total).
# When the script request fails (offline), the image request is skipped, so
# an offline run waits about 1 s at most.
_check_for_updates() {
	_check_script_version || return 0
	_check_image_version
}

# Downloads <url> to <file>. Fails (with a message) unless bash can parse the
# file and its first VERSION= line holds a plain X.Y.Z version.
_fetch_valid_script() { # <url> <file>
	curl -fsS --max-time 10 -o "$2" "$1" || return 1
	if ! "$BASH" -n "$2" 2>/dev/null; then
		echo "The downloaded script is not a valid bash script." >&2
		return 1
	fi
	if ! _is_plain_version "$(_script_version "$2")"; then
		echo "The downloaded script has no plain VERSION=X.Y.Z line." >&2
		return 1
	fi
}

# Downloads a valid script from <url> to a new temporary file next to <dest>
# and sets TMP_SCRIPT to its path. Fails (with a message) and leaves no file
# on a failure. The file is next to <dest> so that mv is a rename.
_download_temp() { # <url> <dest>
	local dir
	dir=$(dirname "$2")
	if ! TMP_SCRIPT=$(mktemp "$dir/.start-proxy.XXXXXX" 2>/dev/null); then
		TMP_SCRIPT=
		echo "Cannot write to the directory $dir." >&2
		return 1
	fi
	if ! _fetch_valid_script "$1" "$TMP_SCRIPT"; then
		rm -f "$TMP_SCRIPT"
		TMP_SCRIPT=
		return 1
	fi
}

# Replaces this script by master's. A newer version first prepares itself
# ("--prepare-update" must exit 0) and then takes over (_handover). In a
# hand-over run (DEV_PROXY_HANDOVER) the script was just downloaded: no
# second download. Any failure keeps the old script; "update" goes on.
_update_script() {
	local new
	[ -z "${DEV_PROXY_HANDOVER-}" ] || return 0
	if [ ! -f "$SCRIPT_PATH" ]; then
		echo "Could not update the script: $SCRIPT_PATH is not a file." >&2
		return 0
	fi
	if ! _download_temp "$SCRIPT_URL" "$SCRIPT_PATH"; then
		echo "Could not update the script: kept version $VERSION." >&2
		return 0
	fi
	new=$(_script_version "$TMP_SCRIPT")
	if _is_newer_version "$new" "$VERSION"; then
		# Ctrl-C during the prepare call must not leave the temporary file.
		trap 'rm -f "$TMP_SCRIPT"; exit 130' INT TERM
		if ! "$BASH" "$TMP_SCRIPT" --prepare-update ${MAIN_ARGS[@]+"${MAIN_ARGS[@]}"}; then
			trap - INT TERM
			rm -f "$TMP_SCRIPT"
			echo "Could not prepare version $new: kept version $VERSION." >&2
			return 0
		fi
		trap - INT TERM
		_install_downloaded "$new" || return 0
		_handover
		exit 0 # not reached: _handover replaces this process
	fi
	_install_downloaded "$new" || return 0
}

# Renames the downloaded TMP_SCRIPT over SCRIPT_PATH and reports <version>.
_install_downloaded() { # <version>
	if chmod +rx "$TMP_SCRIPT" && mv -f "$TMP_SCRIPT" "$SCRIPT_PATH"; then
		echo "Script updated to version $1"
		return 0
	fi
	rm -f "$TMP_SCRIPT"
	echo "Could not update the script: kept version $VERSION." >&2
	return 1
}

# Runs the new script file with the original arguments instead of this
# process. DEV_PROXY_HANDOVER=1 tells it that the download is done.
_handover() {
	DEV_PROXY_HANDOVER=1 exec "$BASH" "$SCRIPT_PATH" ${MAIN_ARGS[@]+"${MAIN_ARGS[@]}"}
}

# Prints a warning when the root CA expires within 30 days or has expired.
# The check runs in the container (the host user may not own the files);
# images 1.2.x have no check script, and then this prints nothing.
_warn_root_ca() {
	local line state name
	line=$($RUNNER exec "$CONTAINER_NAME" /app/check-root-ca.sh 2>/dev/null) || return 0
	case "$line" in
	*"status=expired "*) state="has expired on ${line##*not_after=}" ;;
	*"status=expiring "*) state="expires on ${line##*not_after=}" ;;
	*) return 0 ;;
	esac
	# The root's file name (ROOTCA in the container, default RootCa).
	name=RootCa
	case "$line" in
	*" name="*)
		name=${line#* name=}
		name=${name%% *}
		;;
	esac
	case "$line" in
	*"owner=dev-proxy "*)
		echo "WARNING: the dev-proxy root CA $CONFIG_DIR/certs/$name.crt $state." >&2
		echo "To renew it: stop the proxy ($0 stop), delete $name.* in $CONFIG_DIR/certs, start the proxy ($0), and import the new $name.crt into your browsers and systems." >&2
		;;
	*)
		echo "WARNING: the root CA $CONFIG_DIR/certs/$name.crt $state. It is managed outside dev-proxy: renew it there." >&2
		;;
	esac
}

_version_compare() {
    # https://apple.stackexchange.com/questions/83939/compare-multi-digit-version-numbers-in-bash/123408#123408
    # Usage:
    # if [ $(version $VAR) -ge $(version "6.2.0") ]; then
    #    echo "Version is up to date"
    #fi
    echo "$@" | awk -F. '{ printf("%d%03d%03d%03d\n", $1,$2,$3,$4); }';
}

_network_exists() {
	$RUNNER network inspect "$NETWORK_NAME" >/dev/null 2>&1
}

_ensure_network() {
	if ! _network_exists; then
		echo "Network $NETWORK_NAME not found. Creating..."
		$RUNNER network create "$NETWORK_NAME"
	fi
}

_container_exists() {
	$RUNNER container inspect "$CONTAINER_NAME" >/dev/null 2>&1
}

_is_podman_rootless() {
	if [ -S "/run/user/${USER_ID}/podman/podman.sock" ]; then
		#echo "Podman rootless detected"
		return 0
	else
		return 1
	fi
}

_is_container_running() {
	CONTAINER_STATE=$($RUNNER inspect --format="{{.State.Status}}" "$CONTAINER_NAME" 2>/dev/null) || return 1
	[ "$CONTAINER_STATE" = running ]
}

# Unit tests replace this check.
_check_socket() {
	if [ ! -S "$SOCKET" ]; then
		echo "Socket ${SOCKET} not found" >&2
		exit 1
	fi
}

############################### Runner Config #########################################

# Sets RUNNER (podman when it is on PATH, else docker) and SOCKET, and sets
# the ports that no option set: 8080/8443 for rootless Podman, 80/443 else.
_runtime_config() {
	if command -v podman >/dev/null 2>&1; then
		RUNNER=podman
		if _is_podman_rootless; then
			SOCKET=/run/user/${USER_ID}/podman/podman.sock
			SECURE_PORT=${SECURE_PORT:-8443}
			INSECURE_PORT=${INSECURE_PORT:-8080}
		else
			SOCKET=/run/podman/podman.sock
		fi
	elif command -v docker >/dev/null 2>&1; then
		RUNNER=docker
		SOCKET=/var/run/docker.sock
	else
		echo "Neither podman nor docker executable found in PATH" >&2
		exit 1
	fi
	SECURE_PORT=${SECURE_PORT:-443}
	INSECURE_PORT=${INSECURE_PORT:-80}
}

# Testers run the dev image with DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:dev.
_image_name() {
	echo "${DEV_PROXY_IMAGE:-dontfreakout/dev-proxy:latest}"
}

# Sets RUN_ARGS to the arguments of the container run command. Old scripts
# and other launchers create the container with the same arguments: keep
# their order.
_compose_run_args() {
	RUN_ARGS=(run -d --name "$CONTAINER_NAME" --net "$NETWORK_NAME" --security-opt label=disable
		-p "$INSECURE_PORT:$INSECURE_PORT" -p "$SECURE_PORT:$SECURE_PORT"
		-e HTTP_PORT="$INSECURE_PORT" -e HTTPS_PORT="$SECURE_PORT" -e AUTOCERT=shared
		-v "$SOCKET:/tmp/docker.sock:ro" -v "$CONFIG_DIR/certs:/etc/nginx/certs:z" "$(_image_name)")
}

# Prints "-t" when file descriptor <fd> (default 1, stdout) is a terminal, so
# that "exec" gets a TTY only then ("exec -it" fails without a terminal).
# In "$(...)" stdout is a pipe, so pass a copy of the real stdout:
#   { flag=$(_exec_tty_flag 3); } 3>&1
_exec_tty_flag() { # [fd]
	if [ -t "${1:-1}" ]; then
		echo -t
	fi
}

############################### Commands #########################################

_init() {
	_runtime_config
	_check_socket
	mkdir -p "$CONFIG_DIR/certs"
}

# Prints the value of the variable <NAME> from the environment of the
# container (nothing when the container or the variable is missing).
_container_env_value() { # <NAME>
	local line
	# A pipe, not a process substitution: "sh start-proxy.sh" (bash 3.2 in
	# POSIX mode) cannot parse "< <(...)". The loop runs in a subshell.
	$RUNNER container inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$CONTAINER_NAME" 2>/dev/null |
		while IFS= read -r line; do
			case "$line" in
			"$1="*)
				echo "${line#"$1="}"
				break
				;;
			esac
		done
	return 0
}

# "update" removes the container, so a port that no option or variable gave
# comes from the old container. The value stays as it is (no number check).
_keep_container_ports() {
	local value
	_container_exists || return 0
	if [ -z "$SECURE_PORT_GIVEN" ]; then
		value=$(_container_env_value HTTPS_PORT)
		SECURE_PORT=${value:-$SECURE_PORT}
	fi
	if [ -z "$INSECURE_PORT_GIVEN" ]; then
		value=$(_container_env_value HTTP_PORT)
		INSECURE_PORT=${value:-$INSECURE_PORT}
	fi
}

# The new container gets a freshly pulled image (see _start).
_update() {
	_keep_container_ports
	_update_script
	_uninstall
	_start
}

_uninstall() {
	if _container_exists; then
		_stop
		echo "Removing container $CONTAINER_NAME"
		$RUNNER rm -f "$CONTAINER_NAME"
	fi

	if _network_exists; then
		echo "Removing network $NETWORK_NAME"
		$RUNNER network rm "$NETWORK_NAME" 2>/dev/null || true
	fi
}

_show_vhosts() {
	local tty_flag
	if _is_container_running; then
		echo "Showing available vhosts"
		echo "-----------------------------------------------"
		# fd 3 = our stdout, because in "$(...)" fd 1 is a pipe and never a terminal.
		{ tty_flag=$(_exec_tty_flag 3); } 3>&1
		# show-vhosts.sh exits non-zero when there are no vhosts, after its message.
		# shellcheck disable=SC2086 # no flag or one flag
		$RUNNER exec $tty_flag "$CONTAINER_NAME" /bin/bash -c "/app/show-vhosts.sh" || true
		echo "-----------------------------------------------"
		echo "You can see the list of vhosts at http://localhost:${INSECURE_PORT} or https://localhost:${SECURE_PORT}"
	else
		echo "Service not running. You can start it with ${bold}$0${normal}"
	fi
}

# The messages of the engine (stderr) show only when the stop fails; then the
# script ends with the exit code of the engine.
_stop() {
	local err status=0
	if _container_exists; then
		echo "Stopping container $CONTAINER_NAME"
		# fd 3 = our stdout: the output of the engine goes there, its stderr to err.
		{ err=$($RUNNER stop "$CONTAINER_NAME" 2>&1 >&3); } 3>&1 || status=$?
		if [ "$status" -ne 0 ]; then
			[ -z "$err" ] || echo "$err" >&2
			echo "Could not stop the container $CONTAINER_NAME." >&2
			exit "$status"
		fi
	fi
}

# Pulls the image only for a new container: on a first start and on "update".
_start() {
	_ensure_network

	if ! _container_exists; then
		echo "Container $CONTAINER_NAME not found. Creating..."
		_pull_image
		_full_start
	elif ! _is_container_running; then
		echo "Container $CONTAINER_NAME not running. Starting..."
		$RUNNER start "$CONTAINER_NAME"
	else
		echo "Container $CONTAINER_NAME already running"
	fi
}

# A failed pull (offline) is no error: "run" then uses the local image.
_pull_image() {
	echo "Pulling image $(_image_name)"
	$RUNNER pull "$(_image_name)" || echo "Could not pull $(_image_name): using the local image." >&2
}

_full_start() {
	_compose_run_args
	$RUNNER "${RUN_ARGS[@]}"
}

############################### Arguments #########################################

_arg_error() { # <message>
	echo "$0: $1" >&2
	echo "Run '$0 --help' for help." >&2
	exit 1
}

# Sets SECURE_PORT, INSECURE_PORT, NETWORK_NAME and CONTAINER_NAME from the
# options, and COMMAND (empty when there is none; "start" for "start" and for
# an unknown word). The command can come before, between or after the
# options; a second command is an error. An option value can be given as
# "-s V", "-sV", "--secure V" or "--secure=V". A lone "--" is skipped (the
# GNU getopt of old scripts accepted it). Plain bash, because the BSD getopt
# of macOS has no long options.
_parse_args() {
	local option value
	COMMAND=
	while [ $# -gt 0 ]; do
		option=$1
		value=
		case "$option" in
		-s | -i | -n | -c | --secure | --insecure | --network | --container)
			[ -n "${2-}" ] || _arg_error "option $option needs a value"
			value=$2
			shift
			;;
		-[sinc]?*)
			value=${option#-?}
			option=${option%"$value"}
			;;
		--secure=* | --insecure=* | --network=* | --container=*)
			value=${option#*=}
			option=${option%%=*}
			[ -n "$value" ] || _arg_error "option $option needs a value"
			;;
		esac

		case "$option" in
		-s | --secure) SECURE_PORT=$value ;;
		-i | --insecure) INSECURE_PORT=$value ;;
		-n | --network) NETWORK_NAME=$value ;;
		-c | --container) CONTAINER_NAME=$value ;;
		-h | --help)
			_usage
			exit 0
			;;
		-v | --version)
			echo "dev-proxy version $VERSION"
			exit 0
			;;
		# Hidden, permanent: "update" asks a downloaded script to prepare.
		--prepare-update) exit 0 ;;
		--) ;;
		-*) _arg_error "unknown option $option" ;;
		*)
			[ -z "$COMMAND" ] || _arg_error "only one command is allowed: $COMMAND, $option"
			COMMAND=$option
			;;
		esac
		shift
	done

	# Old scripts started the proxy for any other word, and users' scripts may
	# rely on it ("start-proxy.sh start"): keep that, with a warning.
	case "$COMMAND" in
	"" | start | list | stop | update | uninstall) ;;
	*)
		echo "Unknown command '$COMMAND', starting the proxy (see --help)." >&2
		COMMAND=start
		;;
	esac
}

############################### Main #########################################

# The update check runs after "list" and after every start, not for the
# commands that stop or replace the proxy.
main() {
	MAIN_ARGS=("$@")
	_parse_args "$@"
	# A port counts as given when an option or the environment set it.
	SECURE_PORT_GIVEN=${SECURE_PORT:+1}
	INSECURE_PORT_GIVEN=${INSECURE_PORT:+1}
	_init

	case "$COMMAND" in
	list)
		_show_vhosts
		_check_for_updates
		;;
	update)
		_update
		_warn_root_ca
		;;
	uninstall) _uninstall ;;
	stop) _stop ;;
	*)
		_start
		_warn_root_ca
		_check_for_updates
		;;
	esac
}

# Run main unless the file is sourced (unit tests). main runs when the script is
# executed, read from stdin ("curl ... | bash") or found through PATH
# ("bash dev-proxy"). "return" succeeds only in a function or a sourced file.
if ! (return 0 2>/dev/null); then
	main "$@"
fi
