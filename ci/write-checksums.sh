#!/usr/bin/env bash
# Writes the release checksums into a bootstrap.
#
#   ci/write-checksums.sh <bootstrap> <sums file>
#
# <sums file> has four lines "<os>_<arch> <sha256>" for linux_amd64, linux_arm64,
# darwin_amd64 and darwin_arm64, in this order. The script replaces the four lines
# after the first VERSION= line of <bootstrap> and keeps everything else
# byte-identical. It changes nothing and exits 1 unless the version is not empty,
# each sum has 64 lowercase hex characters, and each of the four lines to replace
# starts with SHA256_<os>_<arch>=.

set -eu

die() {
	echo "write-checksums: $1" >&2
	exit 1
}

[ $# -eq 2 ] || die "usage: write-checksums.sh <bootstrap> <sums file>"
bootstrap=$1
sums=$2
[ -f "$bootstrap" ] || die "no file $bootstrap"
[ -f "$sums" ] || die "no file $sums"

version=$(grep -m 1 "VERSION=" "$bootstrap" | cut -d = -f 2 | tr -d '"' || true)
[ -n "$version" ] || die "no version in $bootstrap"

# Checks the sums file and builds the awk arguments.
args=
i=0
for platform in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
	i=$((i + 1))
	line=$(sed -n "${i}p" "$sums")
	[ "${line%% *}" = "$platform" ] || die "line $i of $sums must start with $platform"
	sum=${line#* }
	case "$sum" in
	*[!0123456789abcdef]* | "") die "the sum of $platform is not 64 lowercase hex characters" ;;
	esac
	[ "${#sum}" -eq 64 ] || die "the sum of $platform is not 64 lowercase hex characters"
	args="$args -v s$i=$sum"
done
[ "$(grep -c . "$sums")" -eq 4 ] || die "$sums must have four lines"

tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

# shellcheck disable=SC2086 # the sums are hex words
awk $args '
BEGIN {
	split("linux_amd64 linux_arm64 darwin_amd64 darwin_arm64", k, " ")
	v[1] = s1; v[2] = s2; v[3] = s3; v[4] = s4
}
!seen && /VERSION=/ { seen = 1; at = NR; print; next }
seen && NR > at && NR <= at + 4 {
	key = "SHA256_" k[NR - at] "="
	if (substr($0, 1, length(key)) != key) {
		print "write-checksums: line " NR " must start with " key > "/dev/stderr"
		exit 1
	}
	print key v[NR - at]
	next
}
{ print }
END {
	if (!seen || NR < at + 4) {
		print "write-checksums: the file ends before the four checksum lines" > "/dev/stderr"
		exit 1
	}
}
' "$bootstrap" >"$tmp" || die "$bootstrap is not a bootstrap: not changed"

cat "$tmp" >"$bootstrap"
