# shellcheck shell=bash
# Core contract: the script DP_LAUNCHER starts the proxy, and an app is routed.
# tests/run.sh runs this case once for each script version in DP_SCRIPTS.

dp_setup
dp_proxy_up
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "HTTPS reaches the app"
assert_eq 301 "$(dp_status http app.localhost /)" "HTTP redirects to HTTPS"
assert_eq "$(dp_url https app.localhost /)" "$(dp_location http app.localhost /)" "redirect target"
assert_eq 301 "$(dp_status http unknown.localhost /)" "unknown host over HTTP"
assert_eq 301 "$(dp_status https unknown.localhost / -k)" "unknown host over HTTPS"
assert_eq "$(dp_url https localhost)" "$(dp_location https unknown.localhost / -k)" "unknown host goes to the vhost page"
assert_contains "$(dp_curl https localhost /vhosts.json)" '"name":"app.localhost"' "vhosts.json lists the app"
assert_eq "$(cat "$DP_CERTS/RootCa.crt")" "$(dp_curl https localhost /certs/RootCa.crt)" "root CA download"
assert_contains "$(dp_exec openssl x509 -in /etc/nginx/certs/shared.crt -noout -ext subjectAltName)" "DNS:app.localhost" "SAN"
assert_line "$(dp_exec /app/show-vhosts.sh --list)" "app.localhost" "show-vhosts --list"
assert_contains "$(dp_exec /app/show-vhosts.sh --json)" '"name":"app.localhost"' "show-vhosts --json"
# Script 1.0.11 never lists: before every command it compares the image label
# with its own version (1.0.11), and on a difference it recreates the container
# and exits. So "list" works only for 1.0.14 and later.
if [ "$DP_LAUNCHER" != 1.0.11 ]; then
	assert_line "$(dp_run_script "$DP_LAUNCHER" list)" "app.localhost" "script list command"
fi
