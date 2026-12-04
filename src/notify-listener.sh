#!/bin/sh
set -e

_reload_nginx() {
    nginx -s reload
}

if [ -n "$AUTOCERT" ]; then
    /app/auto-cert.sh
fi

/app/show-vhosts.sh --json > /app/html/vhosts.json

_reload_nginx
