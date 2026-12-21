# shellcheck shell=bash
# Unit tests for helpers of tests/lib/common.sh (run by tests/unit/run.sh).

# A fake engine $UNIT_TMP/engine for dp_dump_proxy. In the container, port 80
# (0x0050) listens on IPv4 and port 8443 (0x20FB) on IPv6 (state 0A). Port 443
# (0x01BB) does not listen: it has only a connection (state 01). The
# configuration on disk has "listen 443 ssl". The process list has one nginx
# worker, and the log has a color code and a per-worker nginx notice.
_fake_engine() {
	cat >"$UNIT_TMP/engine" <<'EOF'
#!/bin/sh
case "$1" in
inspect) echo "running started=2026-12-21T16:00:00Z restarts=0" ;;
exec)
	shift 2
	case "$*" in
	"cat /proc/net/tcp /proc/net/tcp6")
		echo "  sl  local_address rem_address   st"
		echo "   0: 00000000:0050 00000000:0000 0A"
		echo "   1: 0100007F:01BB 0100007F:9C40 01"
		echo "  sl  local_address                         remote_address                        st"
		echo "   0: 00000000000000000000000000000000:20FB 00000000000000000000000000000000:0000 0A"
		;;
	"nginx -T")
		echo "server {"
		echo "    listen 80;"
		echo "    listen 443 ssl;"
		;;
	"nginx -t") echo "nginx: configuration file /etc/nginx/nginx.conf test is successful" >&2 ;;
	ls*) echo "-rw-r--r-- 1 root root 9000 2026-12-21 16:00:01.000000000 +0000 default.conf" ;;
	esac
	;;
top)
	echo "PID CMD"
	echo "1 forego start -r"
	echo "44 nginx: master process nginx -g daemon off;"
	echo "153 nginx: worker process"
	;;
logs)
	printf '2026-12-21T16:00:02Z \033[0;33;1mdockergen.1 | notify-listener.sh: nginx -s reload failed\n'
	echo "2026-12-21T16:00:03Z nginx.1     | 2026/12/21 16:00:03 [notice] 70#70: exiting"
	echo "2026-12-21T16:00:03Z nginx.1     | 2026/12/21 16:00:03 [notice] 44#44: signal 1 (SIGHUP) received from 99, reconfiguring"
	;;
esac
EOF
	chmod +x "$UNIT_TMP/engine"
	DP_ENGINE=$UNIT_TMP/engine
	DP_CONTAINER=dp-test
}

test_dump_proxy_shows_the_state() {
	local out
	_fake_engine
	out=$(dp_dump_proxy 2>&1)
	assert_line "$out" "container: running started=2026-12-21T16:00:00Z restarts=0" "container state"
	assert_line "$out" "listening TCP ports in the container: 80 8443" "listening ports"
	assert_contains "$out" "listen 443 ssl;" "listen lines on disk"
	assert_contains "$out" "test is successful" "nginx -t"
	assert_contains "$out" "default.conf" "files"
	assert_contains "$out" "nginx: master process" "processes"
	assert_not_contains "$out" "nginx: worker process" "no worker lines"
	assert_line "$out" "nginx workers: 1" "worker count"
	assert_line "$out" "2026-12-21T16:00:02Z dockergen.1 | notify-listener.sh: nginx -s reload failed" "log line without color"
	assert_contains "$out" "SIGHUP) received from 99, reconfiguring" "reload notice"
	assert_not_contains "$out" "70#70: exiting" "no per-worker notice"
}

test_dump_proxy_writes_to_stderr_only() {
	_fake_engine
	assert_eq "" "$(dp_dump_proxy 2>/dev/null)" "stdout"
}

# Every engine call fails: the dump still ends with status 0 (the test runs
# with "set -e").
test_dump_proxy_never_fails() {
	# shellcheck disable=SC2034 # dp_dump_proxy reads both
	DP_ENGINE=false DP_CONTAINER=dp-test
	dp_dump_proxy 2>/dev/null
	assert_line "$(dp_dump_proxy 2>&1)" "listening TCP ports in the container: none" "no ports"
}

test_fail_proxy_dumps_and_fails() {
	local out status=0
	_fake_engine
	out=$(dp_fail_proxy "proxy down" 2>&1) || status=$?
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "listening TCP ports in the container: 80 8443" "dump"
	assert_line "$out" "FAIL: proxy down" "message"
}
