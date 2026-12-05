#!/usr/bin/env bash
# Differential test: the same requests to a reference image and to a candidate
# image, compared after normalization.
#
#   tests/diff/run.sh <ref-image> <candidate-image>
#
# For each image in turn this starts the proxy with the run command of the
# contract (through the real engine, not a script), starts traefik/whoami as
# app.localhost and sends every request of tests/diff/requests.txt
# ("scheme host path [header ...]"). It records the status code and the
# Location header of each request. For app.localhost it also records the body
# of whoami (only for status 200): the request headers that the proxy sends to the app (sorted).
# For "https localhost /" it records only status and Location, because the page
# body lists the vhosts of every container on the engine. A websocket request
# (one with an Upgrade header) records only the status code of the answer.
#
# Normalization: whoami lines Hostname:, IP: and RemoteAddr: are dropped, and
# IPv4 and IPv6 addresses become <ip>. Lines that match a regular expression
# (grep -E) in tests/diff/accepted.txt are removed from both outputs.
# Exit code 0: equal. Exit code 1: prints a unified diff.
# Settings (environment): DP_ENGINE, DP_HTTP_PORT, DP_HTTPS_PORT, see tests/lib/common.sh.

set -eu

# shellcheck source=tests/lib/common.sh
. "$(dirname "$0")/../lib/common.sh"

[ $# -eq 2 ] || {
	echo "usage: $0 <ref-image> <candidate-image>" >&2
	exit 2
}
REF=$1
CANDIDATE=$2
DIFF_DIR=$DP_REPO/tests/diff

# A new CI runner has no reference image yet. The candidate is a local build.
dp_ensure_image "$REF"
"$DP_ENGINE" image inspect "$CANDIDATE" >/dev/null 2>&1 || fail "image $CANDIDATE not found: build it first (make build)"

DP_IMAGE=$REF
DP_NO_TAGS=1 # the images are started by name: no tag of the user's images changes
dp_setup

# Sends one request and appends its record to the output file.
_record() { # <out> <scheme> <host> <path> [header ...]
	local out=$1 scheme=$2 host=$3 path=$4 header
	shift 4
	local args=() websocket=
	for header in "$@"; do
		args+=(-H "$header")
		case "$header" in Upgrade:*) websocket=1 ;; esac
	done
	local headers=$DP_TMP/response.headers body=$DP_TMP/response.body code=0
	: >"$headers"
	: >"$body"
	dp_curl "$scheme" "$host" "$path" -k --http1.1 --max-time 3 \
		-D "$headers" -o "$body" ${args[@]+"${args[@]}"} 2>/dev/null || code=$?

	{
		echo "== $scheme $host $path $*"
		if [ -z "$websocket" ]; then
			echo "curl-exit: $code"
		fi
		tr -d '\r' <"$headers" | awk 'NR == 1 { print "status: " $2 }'
		[ -s "$headers" ] || echo "status: none"
		tr -d '\r' <"$headers" | awk 'tolower($1) == "location:" { print "location: " $2 }'
		# The body of an nginx error page has the nginx version: only the app's answer counts.
		if [ "$host" = app.localhost ] && [ -z "$websocket" ] && grep -q '^HTTP/[0-9.]* 200' "$headers"; then
			echo "body:"
			tr -d '\r' <"$body" | grep -v -E '^(Hostname|IP|RemoteAddr):' | sort || true
		fi
	} >>"$out"
}

_run_image() { # <label> <image>
	local label=$1 image=$2 out=$DP_TMP/$1.out
	local -a fields
	DP_CERTS=$XDG_CONFIG_HOME/dev-proxy/certs-$label
	mkdir -p "$DP_CERTS"
	"$DP_ENGINE" network create "$DP_NETWORK" >/dev/null
	dp_start_image "$image"
	_dp_wait_status 200 60 https localhost || fail "$image: https://localhost did not answer within 60 s"
	_dp_wait_for_events || fail "$image: docker-gen receives no engine events"
	dp_start_app app app.localhost -e VIRTUAL_PORT=80
	dp_wait_route app.localhost

	: >"$out"
	while read -r -a fields; do
		case "${fields[0]-}" in '' | '#'*) continue ;; esac
		_record "$out" "${fields[@]}"
	done <"$DIFF_DIR/requests.txt"

	# Normalize.
	sed -E \
		-e 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/<ip>/g' \
		-e 's/([0-9a-fA-F]{0,4}:){2,}[0-9a-fA-F]{0,4}/<ip>/g' "$out" >"$out.norm"
	# Accepted differences: remove lines that match a regex (not blank, not comment).
	[ -f "$DIFF_DIR/accepted.txt" ] || fail "missing $DIFF_DIR/accepted.txt (an empty file means: no accepted difference)"
	# grep exits 1 when it selects no line (fine here), and 2 on an error (a bad regex).
	grep -v -E '^[[:space:]]*(#|$)' "$DIFF_DIR/accepted.txt" >"$DP_TMP/accepted.re" || [ $? -eq 1 ] ||
		fail "cannot read $DIFF_DIR/accepted.txt"
	grep -v -E -f "$DP_TMP/accepted.re" "$out.norm" >"$DP_TMP/$label.result" || [ $? -eq 1 ] ||
		fail "invalid regular expression in $DIFF_DIR/accepted.txt"

	# Sanity: the output of the reference has real data: one record for each
	# request, and the answer of whoami.
	if [ "$label" = ref ]; then
		local expected records
		expected=$(grep -c -v -E '^[[:space:]]*(#|$)' "$DIFF_DIR/requests.txt" || true)
		records=$(grep -c '^==' "$out.norm" || true)
		[ "$records" -eq "$expected" ] || fail "$image: $records request records, expected $expected"
		grep -q 'Host: app.localhost' "$out.norm" || fail "$image: no whoami answer (Host: app.localhost) in the output"
	fi

	# Stop everything before the next image.
	_dp_remove_test_objects
}

_run_image ref "$REF"
_run_image candidate "$CANDIDATE"

if diff -u --label "ref $REF" --label "candidate $CANDIDATE" "$DP_TMP/ref.result" "$DP_TMP/candidate.result"; then
	echo "PASS: no difference between $REF and $CANDIDATE ($(grep -c '^==' "$DP_TMP/ref.result") requests)"
else
	exit 1
fi
