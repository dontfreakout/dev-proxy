# shellcheck shell=bash
# The new launcher commands:
# - status: exit code 0 while the proxy runs, 3 after stop;
# - cert-install --dry-run: prints the plan and changes nothing (in the
#   sandbox, sudo is not on PATH, so a real step would fail);
# - self-update while master serves the same version: says so and keeps the
#   script and the cached binary.

dp_setup
dp_proxy_up
version=$(dp_repo_version)

status=0
out=$(dp_run_script new status) || status=$?
echo "$out"
assert_eq 0 "$status" "status exits 0 while the proxy runs"
assert_line "$out" "launcher: $version" "status names the launcher version"
assert_line "$out" "state: running" "status: running"
assert_line "$out" "restart policy: unless-stopped" "status: restart policy"

# cert-install --dry-run. The state of the certs folder: the file names and
# the root certificate. (With rootful Docker the keys belong to root, and the
# proxy may renew the shared certificate at any engine event.)
certs_state() {
	ls -A "$DP_CERTS" && cksum <"$DP_CERTS/$DP_ROOTCA.crt"
}
certs_before=$(certs_state)
status=0
out=$(dp_run_script new cert-install --dry-run) || status=$?
echo "$out"
assert_eq 0 "$status" "cert-install --dry-run exits 0"
assert_contains "$out" "$DP_CERTS/$DP_ROOTCA.crt" "the plan names the root CA file"
assert_contains "$out" "\$ sudo " "the plan shows the root steps with sudo"
assert_line "$out" "Dry run: nothing was changed." "dry run"
assert_eq "$certs_before" "$(certs_state)" "the certs folder is unchanged"

# self-update: master serves this script (dp_run_script: DP_MASTER_SCRIPT)
script=$DP_TMP/start-proxy-new.sh
script_before=$(cksum <"$script")
cache=$DP_TMP/data/dev-proxy/bin
cache_before=$(ls -lA "$cache")
dp_shim_calls_clear
out=$(dp_run_script new self-update) || fail "self-update failed: $out"
echo "$out"
assert_line "$out" "Script is up to date (version $version)." "self-update: up to date"
assert_not_contains "$out" "Script updated" "nothing installed"
assert_eq 1 "$(dp_shim_calls 'match=master' | awk 'END { print NR }')" "master requested once"
assert_eq "" "$(dp_shim_calls "file://$DP_TMP/release/")" "no binary download"
assert_eq "$script_before" "$(cksum <"$script")" "the script is unchanged"
assert_eq "$cache_before" "$(ls -lA "$cache")" "the binary cache is unchanged"

# stop, then status
dp_run_script new stop || fail "stop failed"
status=0
out=$(dp_run_script new status) || status=$?
echo "$out"
assert_eq 3 "$status" "status exits 3 after stop"
assert_line "$out" "state: exited" "status: exited"
