#!/bin/sh
# Prints one line about the root CA ($ROOTCA, default RootCa) in the certs
# folder and exits 0:
#   status=<ok|expiring|expired|missing> owner=<dev-proxy|external> name=<root> not_after=<date>
# name is the root's file name without extension ($ROOTCA, default RootCa).
# owner=dev-proxy: dev-proxy made the root (subject CN Local-Dev-Root-CA).
# expiring: ends within 30 days. A root that is missing or cannot be read
# prints status=missing owner=external not_after=unknown.

NAME=${ROOTCA:-RootCa}
CRT="/etc/nginx/certs/$NAME.crt"

if ! not_after=$(openssl x509 -in "$CRT" -noout -enddate 2>/dev/null); then
    echo "status=missing owner=external name=$NAME not_after=unknown"
    exit 0
fi
not_after=${not_after#notAfter=}

owner=external
if openssl x509 -in "$CRT" -noout -subject -nameopt RFC2253 2>/dev/null |
    grep -Eq '(^|[=,])CN=Local-Dev-Root-CA(,|$)'; then
    owner=dev-proxy
fi

if openssl x509 -in "$CRT" -noout -checkend 0 >/dev/null 2>&1; then
    if openssl x509 -in "$CRT" -noout -checkend 2592000 >/dev/null 2>&1; then
        status=ok
    else
        status=expiring
    fi
else
    status=expired
fi

echo "status=$status owner=$owner name=$NAME not_after=$not_after"
exit 0
