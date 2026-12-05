# shellcheck shell=bash
# Root CA: a root of the old image is reused, a new root lives 10 years, an
# expiring root gets a warning in the container log and from start-proxy.sh
# (and is never replaced), and a failed certificate step keeps the old shared
# certificate.

_fingerprint() {
	openssl x509 -in "$DP_CERTS/RootCa.crt" -noout -fingerprint -sha256
}

# Makes a root (key, pem, crt) in the certs folder.
_make_root() { # <subject> <days>
	mkdir -p "$DP_CERTS"
	openssl req -x509 -nodes -new -sha256 -days "$2" -newkey rsa:2048 \
		-keyout "$DP_CERTS/RootCa.key" -out "$DP_CERTS/RootCa.pem" -subj "$1" 2>/dev/null
	openssl x509 -outform pem -in "$DP_CERTS/RootCa.pem" -out "$DP_CERTS/RootCa.crt"
}

# 1. A root made by the old image is reused
dp_setup
dp_ensure_image "$DP_REF_IMAGE"
mkdir -p "$DP_CERTS"
"$DP_ENGINE" network create "$DP_NETWORK" >/dev/null
dp_start_image "$DP_REF_IMAGE"
end=$((SECONDS + 60))
until [ -f "$DP_CERTS/RootCa.crt" ] && [ -f "$DP_CERTS/RootCa.key" ]; do
	[ "$SECONDS" -lt "$end" ] || fail "the old image did not create RootCa.crt"
	sleep 1
done
"$DP_ENGINE" rm -f "$DP_CONTAINER" >/dev/null
old_fp=$(_fingerprint)
dp_proxy_up
assert_eq "$old_fp" "$(_fingerprint)" "root of the old image is unchanged"
assert_eq 200 "$(dp_status https localhost /)" "https works with the root of the old image"

# 2. A new root lives about 10 years
dp_setup
dp_proxy_up
openssl x509 -in "$DP_CERTS/RootCa.crt" -noout -checkend $((3640 * 86400)) >/dev/null ||
	fail "the new root expires within 3640 days"
echo "ok: the new root is valid for more than 3640 days"
assert_contains "$(dp_exec /app/check-root-ca.sh)" "status=ok owner=dev-proxy" "check-root-ca.sh: new root is ok"

# 3. An expiring root of dev-proxy gets a warning
dp_setup
_make_root /C=CZ/CN=Local-Dev-Root-CA 5
old_fp=$(_fingerprint)
dp_proxy_up
assert_contains "$(dp_exec /app/check-root-ca.sh)" "status=expiring owner=dev-proxy" "own expiring root is reported"
assert_contains "$("$DP_ENGINE" logs "$DP_CONTAINER" 2>&1)" "WARNING: the dev-proxy root CA" "log warns about the own root"
assert_contains "$(dp_run_script new)" "WARNING: the dev-proxy root CA" "start-proxy.sh warns about the own root"
assert_eq "$old_fp" "$(_fingerprint)" "own expiring root is not replaced"

# 4. An expiring external root: a warning without steps
dp_setup
_make_root "/CN=Test External CA" 5
chmod 0644 "$DP_CERTS/RootCa.key"
old_fp=$(_fingerprint)
dp_proxy_up
out=$(dp_exec /app/check-root-ca.sh)
assert_contains "$out" "owner=external" "external root is reported"
assert_contains "$out" "status=expiring" "external root is expiring"
logs=$("$DP_ENGINE" logs "$DP_CONTAINER" 2>&1)
assert_contains "$logs" "WARNING: the root CA" "log warns about the external root"
assert_contains "$logs" "managed outside dev-proxy" "log says the root is managed outside"
assert_not_contains "$logs" "WARNING: the dev-proxy root CA" "no renewal steps for the external root"
out=$(dp_run_script new)
assert_contains "$out" "managed outside dev-proxy" "start-proxy.sh says the root is managed outside"
assert_not_contains "$out" "WARNING: the dev-proxy root CA" "start-proxy.sh gives no renewal steps for the external root"
assert_eq "$old_fp" "$(_fingerprint)" "external root is not replaced"

# 5. A renamed root (ROOTCA), and a missing root
dp_setup
mkdir -p "$DP_CERTS"
"$DP_ENGINE" network create "$DP_NETWORK" >/dev/null
dp_start_image "$DP_IMAGE" -e ROOTCA=MyCa
DP_ROOTCA=MyCa
_dp_wait_status 200 60 https localhost || fail "https://localhost did not answer within 60 s"
assert_contains "$(dp_exec env ROOTCA=MyCa /app/check-root-ca.sh)" "status=ok owner=dev-proxy" "renamed root is checked"
out=$(dp_exec env ROOTCA=Nope /app/check-root-ca.sh)
assert_eq 1 "$(printf '%s\n' "$out" | wc -l | tr -d ' ')" "missing root: one line"
assert_contains "$out" "status=missing" "missing root is reported"

# 6. A failed openssl step keeps the old shared certificate
# With rootful Docker the container's files belong to root and the keys have
# mode 0600: read and write them in the container, not on the host.
# shellcheck disable=SC2034 # read by the harness
DP_ROOTCA=RootCa
dp_setup
dp_proxy_up
crt_sum=$(dp_exec cksum /etc/nginx/certs/shared.crt)
key_sum=$(dp_exec cksum /etc/nginx/certs/shared.key)
dp_exec sh -c "printf 'broken\n' >/etc/nginx/certs/RootCa.key" # the root key is not usable now
status=0
dp_exec /app/auto-cert.sh >"$DP_TMP/auto-cert.out" 2>&1 || status=$?
assert_ne 0 "$status" "auto-cert.sh fails when openssl fails"
assert_contains "$(cat "$DP_TMP/auto-cert.out")" "auto-cert.sh: cannot create the shared certificate, the old one is kept" \
	"auto-cert.sh fails at the shared certificate"
assert_contains "$(cat "$DP_TMP/auto-cert.out")" "CA private key" "openssl cannot load the root key"
assert_eq "$crt_sum" "$(dp_exec cksum /etc/nginx/certs/shared.crt)" "shared.crt is kept"
assert_eq "$key_sum" "$(dp_exec cksum /etc/nginx/certs/shared.key)" "shared.key is kept"
if dp_exec sh -c 'ls /etc/nginx/certs/*.tmp' >/dev/null 2>&1; then
	fail "temporary files remain: $(dp_exec sh -c 'ls /etc/nginx/certs/*.tmp' 2>&1)"
fi
echo "ok: no temporary files remain"
