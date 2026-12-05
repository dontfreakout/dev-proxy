# shellcheck shell=bash
# Users of 1.1.1 to 1.2.12 who skip the bridge: the old script runs "update"
# while master serves the bootstrap. The old process removes the container,
# writes the bootstrap over its own file and creates the container with its
# old code. The next command runs the bootstrap: it downloads the launcher,
# and the launcher imports the container into the config file. The test
# default names stand for dev-proxy and proxy_network, so that run has no -c
# and no -n.

# The old 1.2.9 script writes the fixed path /tmp/start-proxy.sh during
# "update". Never overwrite a file of the user there.
[ ! -e /tmp/start-proxy.sh ] || fail "/tmp/start-proxy.sh exists: move it away first (the old 1.2.9 script overwrites it)"

container_env() { # <name>
	"$DP_ENGINE" inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$DP_CONTAINER" |
		sed -n "s/^$1=//p"
}

dp_setup
boot=$(dp_prepare_release "$DP_TMP/release")
dp_run_script 1.2.9 # first start (the harness runs it offline, see dp_run_script)
DP_MASTER_SCRIPT=$boot dp_run_script 1.2.9 update
# The old script moves its download away; remove it only if it is still there (this case created it).
rm -f /tmp/start-proxy.sh
cmp -s "$boot" "$DP_TMP/start-proxy-1.2.9.sh" || fail "the 1.2.9 file is not the bootstrap"
echo "ok: the 1.2.9 file is the bootstrap"
cache=$DP_TMP/data/dev-proxy/bin
assert_eq "" "$(ls -A "$cache" 2>/dev/null)" "no launcher yet: the old code did the update"

http=$(container_env HTTP_PORT)
https=$(container_env HTTPS_PORT)
[ -n "$http" ] && [ -n "$https" ] || fail "the container of the old code has no HTTP_PORT/HTTPS_PORT"
dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost

# The next command: the bootstrap downloads the launcher, which imports the
# container of the old code.
config=$XDG_CONFIG_HOME/dev-proxy/config.yaml
[ ! -e "$config" ] || fail "a config file exists before the first launcher run"
dp_shim_calls_clear
out=$(DP_DEFAULT_NAMES=1 dp_run_script 1.2.9 list) || fail "list failed: $out"
echo "$out"
assert_ne "" "$(dp_shim_calls "file://$DP_TMP/release/v.* match=file")" "the bootstrap downloaded the launcher"
[ -x "$cache/dev-proxy-$(dp_repo_version)-$(dp_platform | tr _ -)" ] || fail "the launcher is not in the cache"
echo "ok: the launcher is in the cache"
assert_line "$out" "Imported the settings of the container $DP_CONTAINER into $config" "import note"
assert_line "$out" "app.localhost" "the launcher lists the app"
file=$(cat "$config")
echo "$file"
assert_line "$file" "engine: $DP_ENGINE" "the engine of the container"
assert_line "$file" "http_port: $((10#$http))" "the HTTP port of the container"
assert_line "$file" "https_port: $((10#$https))" "the HTTPS port of the container"
