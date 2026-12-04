#!/bin/bash
# Image entrypoint: creates the shared certificate, then runs the upstream
# nginx-proxy entrypoint with the command.
set -e

if [ -n "$AUTOCERT" ]; then
	/app/auto-cert.sh
fi

exec /app/docker-entrypoint.sh "$@"
