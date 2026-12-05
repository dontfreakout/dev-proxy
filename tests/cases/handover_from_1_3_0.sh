# shellcheck shell=bash
# The hand-over from bash 1.3.0 (the bridge) to the launcher. Master serves the
# bootstrap of a newer version ($DP_NEXT_VERSION). "update" without port
# options:
# - 1.3.0 downloads the bootstrap and runs it with "--prepare-update": the
#   bootstrap downloads the launcher, checks its SHA-256 and test-runs it, and
#   the launcher checks that it can reach the engine of the container;
# - 1.3.0 installs the bootstrap over its own file and runs it with
#   DEV_PROXY_HANDOVER=1: the launcher replaces the container. The new one has
#   the ports of the old one and the restart policy unless-stopped.
# Part 2: a bootstrap whose checksum does not match the binary cannot be
# prepared. 1.3.0 keeps its file and updates the container itself.

# Ports that differ from the defaults, so that "kept" is visible.
: "${DP_HTTP_PORT:=18080}" "${DP_HTTPS_PORT:=18443}"

container_env() {
	"$DP_ENGINE" inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$DP_CONTAINER"
}

restart_policy() {
	"$DP_ENGINE" inspect --format '{{.HostConfig.RestartPolicy.Name}}' "$DP_CONTAINER"
}

# --- Part 1: the hand-over ---------------------------------------------------
dp_setup
boot=$(dp_prepare_release "$DP_TMP/release" "$DP_NEXT_VERSION")
dp_run_script 1.3.0 # first start on the test ports
assert_ne unless-stopped "$(restart_policy)" "1.3.0 creates the container without a restart policy"

dp_shim_calls_clear
out=$(DP_HTTPS_PORT='' DP_HTTP_PORT='' DP_MASTER_SCRIPT="$boot" dp_run_script 1.3.0 update) || fail "update failed: $out"
echo "$out"
assert_line "$out" "Script updated to version $DP_NEXT_VERSION" "1.3.0 installed the bootstrap"
cmp -s "$boot" "$DP_TMP/start-proxy-1.3.0.sh" || fail "the script file is not the bootstrap"
echo "ok: the script file is the bootstrap"
[ -x "$DP_TMP/start-proxy-1.3.0.sh" ] || fail "the script file is not executable"
bin=$DP_TMP/data/dev-proxy/bin/dev-proxy-$DP_NEXT_VERSION-$(dp_platform | tr _ -)
[ -x "$bin" ] || fail "the launcher is not in the cache: $bin"
echo "ok: the launcher is in the cache"
assert_eq "" "$(cd "$DP_TMP" && shopt -s nullglob && echo .start-proxy*)" "no temporary script left"

vars=$(container_env)
assert_line "$vars" "HTTP_PORT=$DP_HTTP_PORT" "HTTP_PORT of the old container is kept"
assert_line "$vars" "HTTPS_PORT=$DP_HTTPS_PORT" "HTTPS_PORT of the old container is kept"
assert_eq unless-stopped "$(restart_policy)" "the launcher created the container"
assert_eq "engine pull dontfreakout/dev-proxy:latest" "$(dp_shim_calls '^engine pull')" "one pull, by the launcher"

dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "an app is routed after the hand-over"

# The same file is the launcher now ("status" is a launcher command).
out=$(dp_run_script 1.3.0 status) || fail "status failed: $out"
assert_line "$out" "launcher: $DP_NEXT_VERSION" "the next run is the launcher"

# --- Part 2: the binary does not match the checksum of the bootstrap ---------
dp_setup
good=$(dp_prepare_release "$DP_TMP/release" "$DP_NEXT_VERSION")
sed "s/^\(SHA256_$(dp_platform)=\).*/\1$(printf '%064d' 1)/" "$good" >"$DP_TMP/master-bad-sum.sh"
cmp -s "$good" "$DP_TMP/master-bad-sum.sh" && fail "sed did not change the checksum line"
dp_run_script 1.3.0

out=$(DP_HTTPS_PORT='' DP_HTTP_PORT='' DP_MASTER_SCRIPT="$DP_TMP/master-bad-sum.sh" dp_run_script 1.3.0 update) || fail "update failed: $out"
echo "$out"
assert_contains "$out" "checksum mismatch" "the bootstrap names the failed step"
assert_line "$out" "Could not prepare version $DP_NEXT_VERSION: kept version 1.3.0." "the failed preparation is reported"
cmp -s "$DP_REPO/tests/fixtures/scripts/start-proxy-1.3.0.sh" "$DP_TMP/start-proxy-1.3.0.sh" || fail "the 1.3.0 file changed"
echo "ok: the 1.3.0 file is kept"
assert_eq "" "$(cd "$DP_TMP" && shopt -s nullglob && echo .start-proxy*)" "no temporary script left"
assert_eq "" "$(ls -A "$DP_TMP/data/dev-proxy/bin" 2>/dev/null)" "no binary and no temporary file in the cache"

vars=$(container_env)
assert_line "$vars" "HTTP_PORT=$DP_HTTP_PORT" "1.3.0 keeps HTTP_PORT"
assert_line "$vars" "HTTPS_PORT=$DP_HTTPS_PORT" "1.3.0 keeps HTTPS_PORT"
assert_ne unless-stopped "$(restart_policy)" "1.3.0 created the new container"
dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "the proxy works after the failed preparation"
