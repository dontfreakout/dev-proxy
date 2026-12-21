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

CHECK_BRANCH=$DP_REPO/ci/check-branch.sh
TAG_FLAGS=$DP_REPO/ci/tag-flags.sh

_flags() { # <ref> <tag>...: prints the output of tag-flags.sh for the tags
	local ref=$1
	shift
	printf '%s\n' "$@" | "$TAG_FLAGS" "$ref"
}

test_tag_flags_highest_stable() {
	assert_eq "latest=true
dev=false" "$(_flags v1.3.1 v1.2.12 v1.3.0 v1.4.0-dev.1)" "flags"
}

test_tag_flags_older_line() {
	assert_eq "latest=false
dev=false" "$(_flags v1.3.1 v1.3.0 v1.4.0)" "flags"
}

test_tag_flags_prerelease_highest() {
	assert_eq "latest=false
dev=true" "$(_flags v1.4.0-dev.1 v1.3.0)" "flags"
}

test_tag_flags_prerelease_older_line() {
	assert_eq "latest=false
dev=false" "$(_flags v1.3.1-dev.1 v1.3.0 v1.4.0-dev.2)" "flags"
}

test_tag_flags_stable_after_its_dev() {
	assert_eq "latest=true
dev=true" "$(_flags v1.4.0 v1.4.0-dev.3 v1.3.0)" "flags"
}

test_tag_flags_numeric_dev_order() {
	assert_eq "latest=false
dev=false" "$(_flags v1.4.0-dev.9 v1.4.0-dev.10)" "flags"
	assert_eq "latest=false
dev=true" "$(_flags v1.4.0-dev.10 v1.4.0-dev.9)" "flags"
}

test_tag_flags_ignores_other_names() {
	assert_eq "latest=true
dev=true" "$(_flags v1.3.0 latest foo v1.3.0 v1.3.0-rc1 v1.3)" "flags"
}

test_tag_flags_numeric_version_order() {
	assert_eq "latest=false
dev=false" "$(_flags v1.9.0 v1.10.0)" "flags"
}

# Makes $UNIT_TMP/work with a bare remote "origin". Branches: master (m1),
# develop (m1 d1), release/1.3.x (m1 r1), feature/x (m1 f1). Sets $W. Git
# does not read the user's config here.
_mk_repo() {
	export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
	export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
	export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
	W=$UNIT_TMP/work
	git init -q --bare "$UNIT_TMP/remote.git"
	git init -q "$W"
	cd "$W" || return 1
	git remote add origin "$UNIT_TMP/remote.git"
	git checkout -q -b master
	git commit -q --allow-empty -m m1
	local b
	for b in develop release/1.3.x feature/x; do
		git checkout -q -b "$b" master
		git commit -q --allow-empty -m "c-$b"
	done
	git push -q origin master develop release/1.3.x feature/x
	git fetch -q origin
}

_branch_status() { # <args...>: runs check-branch in $W, sets $status and $out
	status=0
	out=$("$CHECK_BRANCH" "$@" 2>&1) || status=$?
}

test_check_branch_develop_ok() {
	_mk_repo
	git tag v1.4.0-dev.1 develop
	"$CHECK_BRANCH" v1.4.0-dev.1
}

test_check_branch_release_ok() {
	_mk_repo
	git tag v1.3.1 release/1.3.x
	git tag v1.3.2-dev.1 release/1.3.x
	"$CHECK_BRANCH" v1.3.1
	"$CHECK_BRANCH" v1.3.2-dev.1
}

test_check_branch_wrong_release_fails() {
	local status out
	_mk_repo
	git tag v1.4.1 release/1.3.x
	_branch_status v1.4.1
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "develop" "message"
	assert_contains "$out" "release/1.4.x" "message"
}

test_check_branch_other_branch_fails() {
	local status out
	_mk_repo
	git tag v1.3.5 feature/x
	_branch_status v1.3.5
	assert_eq 1 "$status" "exit code"
}

