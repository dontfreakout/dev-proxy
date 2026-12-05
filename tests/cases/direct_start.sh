# shellcheck shell=bash
# A start without the script, as another launcher may do it: the container is
# created through the engine with the contract run command plus restart policy
# unless-stopped, and the vhosts are listed with "/app/show-vhosts.sh --list"
# through exec without a TTY. A restart of the container must keep the proxy
# working.

dp_setup
mkdir -p "$DP_CERTS"
"$DP_ENGINE" network create "$DP_NETWORK" >/dev/null
dp_start_image "$DP_IMAGE" --restart unless-stopped
assert_eq unless-stopped "$("$DP_ENGINE" inspect --format '{{.HostConfig.RestartPolicy.Name}}' "$DP_CONTAINER")" "restart policy"
dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "HTTPS reaches the app"
assert_line "$(dp_exec /app/show-vhosts.sh --list </dev/null)" "app.localhost" "show-vhosts --list without a TTY"

"$DP_ENGINE" restart "$DP_CONTAINER" >/dev/null
dp_wait_proxy
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "the app is routed after a restart"
dp_start_app app2 app2.localhost -e VIRTUAL_PORT=80
dp_wait_route app2.localhost
assert_contains "$(dp_curl https app2.localhost /)" "Host: app2.localhost" "a new app is routed after a restart"
assert_line "$(dp_exec /app/show-vhosts.sh --list </dev/null)" "app2.localhost" "show-vhosts --list after a restart"
