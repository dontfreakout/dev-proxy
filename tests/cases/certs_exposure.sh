# shellcheck shell=bash
# Only the root certificate is served under /certs/: no private key, no other
# file, and no page for a missing path (the old try_files fallback gave 200).

dp_setup
mkdir -p "$DP_CERTS"
# a foreign root with a world-readable key (mode 0644)
openssl req -x509 -nodes -new -sha256 -days 365 -newkey rsa:2048 \
	-keyout "$DP_CERTS/RootCa.key" -out "$DP_CERTS/RootCa.pem" -subj "/CN=Test External CA" 2>/dev/null
cp "$DP_CERTS/RootCa.pem" "$DP_CERTS/RootCa.crt"
chmod 0644 "$DP_CERTS/RootCa.key"
dp_proxy_up
for p in /certs/RootCa.key /certs/shared.key /certs/RootCa.pem /certs/RootCa.srl /certs/x /certs/; do
	assert_eq 404 "$(dp_status https localhost "$p")" "$p is not served"
	assert_not_contains "$(dp_curl https localhost "$p")" "PRIVATE KEY" "$p has no key"
	assert_not_contains "$(dp_curl https localhost "$p")" "DevProxy Virtual Hosts" "$p has no vhost page"
done
assert_eq "$(cat "$DP_CERTS/RootCa.crt")" "$(dp_curl https localhost /certs/RootCa.crt)" "root cert still served"
# Never cached (as in 1.2.12): after a renewal the browser gets the new root.
# (lower case: HTTP/2 header names are lower case)
headers=$(dp_curl https localhost /certs/RootCa.crt -o /dev/null -D - | tr -d '\r' | tr '[:upper:]' '[:lower:]')
assert_line "$headers" "cache-control: no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0" "root cert is not cached"
assert_line "$headers" "pragma: no-cache" "root cert has Pragma: no-cache"

# A different root name (ROOTCA), with the image started directly
dp_setup
mkdir -p "$DP_CERTS"
"$DP_ENGINE" network create "$DP_NETWORK" >/dev/null
dp_start_image "$DP_IMAGE" -e ROOTCA=MyCa
# shellcheck disable=SC2034 # read by the harness
DP_ROOTCA=MyCa
_dp_wait_status 200 60 https localhost || fail "https://localhost did not answer within 60 s"
[ -f "$DP_CERTS/MyCa.crt" ] || fail "auto-cert did not create MyCa.crt"
assert_eq "$(cat "$DP_CERTS/MyCa.crt")" "$(dp_curl https localhost /certs/MyCa.crt)" "MyCa.crt served"
assert_eq 404 "$(dp_status https localhost /certs/MyCa.key)" "MyCa.key is not served"
assert_not_contains "$(dp_curl https localhost /certs/MyCa.key)" "PRIVATE KEY" "MyCa.key has no key"
