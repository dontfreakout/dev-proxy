# shellcheck shell=bash
# A container that another launcher created (the contract run command plus
# restart policy unless-stopped) under the configured name (the test default
# names stand for dev-proxy and proxy_network): the first launcher run imports
# its ports into the config file. A start with other port options keeps the
# container and the file as they are and prints a note.

# Ports that differ from the defaults, so that the import is visible.
: "${DP_HTTP_PORT:=18080}" "${DP_HTTPS_PORT:=18443}"

dp_setup
mkdir -p "$DP_CERTS"
"$DP_ENGINE" network create "$DP_NETWORK" >/dev/null
dp_start_image "$DP_IMAGE" --restart unless-stopped
config=$XDG_CONFIG_HOME/dev-proxy/config.yaml
[ ! -e "$config" ] || fail "a config file exists before the first launcher run"

out=$(DP_DEFAULT_NAMES=1 DP_HTTP_PORT='' DP_HTTPS_PORT='' dp_run_script new) || fail "the first launcher run failed: $out"
echo "$out"
assert_line "$out" "Imported the settings of the container $DP_CONTAINER into $config" "import note"
file=$(cat "$config")
echo "$file"
assert_line "$file" "engine: $DP_ENGINE" "the engine of the container"
assert_line "$file" "http_port: $DP_HTTP_PORT" "the HTTP port of the container"
assert_line "$file" "https_port: $DP_HTTPS_PORT" "the HTTPS port of the container"
assert_not_contains "$out" "Container $DP_CONTAINER uses ports" "no note: the file matches the container"

# Other port options on the existing container: a note, no change.
out=$(DP_DEFAULT_NAMES=1 DP_HTTP_PORT='' DP_HTTPS_PORT='' dp_run_script new start -s 19443) || fail "start -s 19443 failed: $out"
echo "$out"
assert_line "$out" "Container $DP_CONTAINER uses ports $DP_HTTP_PORT/$DP_HTTPS_PORT, the options ask for $DP_HTTP_PORT/19443: run '$DP_TMP/start-proxy-new.sh update' with these options to apply them." \
	"the mismatch note"
assert_not_contains "$out" "Imported" "no second import"
assert_eq "$file" "$(cat "$config")" "the config file is unchanged"
assert_line "$("$DP_ENGINE" inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$DP_CONTAINER")" \
	"HTTPS_PORT=$DP_HTTPS_PORT" "the container keeps its port"
dp_wait_proxy
