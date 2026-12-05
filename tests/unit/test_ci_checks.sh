# shellcheck shell=bash
# Unit tests for ci/check-version.sh and ci/check-tags.sh (run by tests/unit/run.sh).

CHECK_VERSION=$DP_REPO/ci/check-version.sh
CHECK_TAGS=$DP_REPO/ci/check-tags.sh

# Makes a root folder with a Dockerfile label and a script version, and sets
# $T to it.
_mk_root() { # <dockerfile version> <script version>
	T=$UNIT_TMP/root
	mkdir -p "$T"
	printf 'FROM scratch\nLABEL version="%s"\n' "$1" >"$T/Dockerfile"
	printf '#!/usr/bin/env bash\nVERSION=%s\necho ok\n' "$2" >"$T/start-proxy.sh"
}

test_version_match() {
	local T
	_mk_root 1.3.0-dev.1 1.3.0-dev.1
	"$CHECK_VERSION" --root "$T"
	assert_eq 0 $? "exit code"
}

test_version_mismatch() {
	local T status=0 out
	_mk_root 1.2.12 1.2.9
	out=$("$CHECK_VERSION" --root "$T" 2>&1) || status=$?
	assert_ne 0 "$status" "exit code"
	assert_contains "$out" "1.2.12" "message names the Dockerfile version"
	assert_contains "$out" "1.2.9" "message names the script version"
}

