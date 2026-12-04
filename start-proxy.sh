#!/usr/bin/env bash
set -e

VERSION=1.3.0-dev.1
NETWORK_NAME=proxy_network
CONTAINER_NAME=dev-proxy
CONFIG_DIR=${XDG_CONFIG_HOME:-$HOME/.config}/dev-proxy
USER_ID=$(id -u)
SCRIPT_URL=https://raw.githubusercontent.com/dontfreakout/dev-proxy/master/start-proxy.sh
CONTAINER_TAGS_URL=https://registry.hub.docker.com/v2/repositories/dontfreakout/dev-proxy/tags/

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

_check_script_version() {
	# Check if script is up to date
	SCRIPT_VERSION=$(curl -s $SCRIPT_URL | grep -m 1 "VERSION=" | cut -d "=" -f 2 | tr -d '"')

	if [ $(_version_compare $VERSION) -ge $(_version_compare $SCRIPT_VERSION) ]; then
		#echo "Script is up to date."
		return
	fi

	echo "Script is out of date. Run '${bold}$0 update${normal}' to update."
}

_update_script() {
	curl -s $SCRIPT_URL > /tmp/start-proxy.sh
	mv /tmp/start-proxy.sh "$0"
	chmod +x "$0"
	echo "Script updated to version $SCRIPT_VERSION"
}

# Check if docker image is up to date, ignore latest tag
_check_image_version() {
		REMOTE_VERSION=$(curl -s $CONTAINER_TAGS_URL | perl -nle'print $& while m{"name":\s*"\K[^"]+}g' | grep -v "latest" | sort -V | tail -n 1)
		# No container (first start) is no error: "set -e" must not end the script here.
		LOCAL_VERSION=$( $RUNNER inspect --format="{{.Config.Labels.version}}" "$CONTAINER_NAME" 2>/dev/null ) || LOCAL_VERSION=

    # If no local version, pull image
    if [ -z "$LOCAL_VERSION" ]; then
        echo "No local version found. Pulling latest image."
        $RUNNER pull "$(_image_name)"
        return
    fi

    if [ $(_version_compare $LOCAL_VERSION) -ge $(_version_compare $REMOTE_VERSION) ]; then
    		echo "Docker image is up to date."
    		return
		fi

    # If local version is less than remote version and remote short version is same as script version, pull image
    if [ $? = 1 ] && [ "${REMOTE_VERSION%.*}" = "${VERSION%.*}" ]; then
        echo "Pulling latest image"
        $RUNNER pull "$(_image_name)"
    fi
}

_check_internet_connection() {
		if ping -q -c 1 -W 1 google.com >/dev/null; then
			return 0
		fi

		echo "No internet connection"
		return 1
}

_check_for_updates() {
	if _check_internet_connection; then
		_check_script_version
		_check_image_version
	fi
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
# and other launchers create the container with the same arguments: keep their order.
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

_update() {
	_uninstall
	_update_script
	$RUNNER pull "$(_image_name)"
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

_stop() {
	if _container_exists; then
		echo "Stopping container $CONTAINER_NAME"
		$RUNNER stop "$CONTAINER_NAME" 2>/dev/null
	fi
}

_start() {
	_ensure_network

	if ! _container_exists; then
		echo "Container $CONTAINER_NAME not found. Creating..."
		_full_start
	elif ! _is_container_running; then
		echo "Container $CONTAINER_NAME not running. Starting..."
		$RUNNER start "$CONTAINER_NAME"
	else
		echo "Container $CONTAINER_NAME already running"
	fi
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
# "-s V", "-sV", "--secure V" or "--secure=V". Plain bash, because the BSD
# getopt of macOS has no long options.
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

# Checks for updates on every second run, on average.
_maybe_check_for_updates() {
	if [ $((RANDOM % 2)) -eq 0 ]; then
		_check_for_updates
	fi
}

main() {
	_parse_args "$@"
	_init
	_maybe_check_for_updates

	case "$COMMAND" in
	list) _show_vhosts ;;
	update) _update ;;
	uninstall) _uninstall ;;
	stop) _stop ;;
	*) _start ;;
	esac
}

# Run main when the script is executed, but not when it is sourced (unit tests).
# BASH_SOURCE is empty when bash reads the script from stdin ("curl ... | bash").
if [ "${BASH_SOURCE[0]-}" = "$0" ] || [ -z "${BASH_SOURCE[0]-}" ]; then
	main "$@"
fi
