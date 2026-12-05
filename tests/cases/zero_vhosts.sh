# shellcheck shell=bash
# Zero vhosts: "show-vhosts.sh --json" prints [] without an error,
# "show-vhosts.sh --list" gives the 1.2.12 answer (a message, exit code 1),
# "start-proxy.sh list" still prints its last line, the vhost page works
# without apps, /vhosts.json is a JSON array ([] with no vhosts), and nginx
# reloads after the last app stops.

dp_setup

# show-vhosts.sh without docker-gen: the image's stock nginx config has only the
# server name localhost, which show-vhosts.sh leaves out. Independent of the
# containers on the engine.
_stock_show_vhosts() { # <flag>: prints "<stdout>|<exit code>"
	local out status=0
	out=$("$DP_ENGINE" run --rm --entrypoint /app/show-vhosts.sh "$DP_IMAGE" "$1") || status=$?
	printf '%s|%s' "$out" "$status"
}
assert_eq "[]|0" "$(_stock_show_vhosts --json)" "show-vhosts --json with no vhosts"
# Other launchers run --list and check this text: keep the answer of 1.2.12.
assert_eq "No server names found in the nginx configuration.|1" "$(_stock_show_vhosts --list)" \
	"show-vhosts --list with no vhosts (as 1.2.12)"

# The proxy. Another container with VIRTUAL_HOST on the engine is also a vhost
# of the test proxy: then only the exact "[]" checks are skipped.
dp_proxy_up
foreign=
if dp_foreign_vhosts_present; then
	foreign=1
fi

# Checks the body of /vhosts.json: a JSON array, and "[]" without foreign vhosts.
_assert_no_vhosts() { # <msg>
	local body
	body=$(dp_curl https localhost /vhosts.json)
	printf '%s' "$body" | "$DP_ENGINE" exec -i "$DP_CONTAINER" jq -e 'type == "array"' >/dev/null ||
		fail "$1: not a JSON array: $body"
	if [ -n "$foreign" ]; then
		echo "SKIP: $1: exact [] (other running containers on the engine have VIRTUAL_HOST)"
	else
		assert_eq "[]" "$body" "$1"
	fi
}

# dp_proxy_up returns before the first notify run writes vhosts.json (the image
# has none, so the page fallback answers with HTML). Wait for the array.
for _ in $(seq 1 15); do
	curl_body=$(dp_curl https localhost /vhosts.json 2>/dev/null || true)
	printf '%s' "$curl_body" | "$DP_ENGINE" exec -i "$DP_CONTAINER" jq -e 'type == "array"' >/dev/null 2>&1 && break
	sleep 1
done
printf '%s' "$curl_body" | "$DP_ENGINE" exec -i "$DP_CONTAINER" jq -e 'type == "array"' >/dev/null 2>&1 ||
	fail "vhosts.json is not a JSON array 15 s after the proxy started: $curl_body"

_assert_no_vhosts "empty vhosts.json"
assert_contains "$(dp_curl https localhost /)" "DevProxy" "page loads with no apps"
out=$(dp_run_script new list) || fail "start-proxy.sh list failed: $out"
assert_contains "$out" "You can see the list of vhosts at" "start-proxy.sh list prints its last line"
if [ -z "$foreign" ]; then
	assert_line "$out" "No server names found in the nginx configuration." "start-proxy.sh list with no vhosts"
fi

dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https localhost /vhosts.json)" '"name":"app.localhost"' "vhosts.json lists the app"

dp_stop_app app
for _ in $(seq 1 20); do
	[ "$(dp_status https app.localhost / -k 2>/dev/null)" = 301 ] && break
	sleep 1
done
assert_eq 301 "$(dp_status https app.localhost / -k)" "route removed after the last app stops"
assert_eq "$(dp_url https localhost)" "$(dp_location https app.localhost / -k)" "removed host goes to the vhost page"
assert_not_contains "$(dp_curl https localhost /vhosts.json)" '"name":"app.localhost"' "vhosts.json no longer lists the app"
_assert_no_vhosts "vhosts.json empty again"
assert_eq 0 "$(dp_exec sh -c '/app/show-vhosts.sh --json >/dev/null; echo $?')" "--json exit code"
