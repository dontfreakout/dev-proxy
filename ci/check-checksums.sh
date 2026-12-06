#!/usr/bin/env bash
# Compares the SHA-256 of the release binaries with the checksum lines of a bootstrap.
#
#   ci/check-checksums.sh [--if-changed <base bootstrap>] <bootstrap> <dir>
#
# <dir> holds dev-proxy-linux-amd64, dev-proxy-linux-arm64, dev-proxy-darwin-amd64
# and dev-proxy-darwin-arm64. The script reads the four SHA256_<os>_<arch>= lines
# that follow the first VERSION= line of <bootstrap> (as ci/check-version.sh
# --bootstrap does), checks all four binaries and exits 1 when one binary is
# missing, one line is wrong or one sum differs. It names every mismatch.
#
# With --if-changed (a pull request, <base bootstrap> is the file of the base
# branch) it checks only when the first VERSION= line or a SHA256_ line differs
# from the base. Between releases the sums are stale by design.

set -eu

die() {
	echo "check-checksums: $1" >&2
	exit 1
}

base=
if [ "${1-}" = "--if-changed" ]; then
	[ $# -ge 2 ] || die "--if-changed needs a file"
	base=$2
	shift 2
	[ -f "$base" ] || die "no file $base"
fi
[ $# -eq 2 ] || die "usage: check-checksums.sh [--if-changed <base bootstrap>] <bootstrap> <dir>"
bootstrap=$1
dir=$2
[ -f "$bootstrap" ] || die "no file $bootstrap"
[ -d "$dir" ] || die "no folder $dir"

# The release lines of a bootstrap: the first VERSION= line and every SHA256_ line.
release_lines() { # <file>
	grep -m 1 "VERSION=" "$1" || true
	grep '^SHA256_' "$1" || true
}

if [ -n "$base" ]; then
	if [ "$(release_lines "$base")" = "$(release_lines "$bootstrap")" ]; then
		echo "check-checksums: the version line and the checksum lines are unchanged: not checked"
		exit 0
	fi
	echo "check-checksums: the version line or a checksum line changed: checking the sums"
fi

sum() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1"
	else
		shasum -a 256 "$1"
	fi | cut -d ' ' -f 1
}

version_line=$(grep -n -m 1 "VERSION=" "$bootstrap" | cut -d : -f 1 || true)
[ -n "$version_line" ] || die "no VERSION= line in $bootstrap"

failed=0
i=0
for platform in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
	i=$((i + 1))
	line=$(sed -n "$((version_line + i))p" "$bootstrap")
	case "$line" in
	"SHA256_$platform="*) ;;
	*) die "$bootstrap: line $((version_line + i)) must be SHA256_$platform=<sha256>" ;;
	esac
	expected=${line#"SHA256_$platform="}
	file=$dir/dev-proxy-${platform%_*}-${platform#*_}
	[ -f "$file" ] || die "no binary $file"
	actual=$(sum "$file")
	if [ "$actual" = "$expected" ]; then
		echo "ok       $platform $actual"
	else
		echo "MISMATCH $platform: the bootstrap has $expected, the binary has $actual" >&2
		failed=1
	fi
done

if [ "$failed" -ne 0 ]; then
	die "the binaries differ from the checksums in $bootstrap (run make release-checksums and commit the result)"
fi
echo "check-checksums: ok"
