# shellcheck shell=bash
# "update" without port options keeps the ports of the old container: users
# who started the proxy with -s/-i get the same ports after "update". The
# master script has version 1.2.12, so no hand-over to a newer script happens.

: "${DP_HTTP_PORT:=18080}" "${DP_HTTPS_PORT:=18443}"

dp_setup
sed 's/^VERSION=.*/VERSION=1.2.12/' "$DP_REPO/start-proxy.sh" >"$DP_TMP/master-1.2.12.sh"

dp_run_script new
assert_eq "$DP_HTTP_PORT" "$("$DP_ENGINE" inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$DP_CONTAINER" | sed -n 's/^HTTP_PORT=//p')" "HTTP_PORT after start"

out=$(DP_HTTPS_PORT='' DP_HTTP_PORT='' DP_MASTER_SCRIPT="$DP_TMP/master-1.2.12.sh" dp_run_script new update) || fail "update failed: $out"
echo "$out"

env=$("$DP_ENGINE" inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$DP_CONTAINER")
assert_line "$env" "HTTP_PORT=$DP_HTTP_PORT" "HTTP_PORT after update"
assert_line "$env" "HTTPS_PORT=$DP_HTTPS_PORT" "HTTPS_PORT after update"

dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works on the kept ports"