test_check_branch_custom_remote() {
	_mk_repo
	git remote rename origin up
	git tag v1.4.0 develop
	"$CHECK_BRANCH" --remote up v1.4.0
}

test_check_branch_master_ancestor_ok() {
	_mk_repo
	git tag v1.4.0 develop
	"$CHECK_BRANCH" --needs-master-ancestor v1.4.0
}

test_check_branch_master_not_ancestor_fails() {
	local status out
	_mk_repo
	git tag v1.3.1 release/1.3.x
	git tag v1.3.0 master
	git checkout -q master
	git commit -q --allow-empty -m m2
	git push -q origin master
	_branch_status --needs-master-ancestor v1.3.1
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "master is not an ancestor of v1.3.1: merge release/1.3.x into develop first" "message"
}

# The tag is on develop, master is at a stable tag of an older line: the
# message names the branch of that line, not the one of the new tag.
test_check_branch_master_not_ancestor_names_master_line() {
	local status out
	_mk_repo
	git tag v1.2.9 master
	git push -q origin v1.2.9
	git checkout -q master
	git commit -q --allow-empty -m m2
	git tag v1.3.0
	git push -q origin master
	git tag v1.4.0 develop
	_branch_status --needs-master-ancestor v1.4.0
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "master is not an ancestor of v1.4.0: merge release/1.3.x into develop first" "message"
	assert_not_contains "$out" "release/1.4.x" "no branch of the tag"
}

test_check_branch_master_not_ancestor_without_stable_tag() {
	local status out
	_mk_repo
	git tag v1.4.0 develop
	git checkout -q master
	git commit -q --allow-empty -m m2
	git push -q origin master
	_branch_status --needs-master-ancestor v1.4.0
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "master is not an ancestor of v1.4.0: merge the release branch that master points to into develop first" "message"
}

test_check_branch_annotated_tag_ok() {
	_mk_repo
	git tag -a v1.4.0-dev.1 -m "pre-release" develop
	"$CHECK_BRANCH" v1.4.0-dev.1
}

test_tags_latest_yes_flag() {
	local status=0
	printf 'docker.io/dontfreakout/dev-proxy:1.3.1\ndocker.io/dontfreakout/dev-proxy:latest\nghcr.io/dontfreakout/dev-proxy:1.3.1\nghcr.io/dontfreakout/dev-proxy:latest\n' |
		"$CHECK_TAGS" v1.3.1 --latest yes >/dev/null
	printf 'ghcr.io/dontfreakout/dev-proxy:1.3.1\nghcr.io/dontfreakout/dev-proxy:latest\n' |
		"$CHECK_TAGS" v1.3.1 --latest yes >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code without docker.io latest"
}

test_tags_no_latest_flag_rejects_latest() {
	local status=0
	printf 'docker.io/dontfreakout/dev-proxy:1.3.1\ndocker.io/dontfreakout/dev-proxy:latest\n' |
		"$CHECK_TAGS" v1.3.1 --latest no >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
	status=0
	printf 'docker.io/dontfreakout/dev-proxy:1.3.1\nghcr.io/dontfreakout/dev-proxy:latest\n' |
		"$CHECK_TAGS" v1.3.1 --latest no >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code for ghcr latest"
}

test_tags_no_latest_flag_stable_ok() {
	printf 'docker.io/dontfreakout/dev-proxy:1.3.1\nghcr.io/dontfreakout/dev-proxy:1.3.1\n' |
		"$CHECK_TAGS" v1.3.1 --latest no >/dev/null
}

test_tags_dev_flag_requires_dev() {
	local status=0
	printf 'ghcr.io/dontfreakout/dev-proxy:1.4.0-dev.1\n' |
		"$CHECK_TAGS" v1.4.0-dev.1 --dev yes >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
	printf 'ghcr.io/dontfreakout/dev-proxy:1.4.0-dev.1\nghcr.io/dontfreakout/dev-proxy:dev\n' |
		"$CHECK_TAGS" v1.4.0-dev.1 --dev yes >/dev/null
}

