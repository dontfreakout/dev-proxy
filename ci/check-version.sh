#!/usr/bin/env bash
# Version guard for CI.
#
#   ci/check-version.sh [--root DIR] [--file PATH] [--stable] [--bootstrap] [--tag REF]
#
# Reads the last LABEL version="X" from DIR/Dockerfile and the first line with VERSION= of
# DIR/start-proxy.sh (the way clients read it) (DIR defaults to the repository root).
# --file PATH names another script, relative to DIR (for example a copy of the
# bootstrap). Fails when the versions differ. With --stable it also
# fails when the version is not a plain X.Y.Z or when "bash -n" of the script
# fails. With --bootstrap it also fails unless the four lines SHA256_linux_amd64=,
# SHA256_linux_arm64=, SHA256_darwin_amd64= and SHA256_darwin_arm64= follow the
# first VERSION= line at once, in this order, with 64 lowercase hex characters
# each. The Go launcher parses the bootstrap in exactly this way: the order is a
# permanent contract. With --tag REF it also fails when REF is not v<version>.
# Prints the reason and exits 1 on failure.

set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
stable=
bootstrap=
file=start-proxy.sh
tag=

die() {
	echo "check-version: $1" >&2
	exit 1
}

while [ $# -gt 0 ]; do
	case "$1" in
	--root)
		[ $# -ge 2 ] || die "--root needs a directory"
		root=$2
		shift
		;;
	--file)
		[ $# -ge 2 ] || die "--file needs a path"
		file=$2
		shift
		;;
	--stable) stable=1 ;;
	--bootstrap) bootstrap=1 ;;
	--tag)
		[ $# -ge 2 ] || die "--tag needs a ref"
		tag=$2
		shift
		;;
	*) die "unknown argument: $1" ;;
	esac
	shift
done

[ -f "$root/Dockerfile" ] || die "no $root/Dockerfile"
[ -f "$root/$file" ] || die "no $root/$file"

# Docker uses the last LABEL of a name. Clients read the script version with
# exactly this parse: the first line that contains VERSION= (unanchored).
docker_version=$(grep '^LABEL version=' "$root/Dockerfile" | tail -n 1 | cut -d '"' -f 2 || true)
script_version=$(grep -m 1 "VERSION=" "$root/$file" | cut -d "=" -f 2 | tr -d '"' || true)

[ -n "$docker_version" ] || die "no LABEL version=\"X\" in $root/Dockerfile"
[ -n "$script_version" ] || die "no VERSION= line in $root/$file"
[ "$docker_version" = "$script_version" ] ||
	die "version mismatch: Dockerfile has $docker_version, $file has $script_version"

if [ -n "$stable" ]; then
	case "$docker_version" in
	*[!0123456789.]* | .* | *. | *..* | *.*.*.*) die "$docker_version is not a stable X.Y.Z version" ;;
	*.*.*) ;;
	*) die "$docker_version is not a stable X.Y.Z version" ;;
	esac
	bash -n "$root/$file" || die "bash -n $file failed"
fi

if [ -n "$bootstrap" ]; then
	version_line=$(grep -n -m 1 "VERSION=" "$root/$file" | cut -d : -f 1)
	i=0
	for platform in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
		i=$((i + 1))
		line=$(sed -n "$((version_line + i))p" "$root/$file")
		case "$line" in
		"SHA256_$platform="*) ;;
		*) die "$file: line $((version_line + i)) must be SHA256_$platform=<sha256> (right after the VERSION= line, in this order)" ;;
		esac
		sum=${line#"SHA256_$platform="}
		case "$sum" in
		*[!0123456789abcdef]*) die "$file: SHA256_$platform does not hold 64 lowercase hex characters" ;;
		esac
		[ "${#sum}" -eq 64 ] || die "$file: SHA256_$platform does not hold 64 lowercase hex characters"
	done
fi

if [ -n "$tag" ] && [ "$tag" != "v$docker_version" ]; then
	die "tag $tag does not match version $docker_version (expected v$docker_version)"
fi

echo "check-version: ok ($docker_version)"