test_stable_rejects_dev() {
	local T status=0
	_mk_root 1.3.0-dev.1 1.3.0-dev.1
	"$CHECK_VERSION" --root "$T" --stable >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_stable_accepts_plain_version() {
	local T
	_mk_root 1.3.0 1.3.0
	"$CHECK_VERSION" --root "$T" --stable
	assert_eq 0 $? "exit code"
}

test_stable_rejects_script_syntax_error() {
	local T status=0
	_mk_root 1.3.0 1.3.0
	echo 'if then' >>"$T/start-proxy.sh"
	"$CHECK_VERSION" --root "$T" --stable >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_tag_must_match() {
	local T status=0
	_mk_root 1.3.0 1.3.0
	"$CHECK_VERSION" --root "$T" --tag v1.3.1 >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
	"$CHECK_VERSION" --root "$T" --tag v1.3.0
	assert_eq 0 $? "exit code"
}

test_version_missing_file_fails() {
	local status=0
	mkdir "$UNIT_TMP/empty"
	"$CHECK_VERSION" --root "$UNIT_TMP/empty" >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_version_unknown_option_fails() {
	local status=0
	"$CHECK_VERSION" --nope >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

# Clients read the first line that contains VERSION= (not only at line start).
test_stable_rejects_version_in_comment_above() {
	local T status=0
	_mk_root 1.3.0 1.3.0
	printf '#!/usr/bin/env bash\n# Bump VERSION=next before release\nVERSION=1.3.0\n' >"$T/start-proxy.sh"
	"$CHECK_VERSION" --root "$T" --stable >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_stable_rejects_other_variable_above() {
	local T status=0
	_mk_root 1.3.0 1.3.0
	printf '#!/usr/bin/env bash\nIMAGE_VERSION=latest\nVERSION=1.3.0\n' >"$T/start-proxy.sh"
	"$CHECK_VERSION" --root "$T" --stable >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_version_reads_last_label() {
	local T status=0
	_mk_root 1.2.0 1.3.0
	printf 'FROM scratch\nLABEL version="1.2.0"\nLABEL version="1.3.0"\n' >"$T/Dockerfile"
	"$CHECK_VERSION" --root "$T"
	assert_eq 0 $? "exit code with the last label equal to the script version"
	printf 'FROM scratch\nLABEL version="1.3.0"\nLABEL version="1.2.0"\n' >"$T/Dockerfile"
	"$CHECK_VERSION" --root "$T" >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code when only the first label matches"
}

_tags_fail() { # <ref> <tags text>
	local status=0
	printf '%s\n' "$2" | "$CHECK_TAGS" "$1" >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code for: $2"
}

test_tags_registry_allowlist() {
	_tags_fail v1.3.0 'dontfreakout/dev-proxy:dev'
	_tags_fail v1.3.0 'index.docker.io/dontfreakout/dev-proxy:dev'
	_tags_fail v1.3.0 'registry.example.com/dontfreakout/dev-proxy:1.3.0'
	_tags_fail v1.3.0-dev.1 'dontfreakout/dev-proxy:1.3.0-dev.1'
}

test_tags_need_a_tag_part() {
	_tags_fail v1.3.0 'ghcr.io/dontfreakout/dev-proxy'
	_tags_fail v1.3.0 'docker.io/dontfreakout/dev-proxy'
}

test_tags_strip_carriage_return() {
	printf 'docker.io/dontfreakout/dev-proxy:1.3.0\r\ndocker.io/dontfreakout/dev-proxy:latest\r\nghcr.io/dontfreakout/dev-proxy:1.3.0\r\n' | "$CHECK_TAGS" v1.3.0
	assert_eq 0 $? "exit code"
	_tags_fail v1.3.0-dev.1 "$(printf 'ghcr.io/dontfreakout/dev-proxy:latest\r')"
}

test_tags_prerelease_ok() {
	printf 'ghcr.io/dontfreakout/dev-proxy:1.3.0-dev.1\nghcr.io/dontfreakout/dev-proxy:dev\n' | "$CHECK_TAGS" v1.3.0-dev.1
	assert_eq 0 $? "exit code"
}

test_tags_prerelease_no_latest() {
	local status=0
	printf 'ghcr.io/dontfreakout/dev-proxy:latest\n' | "$CHECK_TAGS" v1.3.0-dev.1 >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_tags_prerelease_no_dockerhub() {
	local status=0
	printf 'docker.io/dontfreakout/dev-proxy:1.3.0-dev.1\n' | "$CHECK_TAGS" v1.3.0-dev.1 >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_tags_dockerhub_no_dev() {
	local status=0
	printf 'docker.io/dontfreakout/dev-proxy:dev\n' | "$CHECK_TAGS" v1.3.0 >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_tags_stable_ok() {
	printf 'docker.io/dontfreakout/dev-proxy:1.3.0\ndocker.io/dontfreakout/dev-proxy:latest\nghcr.io/dontfreakout/dev-proxy:1.3.0\nghcr.io/dontfreakout/dev-proxy:latest\nghcr.io/dontfreakout/dev-proxy:dev\n' | "$CHECK_TAGS" v1.3.0
	assert_eq 0 $? "exit code"
}

# A stable release must reach Docker Hub: docker.io/<name>/dev-proxy with the
# version of the ref and with latest (old scripts pull latest from there).
test_tags_stable_needs_dockerhub_tags() {
	_tags_fail v1.3.0 "$(printf 'ghcr.io/dontfreakout/dev-proxy:1.3.0\nghcr.io/dontfreakout/dev-proxy:latest')"
	_tags_fail v1.3.0 "$(printf 'docker.io/dontfreakout/dev-proxy:1.3.0\nghcr.io/dontfreakout/dev-proxy:latest')"
	_tags_fail v1.3.0 "$(printf 'docker.io/dontfreakout/dev-proxy:latest\nghcr.io/dontfreakout/dev-proxy:1.3.0')"
	_tags_fail v1.3.0 "$(printf 'docker.io/dontfreakout/dev-proxy:1.2.9\ndocker.io/dontfreakout/dev-proxy:latest')"
	_tags_fail v1.3.0 "$(printf 'docker.io/dontfreakout/other:1.3.0\ndocker.io/dontfreakout/other:latest')"
	_tags_fail v1.3.0 "$(printf 'docker.io/dev-proxy:1.3.0\ndocker.io/dev-proxy:latest')"
}

# An empty secret gives "docker.io//dev-proxy": never push such a name.
test_tags_reject_empty_name_segment() {
	_tags_fail v1.3.0 "$(printf 'docker.io//dev-proxy:1.3.0\ndocker.io//dev-proxy:latest\nghcr.io/dontfreakout/dev-proxy:1.3.0')"
	_tags_fail v1.3.0 "$(printf 'docker.io/dontfreakout/dev-proxy:1.3.0\ndocker.io/dontfreakout/dev-proxy:latest\ndocker.io//dev-proxy:1.3.0')"
	_tags_fail v1.3.0-dev.1 'ghcr.io//dev-proxy:1.3.0-dev.1'
	_tags_fail v1.3.0-dev.1 'ghcr.io/dontfreakout/:1.3.0-dev.1'
}

test_tags_empty_fails() {
	local status=0
	printf '\n' | "$CHECK_TAGS" v1.3.0 >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_tags_comma_separated() {
	local status=0
	printf 'docker.io/dontfreakout/dev-proxy:1.3.0,docker.io/dontfreakout/dev-proxy:latest\n' | "$CHECK_TAGS" v1.3.0
	printf 'docker.io/dontfreakout/dev-proxy:1.3.0,docker.io/dontfreakout/dev-proxy:dev\n' | "$CHECK_TAGS" v1.3.0 >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_tags_dockerhub_no_prerelease_version() {
	local status=0
	printf 'docker.io/dontfreakout/dev-proxy:1.3.0-dev.1\n' | "$CHECK_TAGS" v1.3.0 >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_repo_versions_consistent() {
	"$CHECK_VERSION"
	assert_eq 0 $? "exit code"
}