test_tags_no_dev_flag_rejects_dev() {
	local status=0
	printf 'ghcr.io/dontfreakout/dev-proxy:1.3.1-dev.1\nghcr.io/dontfreakout/dev-proxy:dev\n' |
		"$CHECK_TAGS" v1.3.1-dev.1 --dev no >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

test_tags_flags_invalid_value_fails() {
	local status=0
	printf 'ghcr.io/dontfreakout/dev-proxy:1.4.0-dev.1\n' |
		"$CHECK_TAGS" v1.4.0-dev.1 --dev maybe >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code"
}

# Writes a bootstrap in $T/start-proxy.sh. <lines> are the checksum lines.
_mk_bootstrap() { # <version> <lines>
	_mk_root "$1" "$1"
	printf '#!/usr/bin/env bash\nVERSION=%s\n%s\necho ok\n' "$1" "$2" >"$T/start-proxy.sh"
}

_ZERO=0000000000000000000000000000000000000000000000000000000000000000
_GOOD_SUMS="SHA256_linux_amd64=$_ZERO
SHA256_linux_arm64=$_ZERO
SHA256_darwin_amd64=$_ZERO
SHA256_darwin_arm64=$_ZERO"

test_version_bootstrap_needs_checksums() {
	local T status=0
	_mk_bootstrap 1.3.0 "$_GOOD_SUMS"
	"$CHECK_VERSION" --root "$T" --bootstrap >/dev/null
	assert_eq 0 $? "exit code with four checksum lines"
	_mk_bootstrap 1.3.0 "SHA256_linux_amd64=$_ZERO"
	"$CHECK_VERSION" --root "$T" --bootstrap >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code with one checksum line"
	status=0
	_mk_root 1.3.0 1.3.0
	"$CHECK_VERSION" --root "$T" --bootstrap >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code without checksum lines"
	# Without --bootstrap the lines do not matter.
	"$CHECK_VERSION" --root "$T" >/dev/null
	assert_eq 0 $? "exit code without the option"
}

test_version_bootstrap_rejects_bad_hex() {
	local T status bad
	for bad in "${_ZERO}0" "${_ZERO%0}" "${_ZERO%00}AB" "${_ZERO%00}zz" "\"$_ZERO\""; do
		status=0
		_mk_bootstrap 1.3.0 "SHA256_linux_amd64=$_ZERO
SHA256_linux_arm64=$_ZERO
SHA256_darwin_amd64=$_ZERO
SHA256_darwin_arm64=$bad"
		"$CHECK_VERSION" --root "$T" --bootstrap >/dev/null 2>&1 || status=$?
		assert_ne 0 "$status" "exit code for: $bad"
	done
}

test_version_bootstrap_rejects_wrong_order() {
	local T status=0
	_mk_bootstrap 1.3.0 "SHA256_linux_arm64=$_ZERO
SHA256_linux_amd64=$_ZERO
SHA256_darwin_amd64=$_ZERO
SHA256_darwin_arm64=$_ZERO"
	"$CHECK_VERSION" --root "$T" --bootstrap >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code with swapped lines"
	status=0
	_mk_root 1.3.0 1.3.0
	printf '#!/usr/bin/env bash\nVERSION=1.3.0\nX=1\n%s\n' "$_GOOD_SUMS" >"$T/start-proxy.sh"
	"$CHECK_VERSION" --root "$T" --bootstrap >/dev/null 2>&1 || status=$?
	assert_ne 0 "$status" "exit code with a line between"
}

test_version_bootstrap_file_option() {
	local T
	_mk_root 1.3.0 1.3.0
	mkdir "$T/launcher"
	printf '#!/usr/bin/env bash\nVERSION=1.3.0\n%s\n' "$_GOOD_SUMS" >"$T/launcher/bootstrap.sh"
	"$CHECK_VERSION" --root "$T" --bootstrap --file launcher/bootstrap.sh >/dev/null
	assert_eq 0 $? "exit code with --file"
}

WRITE_SUMS=$DP_REPO/ci/write-checksums.sh
_H1=1111111111111111111111111111111111111111111111111111111111111111
_H2=2222222222222222222222222222222222222222222222222222222222222222
_H3=3333333333333333333333333333333333333333333333333333333333333333
_H4=4444444444444444444444444444444444444444444444444444444444444444

# Writes $UNIT_TMP/sums with four sums; the fourth is $1.
_mk_sums() { # <fourth sum>
	printf 'linux_amd64 %s\nlinux_arm64 %s\ndarwin_amd64 %s\ndarwin_arm64 %s\n' "$_H1" "$_H2" "$_H3" "$1" >"$UNIT_TMP/sums"
}

test_write_checksums_changes_only_the_four_lines() {
	local T
	_mk_bootstrap 1.3.0 "$_GOOD_SUMS"
	_mk_sums "$_H4"
	"$WRITE_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/sums"
	assert_eq "#!/usr/bin/env bash
VERSION=1.3.0
SHA256_linux_amd64=$_H1
SHA256_linux_arm64=$_H2
SHA256_darwin_amd64=$_H3
SHA256_darwin_arm64=$_H4
echo ok" "$(cat "$T/start-proxy.sh")" "file"
	"$CHECK_VERSION" --root "$T" --bootstrap >/dev/null
	assert_eq 0 $? "result is a valid bootstrap"
}

test_write_checksums_rejects_the_bash_script() {
	local T status=0
	_mk_root 1.3.0 1.3.0
	printf '#!/usr/bin/env bash\nVERSION=1.3.0\nNETWORK_NAME=a\nCONTAINER_NAME=b\nCONFIG_DIR=c\nUSER_ID=d\nrest\n' >"$T/start-proxy.sh"
	cp "$T/start-proxy.sh" "$UNIT_TMP/before"
	_mk_sums "$_H4"
	"$WRITE_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/sums" >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code"
	cmp "$UNIT_TMP/before" "$T/start-proxy.sh"
	assert_eq 0 $? "file is unchanged"
}

test_write_checksums_rejects_a_line_between_and_a_short_file() {
	local T status=0
	_mk_root 1.3.0 1.3.0
	_mk_sums "$_H4"
	printf '#!/usr/bin/env bash\nVERSION=1.3.0\nX=1\n%s\n' "$_GOOD_SUMS" >"$T/start-proxy.sh"
	cp "$T/start-proxy.sh" "$UNIT_TMP/before"
	"$WRITE_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/sums" >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code with a line between"
	cmp "$UNIT_TMP/before" "$T/start-proxy.sh"
	assert_eq 0 $? "file is unchanged"
	status=0
	printf '#!/usr/bin/env bash\nVERSION=1.3.0\nSHA256_linux_amd64=%s\n' "$_ZERO" >"$T/start-proxy.sh"
	"$WRITE_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/sums" >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code with a short file"
}

test_write_checksums_rejects_bad_sums() {
	local T status bad
	_mk_bootstrap 1.3.0 "$_GOOD_SUMS"
	cp "$T/start-proxy.sh" "$UNIT_TMP/before"
	for bad in "" "${_H4}0" "${_H4%4}" "${_H4%44}AB" "${_H4%44}zz"; do
		status=0
		_mk_sums "$bad"
		"$WRITE_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/sums" >/dev/null 2>&1 || status=$?
		assert_eq 1 "$status" "exit code for the sum: $bad"
		cmp "$UNIT_TMP/before" "$T/start-proxy.sh"
		assert_eq 0 $? "file is unchanged"
	done
}

test_write_checksums_rejects_missing_version() {
	local T status=0
	_mk_root 1.3.0 1.3.0
	printf '#!/usr/bin/env bash\necho hi\n' >"$T/start-proxy.sh"
	_mk_sums "$_H4"
	"$WRITE_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/sums" >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code"
}

CHECK_SUMS=$DP_REPO/ci/check-checksums.sh
CHANGELOG_NOTES=$DP_REPO/ci/changelog-notes.sh

# Makes four fake binaries in $UNIT_TMP/bins and a bootstrap in $T/start-proxy.sh
# with their sums. The sum of the file $1 (an asset suffix such as darwin-arm64)
# is replaced by zeros when $1 is not empty.
_mk_bins() { # [asset suffix to falsify]
	local p sum lines=
	mkdir -p "$UNIT_TMP/bins"
	for p in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64; do
		echo "binary $p" >"$UNIT_TMP/bins/dev-proxy-$p"
		if command -v sha256sum >/dev/null 2>&1; then
			sum=$(sha256sum "$UNIT_TMP/bins/dev-proxy-$p" | cut -d ' ' -f 1)
		else
			sum=$(shasum -a 256 "$UNIT_TMP/bins/dev-proxy-$p" | cut -d ' ' -f 1)
		fi
		[ "$p" != "${1-}" ] || sum=$_ZERO
		lines="$lines${lines:+
}SHA256_${p%-*}_${p#*-}=$sum"
	done
	_mk_bootstrap 1.4.0-dev.1 "$lines"
}

test_check_checksums_accepts_matching_binaries() {
	local T out
	_mk_bins
	out=$("$CHECK_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/bins")
	assert_contains "$out" "check-checksums: ok" "message"
}

test_check_checksums_names_the_mismatch() {
	local T status=0 out
	_mk_bins darwin-arm64
	out=$("$CHECK_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/bins" 2>&1) || status=$?
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "MISMATCH darwin_arm64" "names the platform"
	assert_contains "$out" "$_ZERO" "shows the expected sum"
	case "$out" in
	*"MISMATCH linux_amd64"*) fail "a matching platform is reported as a mismatch" ;;
	esac
}

