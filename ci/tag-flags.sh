#!/usr/bin/env bash
# Release flags for CI.
#
#   ci/tag-flags.sh TAG < version-tags
#
# Reads all version tags (one per line, vX.Y.Z or vX.Y.Z-dev.N) from stdin.
# Other names are ignored. TAG may or may not be in the list. Prints exactly
# two lines:
#   latest=true|false   true only for a stable TAG that is >= every stable tag
#   dev=true|false      true only when TAG is >= every tag (stable or dev)
# Order: X.Y.Z compares number by number. X.Y.Z-dev.N is lower than X.Y.Z.
# dev.N compares as a number (dev.10 is higher than dev.9).

set -eu

die() {
	echo "tag-flags: $1" >&2
	exit 1
}

[ $# -eq 1 ] || die "usage: $0 TAG < version-tags"

# Prints a sort key for vX.Y.Z or vX.Y.Z-dev.N. Prints nothing for any other name.
key() { # <tag>
	local re='^v([0-9]+)\.([0-9]+)\.([0-9]+)(-dev\.([0-9]+))?$'
	[[ $1 =~ $re ]] || return 0
	if [ -n "${BASH_REMATCH[4]}" ]; then
		printf '%09d%09d%09d0%09d\n' "$((10#${BASH_REMATCH[1]}))" "$((10#${BASH_REMATCH[2]}))" "$((10#${BASH_REMATCH[3]}))" "$((10#${BASH_REMATCH[5]}))"
	else
		printf '%09d%09d%09d1%09d\n' "$((10#${BASH_REMATCH[1]}))" "$((10#${BASH_REMATCH[2]}))" "$((10#${BASH_REMATCH[3]}))" 0
	fi
}

tag_key=$(key "$1")
[ -n "$tag_key" ] || die "$1 is not vX.Y.Z or vX.Y.Z-dev.N"
case "$1" in
*-*) stable_tag= ;;
*) stable_tag=1 ;;
esac

latest=false
dev=true
[ -z "$stable_tag" ] || latest=true

while IFS= read -r line || [ -n "$line" ]; do
	line=${line%$'\r'}
	k=$(key "$line")
	[ -n "$k" ] || continue
	if [[ $k > $tag_key ]]; then
		dev=false
		case "$line" in
		*-*) ;;
		*) latest=false ;;
		esac
	fi
done

echo "latest=$latest"
echo "dev=$dev"
