#!/bin/sh
# docker-gen runs this script after it writes a new nginx configuration:
# regenerate the shared certificate (AUTOCERT), write the vhost list of the
# vhost page, and reload nginx. nginx always reloads, also when a step before
# fails (else nginx keeps the old configuration). A failed step is printed to
# stderr and makes the exit code non-zero (docker-gen logs the exit code).

VHOSTS_JSON=/app/html/vhosts.json
status=0

# One run at a time. docker-gen can start a run before the last one ends (its
# resync after a reconnect to the engine or after a SIGHUP runs in another
# goroutine), and two runs would write the shared certificate at the same time.
exec 9>/run/lock/dev-proxy-notify.lock
flock 9

if [ -n "$AUTOCERT" ]; then
    if ! /app/auto-cert.sh; then
        echo "notify-listener.sh: auto-cert.sh failed" >&2
        status=1
    fi
fi

# Through a temporary file, so the vhost page never reads a partial file.
if /app/show-vhosts.sh --json >"$VHOSTS_JSON.tmp"; then
    mv -f "$VHOSTS_JSON.tmp" "$VHOSTS_JSON"
else
    echo "notify-listener.sh: show-vhosts.sh --json failed, $VHOSTS_JSON not changed" >&2
    rm -f "$VHOSTS_JSON.tmp"
    status=1
fi

if ! nginx -s reload; then
    echo "notify-listener.sh: nginx -s reload failed" >&2
    status=1
fi

exit "$status"
