# shellcheck shell=bash
# Failures while files are published in the certs folder and in /app/html:
# - auto-cert.sh: when the new shared certificate cannot replace the old one
#   (after the key was replaced), the old key comes back, so the live key and
#   certificate still match, and the script fails;
# - notify-listener.sh: when vhosts.json cannot be replaced, the script still
#   reloads nginx, removes its temporary file and exits with code 1.
# A fake mv (and a logging nginx) in the container's PATH makes the steps fail.

dp_setup
dp_proxy_up
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost

# shellcheck disable=SC2016 # expanded in the container
dp_exec sh -c '
	mkdir -p /tmp/fakebin
	cat >/tmp/fakebin/mv <<"EOF"
#!/bin/sh
for arg in "$@"; do last=$arg; done
case "$last" in
*"$FAIL_MV_TARGET") echo "fake mv: refusing $last" >&2; exit 1 ;;
esac
exec /usr/bin/mv "$@"
EOF
	cat >/tmp/fakebin/nginx <<"EOF"
#!/bin/sh
echo "$*" >>/tmp/nginx-calls
exec /usr/sbin/nginx "$@"
EOF
	chmod +x /tmp/fakebin/mv /tmp/fakebin/nginx
' || fail "could not create the fake commands"

# --- auto-cert.sh: the certificate cannot replace the old one ---------------
# shellcheck disable=SC2016 # expanded in the container
pair_sums='cd /etc/nginx/certs && cksum shared.key shared.crt'
before=$(dp_exec sh -c "$pair_sums")
# shellcheck disable=SC2016 # expanded in the container
out=$(dp_exec sh -c 'PATH=/tmp/fakebin:$PATH FAIL_MV_TARGET=/shared.crt /app/auto-cert.sh 2>&1; echo "rc=$?"')
assert_contains "$out" "fake mv: refusing /etc/nginx/certs/shared.crt" "the certificate rename failed"
assert_contains "$out" "rc=1" "auto-cert.sh fails"
assert_eq "$before" "$(dp_exec sh -c "$pair_sums")" "the old key and certificate stay"
# shellcheck disable=SC2016 # expanded in the container
assert_eq "" "$(dp_exec sh -c 'ls /etc/nginx/certs | grep -E "\.(tmp|old)$" || true')" "no temporary files are left"
# shellcheck disable=SC2016 # expanded in the container
key_mod=$(dp_exec sh -c 'openssl pkey -in /etc/nginx/certs/shared.key -pubout | cksum')
# shellcheck disable=SC2016 # expanded in the container
crt_mod=$(dp_exec sh -c 'openssl x509 -in /etc/nginx/certs/shared.crt -noout -pubkey | cksum')
assert_eq "$key_mod" "$crt_mod" "the live key belongs to the live certificate"
assert_eq 200 "$(dp_status https app.localhost /)" "HTTPS still works"

# --- notify-listener.sh: vhosts.json cannot be replaced --------------------
dp_exec sh -c ': >/tmp/nginx-calls'
# shellcheck disable=SC2016 # expanded in the container
out=$(dp_exec sh -c 'PATH=/tmp/fakebin:$PATH FAIL_MV_TARGET=/vhosts.json /app/notify-listener.sh 2>&1; echo "rc=$?"')
assert_contains "$out" "could not replace /app/html/vhosts.json" "the failure is reported"
assert_contains "$out" "rc=1" "notify-listener.sh exits with code 1"
assert_contains "$(dp_exec cat /tmp/nginx-calls)" "-s reload" "nginx is still reloaded"
assert_eq "no" "$(dp_exec sh -c 'test -e /app/html/vhosts.json.tmp && echo yes || echo no')" "the temporary file is removed"
