#!/usr/bin/env bash
# Unit test runner.
#
#   bash tests/unit/run.sh
#
# Runs every test_* function of every tests/unit/test_*.sh file. Each test runs
# in its own subshell with "set -e" and a new empty directory $UNIT_TMP. The
# test files can use the assertions of tests/lib/common.sh (fail, assert_*).
# Prints "PASS <file> <function>" or "FAIL <file> <function>" with the test's
# output; exits 1 if a test failed or no test was found.
# Runs on bash 3.2 (macOS /bin/bash).

set -u

unit_dir=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=tests/lib/common.sh
. "$unit_dir/../lib/common.sh"

log=$(mktemp "${TMPDIR:-/tmp}/dp-unit-log.XXXXXX")
trap 'rm -f "$log"' EXIT
failed=0
total=0

for file in "$unit_dir"/test_*.sh; do
	[ -f "$file" ] || continue
	# The test_* functions that this file defines.
	tests=$(
		# shellcheck source=/dev/null
		. "$file"
		declare -F | awk '$3 ~ /^test_/ { print $3 }'
	)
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
	echo "FAIL: no test_* functions in $unit_dir/test_*.sh"
	exit 1
fi
exit "$failed"