test_check_checksums_fails_for_placeholder_sums() {
	local T status=0 out
	_mk_bootstrap 1.4.0-dev.1 "$_GOOD_SUMS"
	_mk_bins linux-amd64
	_mk_bootstrap 1.4.0-dev.1 "$_GOOD_SUMS"
	out=$("$CHECK_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/bins" 2>&1) || status=$?
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "make release-checksums" "hint"
}

test_check_checksums_fails_for_a_missing_binary() {
	local T status=0 out
	_mk_bins
	rm "$UNIT_TMP/bins/dev-proxy-linux-arm64"
	out=$("$CHECK_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/bins" 2>&1) || status=$?
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "dev-proxy-linux-arm64" "names the file"
}

test_check_checksums_fails_for_a_bad_bootstrap() {
	local T status=0
	_mk_bins
	printf '#!/usr/bin/env bash\nVERSION=1.3.0\nNETWORK_NAME=a\n' >"$T/start-proxy.sh"
	"$CHECK_SUMS" "$T/start-proxy.sh" "$UNIT_TMP/bins" >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code"
	status=0
	"$CHECK_SUMS" "$T/start-proxy.sh" >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code without a folder"
}

# --if-changed <base>: a pull request checks the sums only when it changes the
# version line or a checksum line of start-proxy.sh (between releases the sums
# are stale by design).
test_check_checksums_if_changed_skips_unchanged_lines() {
	local T status=0 out
	_mk_bins darwin-arm64
	cp "$T/start-proxy.sh" "$UNIT_TMP/base.sh"
	echo "# another change" >>"$T/start-proxy.sh"
	out=$("$CHECK_SUMS" --if-changed "$UNIT_TMP/base.sh" "$T/start-proxy.sh" "$UNIT_TMP/bins" 2>&1) || status=$?
	assert_eq 0 "$status" "exit code: $out"
	assert_contains "$out" "not checked" "message"
}

