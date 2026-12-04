#!/bin/bash
# Image entrypoint: creates the shared certificate, then runs the upstream
# nginx-proxy entrypoint with the command.
set -e

if [ -n "$AUTOCERT" ]; then
	# A failed step keeps the old shared certificate: start nginx anyway.
	/app/auto-cert.sh || echo "dev-proxy-entrypoint.sh: auto-cert.sh failed" >&2
fi

exec /app/docker-entrypoint.sh "$@"
