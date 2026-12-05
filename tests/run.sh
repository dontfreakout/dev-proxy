#!/usr/bin/env bash
# Integration test runner.
#
#   tests/run.sh [case ...]
#
# First it builds the Go launcher for this host with a new test signing key
# (dp_build_init; needs Go, see go.mod). Then it runs the named cases from
# tests/cases/ (default: all). start_and_route runs once for each script
# version in DP_SCRIPTS, with DP_LAUNCHER set to it. Each run gets its own
# shell (with "set -e"), so the dp_teardown trap of a case cleans up before
# the next run. Prints "PASS <case> [<script>]" or "FAIL <case> [<script>]"
# with the run's output; exits 1 if a run or the build failed.
# Settings (environment): see tests/lib/common.sh.

set -u

# shellcheck source=tests/lib/common.sh
. "$(dirname "$0")/lib/common.sh"

logs=$(mktemp -d)
DP_BUILD=$(mktemp -d "${TMPDIR:-/tmp}/dp-build.XXXXXX")
export DP_BUILD
trap 'rm -rf "$logs" "$DP_BUILD"' EXIT
failed=0

# Go downloads the toolchain of go.mod when the local one is older.
export GOTOOLCHAIN=${GOTOOLCHAIN:-auto}
if ! (dp_build_init) >"$logs/build.log" 2>&1; then
	echo "FAIL build of the launcher"
	sed 's/^/    /' "$logs/build.log"
	exit 1
fi

run_case() { # <case> [script version]
	local name=$1 launcher=${2:-$DP_LAUNCHER} label="$1${2:+ $2}"
	local file=$DP_REPO/tests/cases/$name.sh log=$logs/run.log

	if [ ! -f "$file" ]; then
		echo "FAIL $label: no file $file"
		failed=1
		return
	fi

	if DP_LAUNCHER=$launcher bash -ec '. "$1"; . "$2"' run-case \
		"$DP_REPO/tests/lib/common.sh" "$file" >"$log" 2>&1; then
		echo "PASS $label"
	else
		echo "FAIL $label"
		sed 's/^/    /' "$log"
		failed=1
	fi
}

cases=("$@")
if [ ${#cases[@]} -eq 0 ]; then
	for file in "$DP_REPO"/tests/cases/*.sh; do
		cases+=("$(basename "$file" .sh)")
	done
fi

for name in "${cases[@]}"; do
	if [ "$name" = start_and_route ]; then
		for script in $DP_SCRIPTS; do
			run_case "$name" "$script"
		done
	else
		run_case "$name"
	fi
done

exit "$failed"
