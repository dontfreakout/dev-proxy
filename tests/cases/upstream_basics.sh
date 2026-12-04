# shellcheck shell=bash
# Upstream behavior that the image keeps: an app without VIRTUAL_PORT, several
# names in VIRTUAL_HOST, and a container restart with the default command.

dp_setup
dp_proxy_up

# no_virtual_port: whoami exposes only port 80
dp_start_app nvp nvp.localhost
dp_wait_route nvp.localhost
assert_contains "$(dp_curl https nvp.localhost /)" "Host: nvp.localhost" "no_virtual_port"

# multi_host
dp_start_app app2 "app2.localhost, app2.test" -e VIRTUAL_PORT=80
dp_wait_route app2.test
assert_contains "$(dp_curl https app2.localhost /)" "Host: app2.localhost" "multi_host first name"
assert_contains "$(dp_curl https app2.test /)" "Host: app2.test" "multi_host second name"
assert_contains "$(dp_exec openssl x509 -in /etc/nginx/certs/shared.crt -noout -ext subjectAltName)" "DNS:app2.test" "multi_host SAN"

# restart
before=$(openssl x509 -in "$DP_CERTS/RootCa.crt" -noout -fingerprint -sha256)
$DP_ENGINE restart "$DP_CONTAINER"
dp_wait_route app2.localhost
assert_eq "$before" "$(openssl x509 -in "$DP_CERTS/RootCa.crt" -noout -fingerprint -sha256)" "restart keeps the root"
assert_contains "$(dp_exec cat /proc/1/cmdline | tr '\0' ' ')" "forego start -r" "default command"
