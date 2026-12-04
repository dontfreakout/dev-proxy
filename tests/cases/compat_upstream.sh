# shellcheck shell=bash
# 1.2.2 request behavior that the image keeps: FastCGI, no keepalive, no
# response buffering, X-Forwarded-Host with port, websocket, and a ca.crt in
# the certs folder that must not enable client certificates.

dp_setup
dp_proxy_up
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
# one container at a time: two quick starts can race the cert regeneration and the nginx reload
dp_start_php php php.localhost
# fastcgi: neither 1.2.x nor this image has a fastcgi.conf, so php-fpm cannot find
# a script and answers 404 "File not found." (also the 1.2.12 answer). That
# answer still proves that the request reached php-fpm through the proxy.
fcgi=
for _ in $(seq 1 60); do
	fcgi=$(dp_curl https php.localhost /ping 2>&1 || true)
	[ "$fcgi" = "File not found." ] && break
	sleep 1
done
assert_eq "File not found." "$fcgi" "fastcgi reaches php-fpm"
# keepalive off by default
assert_eq 0 "$(dp_exec nginx -T 2>/dev/null | grep -c 'fastcgi_keep_conn on')" "no fastcgi keepalive"
assert_eq 0 "$(dp_exec nginx -T 2>/dev/null | grep -cE '^\s+keepalive [0-9]+;')" "no upstream keepalive"
# no_buffering
assert_contains "$(dp_exec nginx -T 2>/dev/null)" "proxy_buffering off;" "no response buffering"
# X-Forwarded-Host keeps the port on non-default ports
if [ -n "$DP_HTTPS_PORT" ] && [ "$DP_HTTPS_PORT" != 443 ]; then
	assert_contains "$(dp_curl https app.localhost /)" "X-Forwarded-Host: app.localhost:$DP_HTTPS_PORT" "X-Forwarded-Host with port"
fi
# websocket
ws=$(dp_curl https app.localhost /echo -i --http1.1 -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' --max-time 3 || true)
assert_contains "$ws" "101" "websocket upgrade"
# a ca.crt in the certs folder must not enable client certificates
cp "$DP_CERTS/RootCa.crt" "$DP_CERTS/ca.crt"
dp_start_app app3 app3.localhost -e VIRTUAL_PORT=80 # triggers a config regeneration
dp_wait_route app3.localhost
assert_eq 200 "$(dp_status https app.localhost /)" "ca.crt does not require client certs"
