# shellcheck shell=bash
# Self-tests for tests/unit/run.sh (run by tests/unit/run.sh itself). Each test
# writes test files to a directory in $UNIT_TMP and runs the runner on it.

UNIT_RUNNER=$DP_REPO/tests/unit/run.sh

# Runs the runner (with this bash) on <dir>; sets $out and $status.
_run_runner() { # <dir>
	status=0
	out=$("$BASH" "$UNIT_RUNNER" "$1" 2>&1) || status=$?
}

# Writes test_good.sh with one passing test to <dir>.
_write_good_file() { # <dir>
	mkdir -p "$1"
	cat >"$1/test_good.sh" <<'EOF'
test_ok() { :; }
EOF
}

test_runner_reports_syntax_error() {
	local dir=$UNIT_TMP/tests out status
	_write_good_file "$dir"
	cat >"$dir/test_broken.sh" <<'EOF'
test_before_error() { :; }
if then
EOF
	_run_runner "$dir"
	assert_eq 1 "$status" "runner exit code"
	assert_contains "$out" "FAIL test_broken.sh: could not be sourced" "broken file reported"
	assert_contains "$out" "PASS test_good.sh test_ok" "other files still run"
	assert_not_contains "$out" "test_before_error" "no test of the broken file runs"
}

test_runner_reports_failing_command() {
	local dir=$UNIT_TMP/tests out status
	_write_good_file "$dir"
	cat >"$dir/test_broken.sh" <<'EOF'
test_before_error() { :; }
false
test_after_error() { :; }
EOF
	_run_runner "$dir"
	assert_eq 1 "$status" "runner exit code"
	assert_contains "$out" "FAIL test_broken.sh: could not be sourced" "broken file reported"
	assert_not_contains "$out" "test_before_error" "no test of the broken file runs"
}

test_runner_reports_unbound_variable() {
	local dir=$UNIT_TMP/tests out status
	_write_good_file "$dir"
	cat >"$dir/test_broken.sh" <<'EOF'
test_before_error() { :; }
value=$DP_UNIT_UNDEFINED_VARIABLE
EOF
	_run_runner "$dir"
	assert_eq 1 "$status" "runner exit code"
	assert_contains "$out" "FAIL test_broken.sh: could not be sourced" "broken file reported"
}

test_runner_passes_good_files() {
	local dir=$UNIT_TMP/tests out status
	_write_good_file "$dir"
	_run_runner "$dir"
	assert_eq 0 "$status" "runner exit code: $out"
	assert_eq "PASS test_good.sh test_ok" "$out" "runner output"
}
