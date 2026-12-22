# shellcheck shell=bash
# Unit tests for the JavaScript of the vhost page (run by tests/unit/run.sh).
# They need Node.js. Without it they are skipped, but never in CI.

test_vhost_page_hosts() {
	if ! command -v node >/dev/null 2>&1; then
		[ -z "${CI-}" ] || fail "node not found: CI must run the tests of the vhost page"
		echo "SKIP: node not found"
		return 0
	fi
	node "$DP_REPO/tests/unit/vhost_page_test.js" "$DP_REPO/src/html/js/hosts.js"
}
