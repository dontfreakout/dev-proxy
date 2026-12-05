# shellcheck shell=bash
# "update" without port options keeps the ports of the old container: users
# who started the proxy with -s/-i get the same ports after "update".
# Part 1: master has version 1.2.12, so no hand-over to a newer script happens.
# Part 2: master has a newer version ($DP_NEXT_VERSION, a prepared release):
# the launcher updates itself and hands over, and the new version keeps the
# ports too.

: "${DP_HTTP_PORT:=18080}" "${DP_HTTPS_PORT:=18443}"

dp_setup
sed 's/^VERSION=.*/VERSION=1.2.12/' "$DP_REPO/start-proxy.sh" >"$DP_TMP/master-1.2.12.sh"
master_next=$(dp_prepare_release "$DP_TMP/release" "$DP_NEXT_VERSION")

# Prints the environment of the proxy container, one NAME=value per line.
container_env() {
	"$DP_ENGINE" inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$DP_CONTAINER"
}

dp_run_script new
assert_eq "$DP_HTTP_PORT" "$(container_env | sed -n 's/^HTTP_PORT=//p')" "HTTP_PORT after start"

# Part 1: no hand-over.
out=$(DP_HTTPS_PORT='' DP_HTTP_PORT='' DP_MASTER_SCRIPT="$DP_TMP/master-1.2.12.sh" dp_run_script new update) || fail "update failed: $out"
echo "$out"

container_vars=$(container_env)
assert_line "$container_vars" "HTTP_PORT=$DP_HTTP_PORT" "HTTP_PORT after update"
assert_line "$container_vars" "HTTPS_PORT=$DP_HTTPS_PORT" "HTTPS_PORT after update"

dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works on the kept ports"

# Part 2: hand-over to the $DP_NEXT_VERSION launcher. DEV_PROXY_HANDOVER=1
# makes it skip its own download, so master is requested once.
dp_shim_calls_clear
out=$(DP_HTTPS_PORT='' DP_HTTP_PORT='' DP_MASTER_SCRIPT="$master_next" dp_run_script new update) || fail "update with hand-over failed: $out"
echo "$out"
assert_contains "$out" "Script updated to version $DP_NEXT_VERSION" "the hand-over ran"
assert_eq 1 "$(dp_shim_calls 'match=master' | awk 'END { print NR }')" "master script requested once"

container_vars=$(container_env)
assert_line "$container_vars" "HTTP_PORT=$DP_HTTP_PORT" "HTTP_PORT after the hand-over"
assert_line "$container_vars" "HTTPS_PORT=$DP_HTTPS_PORT" "HTTPS_PORT after the hand-over"

dp_wait_proxy
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works after the hand-over"