test_check_checksums_if_changed_checks_a_changed_sum_line() {
	local T status=0 out
	_mk_bins
	sed 's/^SHA256_linux_arm64=.*/SHA256_linux_arm64='"$_ZERO"'/' "$T/start-proxy.sh" >"$UNIT_TMP/base.sh"
	out=$("$CHECK_SUMS" --if-changed "$UNIT_TMP/base.sh" "$T/start-proxy.sh" "$UNIT_TMP/bins" 2>&1) || status=$?
	assert_eq 0 "$status" "exit code: $out"
	assert_contains "$out" "check-checksums: ok" "the sums were checked"
	# The changed lines are wrong: the check fails.
	_mk_bins darwin-arm64
	sed 's/^SHA256_linux_arm64=.*/SHA256_linux_arm64='"$_ZERO"'/' "$T/start-proxy.sh" >"$UNIT_TMP/base.sh"
	status=0
	out=$("$CHECK_SUMS" --if-changed "$UNIT_TMP/base.sh" "$T/start-proxy.sh" "$UNIT_TMP/bins" 2>&1) || status=$?
	assert_eq 1 "$status" "exit code with a wrong sum"
	assert_contains "$out" "MISMATCH darwin_arm64" "names the platform"
}

test_check_checksums_if_changed_checks_a_changed_version() {
	local T status=0 out
	_mk_bins darwin-arm64
	sed 's/^VERSION=.*/VERSION=1.3.9/' "$T/start-proxy.sh" >"$UNIT_TMP/base.sh"
	out=$("$CHECK_SUMS" --if-changed "$UNIT_TMP/base.sh" "$T/start-proxy.sh" "$UNIT_TMP/bins" 2>&1) || status=$?
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "MISMATCH darwin_arm64" "the sums were checked"
	# A base without checksum lines (the bash script): checked.
	printf '#!/usr/bin/env bash\nVERSION=1.4.0-dev.1\necho old\n' >"$UNIT_TMP/base.sh"
	status=0
	out=$("$CHECK_SUMS" --if-changed "$UNIT_TMP/base.sh" "$T/start-proxy.sh" "$UNIT_TMP/bins" 2>&1) || status=$?
	assert_eq 1 "$status" "exit code for a base without checksum lines"
	status=0
	"$CHECK_SUMS" --if-changed "$UNIT_TMP/missing.sh" "$T/start-proxy.sh" "$UNIT_TMP/bins" >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code for a missing base"
}

