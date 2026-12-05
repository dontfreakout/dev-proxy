#!/usr/bin/env bash
# Version guard for CI.
#
#   ci/check-version.sh [--root DIR] [--stable] [--tag REF]
#
# Reads the last LABEL version="X" from DIR/Dockerfile and the first line with VERSION= of
# DIR/start-proxy.sh (the way clients read it) (DIR defaults to the repository root). Fails when they
# differ. With --stable it also fails when the version is not a plain X.Y.Z
# or when "bash -n start-proxy.sh" fails. With --tag REF it also fails when
# REF is not v<version>. Prints the reason and exits 1 on failure.

set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
stable=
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
	--stable) stable=1 ;;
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
[ -f "$root/start-proxy.sh" ] || die "no $root/start-proxy.sh"

# Docker uses the last LABEL of a name. Clients read the script version with
# exactly this parse: the first line that contains VERSION= (unanchored).
docker_version=$(grep '^LABEL version=' "$root/Dockerfile" | tail -n 1 | cut -d '"' -f 2 || true)
script_version=$(grep -m 1 "VERSION=" "$root/start-proxy.sh" | cut -d "=" -f 2 | tr -d '"' || true)

[ -n "$docker_version" ] || die "no LABEL version=\"X\" in $root/Dockerfile"
[ -n "$script_version" ] || die "no VERSION= line in $root/start-proxy.sh"
[ "$docker_version" = "$script_version" ] ||
	die "version mismatch: Dockerfile has $docker_version, start-proxy.sh has $script_version"

if [ -n "$stable" ]; then
	case "$docker_version" in
	*[!0-9.]* | .* | *. | *..* | *.*.*.*) die "$docker_version is not a stable X.Y.Z version" ;;
	*.*.*) ;;
	*) die "$docker_version is not a stable X.Y.Z version" ;;
	esac
	bash -n "$root/start-proxy.sh" || die "bash -n start-proxy.sh failed"
fi

if [ -n "$tag" ] && [ "$tag" != "v$docker_version" ]; then
	die "tag $tag does not match version $docker_version (expected v$docker_version)"
fi

echo "check-version: ok ($docker_version)"
