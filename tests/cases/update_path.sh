# shellcheck shell=bash
# The real upgrade path from 1.2.9: the old script runs "update" while master
# serves the new script. The old process replaces its own file and goes on
# with its old functions (bash keeps reading the old file), so it recreates
# the proxy. The next run of the same file is the new script: it reads the
# Docker Hub tags and never pulls or pings.

# The old 1.2.9 script writes the fixed path /tmp/start-proxy.sh during
# "update". Never overwrite a file of the user there.
[ ! -e /tmp/start-proxy.sh ] || fail "/tmp/start-proxy.sh exists: move it away first (the old 1.2.9 script overwrites it)"

dp_setup
dp_run_script 1.2.9 # first start (the harness runs it offline, see dp_run_script)
DP_MASTER_SCRIPT="$DP_REPO/start-proxy.sh" dp_run_script 1.2.9 update
# The old script moves its download away; remove it only if it is still there (this case created it).
rm -f /tmp/start-proxy.sh
assert_eq "$(grep -m1 VERSION= "$DP_REPO/start-proxy.sh")" "$(grep -m1 VERSION= "$DP_TMP/start-proxy-1.2.9.sh")" "script replaced itself"
cmp -s "$DP_REPO/start-proxy.sh" "$DP_TMP/start-proxy-1.2.9.sh" || fail "the replaced file differs from the master script"
echo "ok: the replaced file is the master script"

dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works after update"

# The same file again: now the new script.
dp_shim_calls_clear
assert_line "$(dp_run_script 1.2.9 list)" "app.localhost" "the updated script lists the app"
assert_ne "" "$(dp_shim_calls 'match=hub')" "the updated script reads the Docker Hub tags"
assert_eq "" "$(dp_shim_calls '^engine pull')" "the updated script does not pull"
assert_eq "" "$(dp_shim_calls '^ping')" "the updated script does not ping"

# A newer script whose --prepare-update fails is not installed: the old
# script stays, and the update goes on with the old functions.
sed -e 's/^VERSION=.*/VERSION=9.9.8/' -e 's/^\([[:space:]]*\)--prepare-update) exit 0 ;;/\1--prepare-update) exit 1 ;;/' "$DP_REPO/start-proxy.sh" >"$DP_TMP/master-9.9.8.sh"
grep -q -- '--prepare-update) exit 1 ;;' "$DP_TMP/master-9.9.8.sh" || fail "sed did not change the --prepare-update branch"
cp "$DP_TMP/start-proxy-1.2.9.sh" "$DP_TMP/before-9.9.8.sh"
out=$(DP_MASTER_SCRIPT="$DP_TMP/master-9.9.8.sh" dp_run_script 1.2.9 update 2>&1) || fail "update failed: $out"
echo "$out"
assert_contains "$out" "Could not prepare version 9.9.8" "the failed preparation is reported"
cmp -s "$DP_TMP/before-9.9.8.sh" "$DP_TMP/start-proxy-1.2.9.sh" || fail "the script changed although the preparation failed"
echo "ok: the script is unchanged"
assert_eq "" "$(cd "$DP_TMP" && shopt -s nullglob && echo .start-proxy*)" "no temporary file left (failed preparation)"
dp_wait_proxy
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works after the failed preparation"

# The new script hands the update over when master has a newer stable
# version: prepare runs, the file is replaced, the new file runs with
# DEV_PROXY_HANDOVER=1 (no second download) and pulls the image once.
sed 's/^VERSION=.*/VERSION=9.9.9/' "$DP_REPO/start-proxy.sh" >"$DP_TMP/master-9.9.9.sh"
dp_shim_calls_clear
out=$(DP_MASTER_SCRIPT="$DP_TMP/master-9.9.9.sh" dp_run_script 1.2.9 update) || fail "update failed: $out"
echo "$out"
assert_line "$out" "Script updated to version 9.9.9" "the new script reports its update"
cmp -s "$DP_TMP/master-9.9.9.sh" "$DP_TMP/start-proxy-1.2.9.sh" || fail "the new script did not replace itself"
echo "ok: the new script replaced itself"
[ -x "$DP_TMP/start-proxy-1.2.9.sh" ] || fail "the replaced script is not executable"
assert_eq "" "$(cd "$DP_TMP" && shopt -s nullglob && echo .start-proxy*)" "no temporary file left"
assert_eq "engine pull dontfreakout/dev-proxy:latest" "$(dp_shim_calls '^engine pull')" "update pulls the image once"
dp_wait_proxy
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "proxy works after the second update"
