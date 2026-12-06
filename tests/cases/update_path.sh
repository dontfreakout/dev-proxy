# shellcheck shell=bash
# The real upgrade path from 1.2.9: the old script runs "update" while master
# serves the bootstrap. The old process replaces its own file and goes on
# with its old functions (bash keeps reading the old file), so it recreates
# the proxy. The next run of the same file is the bootstrap: it downloads the
# launcher, which reads the Docker Hub tags and never pulls or pings.
# Then the launcher's own "update": a newer master whose binary does not match
# its checksum is not installed (the update goes on with this version), and a
# newer master that checks out takes the update over.

# The old 1.2.9 script writes the fixed path /tmp/start-proxy.sh during
# "update". Never overwrite a file of the user there.
[ ! -e /tmp/start-proxy.sh ] || fail "/tmp/start-proxy.sh exists: move it away first (the old 1.2.9 script overwrites it)"

dp_setup
boot=$(dp_prepare_release "$DP_TMP/release")
dp_run_script 1.2.9 # first start (the harness runs it offline, see dp_run_script)
DP_MASTER_SCRIPT=$boot dp_run_script 1.2.9 update
# The old script moves its download away; remove it only if it is still there (this case created it).
rm -f /tmp/start-proxy.sh
assert_eq "$(grep -m1 VERSION= "$boot")" "$(grep -m1 VERSION= "$DP_TMP/start-proxy-1.2.9.sh")" "script replaced itself"
cmp -s "$boot" "$DP_TMP/start-proxy-1.2.9.sh" || fail "the replaced file differs from the master script"
echo "ok: the replaced file is the master script"

dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works after update"

# The same file again: now the bootstrap and the launcher.
dp_shim_calls_clear
assert_line "$(dp_run_script 1.2.9 list)" "app.localhost" "the updated script lists the app"
assert_ne "" "$(dp_shim_calls 'match=hub')" "the updated script reads the Docker Hub tags"
assert_eq "" "$(dp_shim_calls '^engine pull')" "the updated script does not pull"
assert_eq "" "$(dp_shim_calls '^ping')" "the updated script does not ping"

# A newer master whose binary does not match its checksum is not installed:
# the script and the cache stay, and the update goes on with this version.
version=$(dp_repo_version)
next=$(dp_prepare_release "$DP_TMP/release" "$DP_NEXT_VERSION")
sed "s/^\(SHA256_$(dp_platform)=\).*/\1$(printf '%064d' 1)/" "$next" >"$DP_TMP/master-bad-sum.sh"
cmp -s "$next" "$DP_TMP/master-bad-sum.sh" && fail "sed did not change the checksum line"
cp "$DP_TMP/start-proxy-1.2.9.sh" "$DP_TMP/before-bad-sum.sh"
cache=$DP_TMP/data/dev-proxy/bin
cache_before=$(ls -A "$cache")
out=$(DP_MASTER_SCRIPT="$DP_TMP/master-bad-sum.sh" dp_run_script 1.2.9 update 2>&1) || fail "update failed: $out"
echo "$out"
assert_contains "$out" "does not match the bootstrap of version $DP_NEXT_VERSION" "the checksum failure is reported"
assert_line "$out" "Could not update the script: kept version $version." "the failed self-update is reported"
cmp -s "$DP_TMP/before-bad-sum.sh" "$DP_TMP/start-proxy-1.2.9.sh" || fail "the script changed although the binary did not match"
echo "ok: the script is unchanged"
assert_eq "$cache_before" "$(ls -A "$cache")" "the cache is unchanged"
assert_eq "" "$(cd "$DP_TMP" && shopt -s nullglob && echo .start-proxy*)" "no temporary file left (failed self-update)"
dp_wait_proxy
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works after the failed self-update"

# The launcher hands the update over when master has a newer version: it
# installs the binary and the bootstrap, the new file runs with
# DEV_PROXY_HANDOVER=1 (no second download) and pulls the image once.
dp_shim_calls_clear
out=$(DP_MASTER_SCRIPT="$next" dp_run_script 1.2.9 update) || fail "update failed: $out"
echo "$out"
assert_line "$out" "Script updated to version $DP_NEXT_VERSION" "the new script reports its update"
cmp -s "$next" "$DP_TMP/start-proxy-1.2.9.sh" || fail "the new script did not replace itself"
echo "ok: the new script replaced itself"
[ -x "$DP_TMP/start-proxy-1.2.9.sh" ] || fail "the replaced script is not executable"
assert_eq "" "$(cd "$DP_TMP" && shopt -s nullglob && echo .start-proxy*)" "no temporary file left"
assert_eq 1 "$(dp_shim_calls 'match=master' | awk 'END { print NR }')" "master requested once"
assert_eq "engine pull dontfreakout/dev-proxy:latest" "$(dp_shim_calls '^engine pull')" "update pulls the image once"
assert_line "$(dp_run_script 1.2.9 status)" "launcher: $DP_NEXT_VERSION" "the new launcher runs"
dp_wait_proxy
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works after the second update"
