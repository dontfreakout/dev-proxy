#!/usr/bin/env bash
# Compares the SHA-256 of the release binaries with the checksum lines of a bootstrap.
#
#   ci/check-checksums.sh <bootstrap> <dir>
#
# <dir> holds dev-proxy-linux-amd64, dev-proxy-linux-arm64, dev-proxy-darwin-amd64
# and dev-proxy-darwin-arm64. The script reads the four SHA256_<os>_<arch>= lines
# that follow the first VERSION= line of <bootstrap> (as ci/check-version.sh
# --bootstrap does), checks all four binaries and exits 1 when one binary is
# missing, one line is wrong or one sum differs. It names every mismatch.

set -eu

die() {
	echo "check-checksums: $1" >&2
	exit 1
}

[ $# -eq 2 ] || die "usage: check-checksums.sh <bootstrap> <dir>"
bootstrap=$1
dir=$2
[ -f "$bootstrap" ] || die "no file $bootstrap"
[ -d "$dir" ] || die "no folder $dir"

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
