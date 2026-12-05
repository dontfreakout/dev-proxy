#!/usr/bin/env bash
# Checks the launcher binaries of a published GitHub release.
#
#   ci/check-release-assets.sh vX.Y.Z [base URL]
#
# Downloads dev-proxy-linux-amd64, dev-proxy-linux-arm64, dev-proxy-darwin-amd64
# and dev-proxy-darwin-arm64 from <base URL>/vX.Y.Z/ (default: the GitHub
# releases of dontfreakout/dev-proxy) with "curl -fsSL", and compares their
# SHA-256 with the SHA256_<os>_<arch>= lines of start-proxy.sh at the tag
# ("git show vX.Y.Z:start-proxy.sh": run it in a clone that has the tag).
# Prints one line per asset. Exits 1 when the tag or its start-proxy.sh is
# wrong, a download fails or a sum differs.
#
# Run it before master moves to the tag: master then serves a bootstrap whose
# binaries exist and match.

set -eu

die() {
	echo "check-release-assets: $1" >&2
	exit 1
}

[ $# -ge 1 ] && [ $# -le 2 ] || die "usage: check-release-assets.sh vX.Y.Z [base URL]"
tag=$1
base=${2:-https://github.com/dontfreakout/dev-proxy/releases/download}
base=${base%/}
case "$tag" in
v[0-9]*.[0-9]*.[0-9]*) ;;
*) die "the tag must look like vX.Y.Z: $tag" ;;
esac

git rev-parse -q --verify "refs/tags/$tag" >/dev/null || die "no tag $tag in this clone (run git fetch --tags)"
script=$(git show "$tag:start-proxy.sh" 2>/dev/null) || die "no start-proxy.sh at $tag"
version=$(printf '%s\n' "$script" | grep -m 1 "VERSION=" | cut -d = -f 2 | tr -d '"' || true)
[ "v$version" = "$tag" ] || die "start-proxy.sh at $tag has the version ${version:-none}, not ${tag#v}"
version_line=$(printf '%s\n' "$script" | grep -n -m 1 "VERSION=" | cut -d : -f 1)

sum() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1"
	else
		shasum -a 256 "$1"
	fi | cut -d ' ' -f 1
}

tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

failed=0
i=0
for platform in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
	i=$((i + 1))
	asset=dev-proxy-${platform%_*}-${platform#*_}
	url=$base/$tag/$asset
	line=$(printf '%s\n' "$script" | sed -n "$((version_line + i))p")
	case "$line" in
	"SHA256_$platform="*) expected=${line#"SHA256_$platform="} ;;
	*)
		echo "FAIL     $asset: start-proxy.sh at $tag has no SHA256_$platform= line in line $((version_line + i))"
		failed=1
		continue
		;;
	esac
	if ! curl -fsSL --connect-timeout 10 --max-time 600 -o "$tmp" "$url"; then
		echo "FAIL     $asset: the download of $url failed"
		failed=1
		continue
	fi
	actual=$(sum "$tmp")
	if [ "$actual" = "$expected" ]; then
		echo "ok       $asset $actual"
	else
		echo "MISMATCH $asset: start-proxy.sh at $tag has $expected, the release asset has $actual"
		failed=1
	fi
done

if [ "$failed" -ne 0 ]; then
	die "the release assets of $tag do not match start-proxy.sh at the tag: do not move master to $tag"
fi
echo "check-release-assets: ok"
