# shellcheck shell=bash
# The vhost page groups hosts by Compose project: /vhosts.json has the project
# and the service of a host when its container has the Compose labels.

project=com.docker.compose.project
service=com.docker.compose.service

# Prints the /vhosts.json entry of <host> (keys sorted), or nothing.
_entry() { # <host>
	# shellcheck disable=SC2016 # $name is a jq variable
	dp_curl https localhost /vhosts.json |
		"$DP_ENGINE" exec -i "$DP_CONTAINER" jq -c -S --arg name "$1" '.[] | select(.name == $name)'
}

_expected() { # <host> [project] [service]
	printf '{"name":"%s"%s%s,"url":"%s"}' "$1" "${2:+,\"project\":\"$2\"}" "${3:+,\"service\":\"$3\"}" \
		"$(dp_url https "$1")"
}

dp_setup
dp_proxy_up

dp_start_app shop-api "api-shop.localhost, shop.test" -e VIRTUAL_PORT=80 --label $project=shop --label $service=api
dp_start_app blog-api api-blog.localhost -e VIRTUAL_PORT=80 --label $project=blog --label $service=api
dp_start_app plain plain.localhost -e VIRTUAL_PORT=80
dp_start_app no-service no-service.localhost -e VIRTUAL_PORT=80 --label $project=shop
for host in api-shop.localhost shop.test api-blog.localhost plain.localhost no-service.localhost; do
	dp_wait_route "$host"
done

assert_eq "$(_expected api-shop.localhost shop api)" "$(_entry api-shop.localhost)" "project and service"
assert_eq "$(_expected shop.test shop api)" "$(_entry shop.test)" "second name of the same container"
assert_eq "$(_expected api-blog.localhost blog api)" "$(_entry api-blog.localhost)" "same service in another project"
assert_eq "$(_expected plain.localhost)" "$(_entry plain.localhost)" "no labels: only name and url, as before"
assert_eq "$(_expected no-service.localhost shop)" "$(_entry no-service.localhost)" "project label without a service label"
assert_line "$(dp_exec /app/show-vhosts.sh --list)" "api-shop.localhost" "--list prints only the host names"

# One host, containers of two projects: always the first project by name, with
# the service of that project.
dp_start_app both-z both.localhost -e VIRTUAL_PORT=80 --label $project=zeta --label $service=aaa
dp_start_app both-a both.localhost -e VIRTUAL_PORT=80 --label $project=alpha --label $service=web
dp_wait_route both.localhost
for _ in $(seq 1 15); do
	[ "$(_entry both.localhost)" = "$(_expected both.localhost alpha web)" ] && break
	sleep 1
done
assert_eq "$(_expected both.localhost alpha web)" "$(_entry both.localhost)" "one host in two projects"

# A label is free text: it must not get into the nginx configuration as code.
evil=$'x"</b>\nreturn 418; }\n# \\ $host {{ . }}'
dp_start_app evil evil.localhost -e VIRTUAL_PORT=80 --label "$project=$evil" --label $service=api
dp_wait_route evil.localhost
assert_eq "$evil" "$(dp_curl https localhost /vhosts.json |
	"$DP_ENGINE" exec -i "$DP_CONTAINER" jq -r '.[] | select(.name == "evil.localhost") | .project')" \
	"special characters in a label"
dp_exec nginx -t || fail "nginx refuses the configuration"

# nginx refuses a comment line of 4096 bytes and more, and then no host gets
# its new configuration. The host with such a label has no project.
long=$(printf '%05000d' 0)
dp_start_app long long.localhost -e VIRTUAL_PORT=80 --label "$project=$long"
dp_wait_route long.localhost
assert_eq "$(_expected long.localhost)" "$(_entry long.localhost)" "a very long label is left out"

# The page uses the script with the group and icon rules.
assert_contains "$(dp_curl https localhost /)" 'src="/js/hosts.js"' "the page loads hosts.js"
assert_contains "$(dp_curl https localhost /js/hosts.js)" "function groupHosts(" "hosts.js is served"
