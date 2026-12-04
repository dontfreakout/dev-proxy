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

# The cause of the stale certificate, made certain. nginx (1.27.4 and later)
# keeps a certificate file of the last reload when its inode and modification
# time (in seconds) did not change. The script below writes a new shared
# certificate, sets the modification time of the files back to the time of the
# certificate nginx loaded last, and reloads nginx. nginx must then serve the
# new certificate. It holds the lock of notify-listener.sh, so no other notify
# run changes the files in between, and it compares the served and the disk
# serial in the same step.
# shellcheck disable=SC2016 # runs in the proxy container
_stale_check='
exec 9>/run/lock/dev-proxy-notify.lock
flock 9
crt=/etc/nginx/certs/shared.crt
key=/etc/nginx/certs/shared.key
mtime=$(stat -c %Y "$crt")
/app/auto-cert.sh >/dev/null 2>&1 || { echo "auto-cert.sh failed"; exit 1; }
touch -d "@$mtime" "$crt" "$key"
nginx -s reload 2>/dev/null || { echo "reload failed"; exit 1; }
disk=$(openssl x509 -in "$crt" -noout -serial)
# The reload is asynchronous: give the new workers up to 5 s.
for _ in 1 2 3 4 5 6 7 8 9 10; do
	served=$(openssl s_client -connect 127.0.0.1:${HTTPS_PORT:-443} -servername localhost </dev/null 2>/dev/null | openssl x509 -noout -serial)
	[ "$served" = "$disk" ] && break
	sleep 0.5
done
echo "$disk|$served"
'
for try in 1 2 3; do
	result=$(dp_exec sh -c "$_stale_check") || fail "stale certificate check failed: $result"
	assert_eq "${result%%|*}" "${result#*|}" \
		"newest shared certificate served after a reload with the old modification time ($try)"
done

sans=$(dp_exec openssl x509 -in /etc/nginx/certs/shared.crt -noout -ext subjectAltName)
for host in $hosts; do
	assert_contains "$sans" "DNS:$host" "$host is a SAN of the shared certificate"
done