_mk_changelog() {
	printf '# Changelog\n\n## 1.4.0\nStable.\n\n### Fixes\n- a\n\n\n## 1.4.0-dev.2\nSecond.\n## 1.4.0-dev.1\nFirst.\n\n- one\n' >"$UNIT_TMP/CHANGELOG.md"
}

test_changelog_notes_extracts_one_section() {
	_mk_changelog
	assert_eq "Stable.

### Fixes
- a" "$("$CHANGELOG_NOTES" 1.4.0 "$UNIT_TMP/CHANGELOG.md")" "stable section"
	assert_eq "Second." "$("$CHANGELOG_NOTES" 1.4.0-dev.2 "$UNIT_TMP/CHANGELOG.md")" "section without blank lines"
	assert_eq "First.

- one" "$("$CHANGELOG_NOTES" 1.4.0-dev.1 "$UNIT_TMP/CHANGELOG.md")" "last section"
}

test_changelog_notes_fails_without_a_section() {
	local status=0 out
	_mk_changelog
	out=$("$CHANGELOG_NOTES" 1.4 "$UNIT_TMP/CHANGELOG.md" 2>&1) || status=$?
	assert_eq 1 "$status" "exit code for a prefix of a version"
	assert_contains "$out" "no section" "message"
	status=0
	printf '## 2.0.0\n\n## 2.0.1\nx\n' >"$UNIT_TMP/empty.md"
	"$CHANGELOG_NOTES" 2.0.0 "$UNIT_TMP/empty.md" >/dev/null 2>&1 || status=$?
	assert_eq 1 "$status" "exit code for an empty section"
}

# The real CHANGELOG.md has an entry for the version of start-proxy.sh: the
# release workflow takes the notes of that entry.
test_changelog_notes_of_the_real_changelog() {
	local version
	version=$(grep -m 1 '^VERSION=' "$DP_REPO/start-proxy.sh" | cut -d = -f 2)
	"$CHANGELOG_NOTES" "$version" >/dev/null
	assert_eq 0 $? "exit code"
}

CHECK_ASSETS=$DP_REPO/ci/check-release-assets.sh

