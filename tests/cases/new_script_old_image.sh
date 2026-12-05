# shellcheck shell=bash
# The new script with an image that users already have (1.2.12, chosen with
# DEV_PROXY_IMAGE): the proxy starts, an app is routed, "list" works, and the
# root CA check (1.2.x images have no /app/check-root-ca.sh) prints nothing.

dp_setup
# The script's pull goes to the engine shim, which skips it: pull here.
dp_ensure_image "$DP_REF_IMAGE"
export DEV_PROXY_IMAGE=$DP_REF_IMAGE
out=$(dp_run_script new) || fail "start-proxy.sh failed: $out"
echo "$out"
assert_eq 1.2.12 "$("$DP_ENGINE" inspect --format '{{.Config.Labels.version}}' "$DP_CONTAINER")" "the proxy runs the old image"
assert_eq "engine pull $DP_REF_IMAGE" "$(dp_shim_calls '^engine pull')" "a first start pulls DEV_PROXY_IMAGE once"
assert_ne "" "$(dp_shim_calls '^engine exec .*/app/check-root-ca.sh')" "the root CA check ran"
assert_not_contains "$out" "check-root-ca" "no error from the root CA check"
assert_not_contains "$out" "rror" "no error output"
assert_not_contains "$out" "WARNING" "no warning"

dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "HTTPS reaches the app"

dp_shim_calls_clear
out=$(dp_run_script new list) || fail "start-proxy.sh list failed: $out"
echo "$out"
assert_line "$out" "app.localhost" "script list command"
assert_eq "" "$(dp_shim_calls '^engine pull')" "list does not pull"
assert_eq "" "$(dp_shim_calls 'match=hub')" "no Docker Hub check for DEV_PROXY_IMAGE"
