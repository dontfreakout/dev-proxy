#!/usr/bin/env bash
# Unit test runner.
#
#   bash tests/unit/run.sh [dir]
#
# Runs every test_* function of every test_*.sh file in <dir> (default: the
# directory of this runner, tests/unit). Each test runs in its own subshell
# with "set -e" and a new empty directory $UNIT_TMP. The test files can use the
# assertions of tests/lib/common.sh (fail, assert_*).
# Prints "PASS <file> <function>" or "FAIL <file> <function>" with the test's
# output, and "FAIL <file>: could not be sourced" when a file has a syntax
# error or a command of it fails while it is sourced (then none of its tests
# run). Exits 1 if a test or a file failed or no test was found.
# Runs on bash 3.2 (macOS /bin/bash).

set -u

runner_dir=$(cd "$(dirname "$0")" && pwd)
test_dir=$(cd "${1:-$runner_dir}" && pwd) || exit 1
# shellcheck source=tests/lib/common.sh
. "$runner_dir/../lib/common.sh"

log=$(mktemp "${TMPDIR:-/tmp}/dp-unit-log.XXXXXX")
trap 'rm -f "$log"' EXIT
failed=0
total=0

for file in "$test_dir"/test_*.sh; do
	[ -f "$file" ] || continue
	# The test_* functions that this file defines. Sourcing runs with "set -e",
	# as in the tests, and sends all output of the file to the log.
	tests=$(
		exec 2>"$log"
		set -e
		# shellcheck source=/dev/null
		. "$file" >&2
		declare -F | awk '$3 ~ /^test_/ { print $3 }'
	)
	status=$?
	if [ "$status" -ne 0 ]; then
		total=$((total + 1))
		echo "FAIL $(basename "$file"): could not be sourced"
		sed 's/^/    /' "$log"
		failed=1
		continue
	fi
	for test in $tests; do
		total=$((total + 1))
		UNIT_TMP=$(mktemp -d "${TMPDIR:-/tmp}/dp-unit.XXXXXX")
		(
			set -e
			# shellcheck source=/dev/null
			. "$file"
			"$test"
		) >"$log" 2>&1
		status=$?
		rm -rf "$UNIT_TMP"
		if [ "$status" -eq 0 ]; then
			echo "PASS $(basename "$file") $test"
		else
			echo "FAIL $(basename "$file") $test"
			sed 's/^/    /' "$log"
			failed=1
		fi
	done
done

if [ "$total" -eq 0 ]; then
	echo "FAIL: no test_* functions in $test_dir/test_*.sh"
	exit 1
fi
exit "$failed"