# Makes a git repo $W with start-proxy.sh of version 1.4.0 and the sums of four
# fake binaries, tagged v1.4.0, and the release folder $UNIT_TMP/rel/v1.4.0 with
# these binaries (the base URL file://$UNIT_TMP/rel). Sets $W and $REL.
_mk_release() {
	local T
	export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
	export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
	export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
	_mk_bins
	W=$UNIT_TMP/work
	REL=$UNIT_TMP/rel
	mkdir -p "$REL/v1.4.0"
	cp "$UNIT_TMP"/bins/dev-proxy-* "$REL/v1.4.0/"
	git init -q "$W"
	sed 's/^VERSION=.*/VERSION=1.4.0/' "$T/start-proxy.sh" >"$W/start-proxy.sh"
	cd "$W" || return 1
	git add start-proxy.sh
	git commit -q -m release
	git tag v1.4.0
}

_assets_status() { # <args...>: runs check-release-assets in $W, sets $status and $out
	status=0
	out=$("$CHECK_ASSETS" "$@" 2>&1) || status=$?
}

test_check_release_assets_accepts_matching_assets() {
	local W REL status out
	_mk_release
	_assets_status v1.4.0 "file://$REL"
	assert_eq 0 "$status" "exit code: $out"
	assert_eq 4 "$(printf '%s\n' "$out" | grep -c '^ok ')" "one ok line per asset"
	assert_contains "$out" "ok       dev-proxy-darwin-arm64 " "names the asset"
	assert_contains "$out" "check-release-assets: ok" "result"
}

test_check_release_assets_names_a_changed_asset() {
	local W REL status out
	_mk_release
	echo changed >>"$REL/v1.4.0/dev-proxy-linux-arm64"
	_assets_status v1.4.0 "file://$REL"
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "MISMATCH dev-proxy-linux-arm64" "names the asset"
	assert_eq 3 "$(printf '%s\n' "$out" | grep -c '^ok ')" "the other assets are checked"
	assert_contains "$out" "do not move master" "hint"
}

test_check_release_assets_names_a_missing_asset() {
	local W REL status out
	_mk_release
	rm "$REL/v1.4.0/dev-proxy-darwin-amd64"
	_assets_status v1.4.0 "file://$REL"
	assert_eq 1 "$status" "exit code"
	assert_contains "$out" "FAIL     dev-proxy-darwin-amd64: the download of file://$REL/v1.4.0/dev-proxy-darwin-amd64 failed" "names the download"
	assert_eq 3 "$(printf '%s\n' "$out" | grep -c '^ok ')" "the other assets are checked"
}

test_check_release_assets_needs_the_tag_and_its_bootstrap() {
	local W REL status out
	_mk_release
	_assets_status v1.4.1 "file://$REL"
	assert_eq 1 "$status" "exit code for a missing tag"
	assert_contains "$out" "no tag v1.4.1" "message"
	# The tag must match the version of its start-proxy.sh.
	sed -i.bak 's/^VERSION=.*/VERSION=1.4.2/' start-proxy.sh
	git commit -q -am other
	git tag v1.4.3
	_assets_status v1.4.3 "file://$REL"
	assert_eq 1 "$status" "exit code for a version mismatch"
	assert_contains "$out" "1.4.2" "names the version"
	# A tag without the checksum lines (a bash script).
	printf '#!/usr/bin/env bash\nVERSION=1.4.4\necho old\n' >start-proxy.sh
	git commit -q -am bash
	git tag v1.4.4
	mkdir -p "$REL/v1.4.4"
	cp "$REL"/v1.4.0/dev-proxy-* "$REL/v1.4.4/"
	_assets_status v1.4.4 "file://$REL"
	assert_eq 1 "$status" "exit code without checksum lines"
	assert_contains "$out" "no SHA256_linux_amd64= line" "message"
	_assets_status
	assert_eq 1 "$status" "exit code without arguments"
	_assets_status 1.4.0
	assert_eq 1 "$status" "exit code for a tag without v"
}
