# shellcheck shell=bash
# First setup of the configured container (the test default names, no -c, no
# -n) without port options:
# - without a terminal the launcher asks nothing and takes the defaults;
# - in a terminal (a pseudo-terminal) it asks for the ports, reads the answers
#   from the terminal and writes them into the config file.

question="Which ports should the proxy use on this computer?"

# --- Run 1: no terminal ------------------------------------------------------
dp_setup
config=$XDG_CONFIG_HOME/dev-proxy/config.yaml
# The defaults of the launcher are the ports of _dp_port without DP_HTTP_PORT
# and DP_HTTPS_PORT (rootless Podman 8080/8443, else 80/443).
default_http=$(DP_HTTP_PORT='' _dp_port http)
default_https=$(DP_HTTPS_PORT='' _dp_port https)
if [ "$default_http/$default_https" = "$(_dp_port http)/$(_dp_port https)" ]; then
	# The defaults are the test ports: the proxy starts on them.
	out=$(DP_DEFAULT_NAMES=1 DP_HTTP_PORT='' DP_HTTPS_PORT='' dp_run_script new) ||
		fail "the first start without a terminal failed: $out"
	echo "$out"
	dp_wait_proxy
else
	# The test must not take the default ports (another proxy may use them).
	# A missing image stops the run before a port is taken: after the
	# settings are chosen and saved, at the creation of the container.
	status=0
	out=$(DEV_PROXY_IMAGE=localhost/dp-test-missing-image:none DP_DEFAULT_NAMES=1 DP_HTTP_PORT='' DP_HTTPS_PORT='' \
		dp_run_script new) || status=$?
	echo "$out"
	assert_eq 1 "$status" "the run stops at the missing image"
	assert_contains "$out" "cannot create the container $DP_CONTAINER" "the run stops at the creation of the container"
	echo "note: the test ports differ from the defaults, so the proxy does not start in this run"
	dp_assert_no_container "the guard of run 1"
fi
assert_not_contains "$out" "$question" "no port question without a terminal"
file=$(cat "$config") || fail "no config file after the first setup"
assert_line "$file" "http_port: $default_http" "the default HTTP port is saved"
assert_line "$file" "https_port: $default_https" "the default HTTPS port is saved"

# --- Run 2: in a terminal, with answers -------------------------------------
# The run uses a missing image: it checks the questions and saves the answers,
# and it binds no port (if the input were lost, it would take the suggestion).
dp_setup
config=$XDG_CONFIG_HOME/dev-proxy/config.yaml
http=$(_dp_port http)
https=$(_dp_port https)
# "x" is not a port: the launcher asks again, so the output shows that it read
# the answers (also when they equal the suggestion).
status=0
out=$(DEV_PROXY_IMAGE=localhost/dp-test-missing-image:none DP_TTY=1 \
	DP_TTY_INPUT=$(printf 'x\n%s\n%s\n' "$http" "$https") DP_DEFAULT_NAMES=1 DP_HTTP_PORT='' DP_HTTPS_PORT='' \
	dp_run_script new) || status=$?
echo "$out"
assert_eq 1 "$status" "the run in a terminal stops at the missing image"
assert_contains "$out" "$question" "the port question in a terminal"
assert_contains "$out" "Please type a port from 1 to 65535." "the launcher read the answer x"
dp_assert_no_container "the answers run"
file=$(cat "$config") || fail "no config file after the first setup"
echo "$file"
assert_line "$file" "http_port: $http" "the HTTP answer is saved"
assert_line "$file" "https_port: $https" "the HTTPS answer is saved"
assert_line "$file" "engine: $DP_ENGINE" "the engine is saved"

# --- Run 3: a start without a terminal uses the saved test ports --------------
out=$(DP_DEFAULT_NAMES=1 DP_HTTP_PORT='' DP_HTTPS_PORT='' dp_run_script new) ||
	fail "the start with the saved answers failed: $out"
echo "$out"
assert_not_contains "$out" "$question" "no port question without a terminal"
dp_wait_proxy
dp_start_app app app.localhost -e VIRTUAL_PORT=80
dp_wait_route app.localhost
assert_contains "$(dp_curl https app.localhost /)" "Host: app.localhost" "the proxy runs on the answered ports"
