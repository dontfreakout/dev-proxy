# shellcheck shell=bash
# Apps that start together (as with "docker compose up") are all routed over
# HTTPS with the shared certificate, which lists all of them.

dp_setup
dp_proxy_up

# Three apps at the same moment. docker-gen usually writes them into one
# configuration.
hosts="c1.localhost c2.localhost c3.localhost"
pids=
for host in $hosts; do
	dp_start_app "${host%%.*}" "$host" -e VIRTUAL_PORT=80 &
	pids="$pids $!"
done
for pid in $pids; do
	wait "$pid" || fail "an app did not start"
done
for host in $hosts; do
	dp_wait_route "$host"
	assert_contains "$(dp_curl https "$host" /)" "Host: $host" "$host is routed over HTTPS"
done

# Two apps one after another, without a pause: docker-gen can run
# notify-listener.sh for each app, two times in one second. nginx reuses a
# certificate file of the last reload when its inode and modification time (in
# seconds) did not change, so each new certificate must be a new file.
# Three rounds, because the failure needs that timing.
for round in 1 2 3; do
	dp_start_app "r${round}a" "r${round}a.localhost" -e VIRTUAL_PORT=80
	dp_start_app "r${round}b" "r${round}b.localhost" -e VIRTUAL_PORT=80
	dp_wait_route "r${round}a.localhost"
	dp_wait_route "r${round}b.localhost"
	hosts="$hosts r${round}a.localhost r${round}b.localhost"
done
echo "ok: apps started one after another are routed over HTTPS"

# The same timing without luck: two notify-listener.sh runs right after each
# other (as docker-gen runs them for two changes), from the start of a second.
# nginx must then serve the newest shared certificate.
_served_serial() {
	openssl s_client -connect "127.0.0.1:$(_dp_port https)" -servername localhost </dev/null 2>/dev/null |
		openssl x509 -noout -serial
}
for try in 1 2 3 4 5; do
	# shellcheck disable=SC2016 # runs in the proxy container
	dp_exec sh -c 'while [ "$(date +%N)" -gt 200000000 ]; do :; done
		/app/notify-listener.sh && /app/notify-listener.sh' >/dev/null 2>&1 ||
		fail "notify-listener.sh failed"
	sleep 1
	assert_eq "$(openssl x509 -in "$DP_CERTS/shared.crt" -noout -serial)" "$(_served_serial)" \
		"newest shared certificate served after two quick notify runs ($try)"
done

sans=$(dp_exec openssl x509 -in /etc/nginx/certs/shared.crt -noout -ext subjectAltName)
for host in $hosts; do
	assert_contains "$sans" "DNS:$host" "$host is a SAN of the shared certificate"
done
