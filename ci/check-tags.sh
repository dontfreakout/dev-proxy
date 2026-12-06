#!/usr/bin/env bash
# Tag policy guard for CI.
#
#   ci/check-tags.sh REF [--latest yes|no] [--dev yes|no] < tags
#
# Reads image tags (one per line or comma-separated) from stdin. REF is the
# git tag, for example v1.3.0 or v1.3.0-dev.1. Fails when:
# - the list is empty;
# - a tag does not start with ghcr.io/ or docker.io/, or has no :tag part;
# - a part of the image name is empty (docker.io//dev-proxy:1.3.0, as with an
#   empty secret);
# - a docker.io tag does not end in :latest or :X.Y.Z (old start-proxy.sh
#   scripts break for good when Docker Hub has any other tag);
# - REF is a pre-release (contains "-") and a tag ends in :latest or starts
#   with docker.io/;
# - REF is a stable release (vX.Y.Z) and the list has no
#   docker.io/<name>/dev-proxy:X.Y.Z or no docker.io/<name>/dev-proxy:latest
#   (old scripts pull latest from Docker Hub).
# With --latest yes the stable rule above applies (it is the default). With
# --latest no, no tag may end in :latest.
# With --dev yes, the list must have ghcr.io/<name>/dev-proxy:dev. With
# --dev no, no tag may end in :dev. Without --dev, :dev is not checked.
# Prints the reason and exits 1 on failure.

set -eu

usage() {
	echo "usage: $0 REF [--latest yes|no] [--dev yes|no] < tags" >&2
	exit 2
}
[ $# -ge 1 ] || usage
ref=$1
shift
latest_mode=yes
dev_mode=
while [ $# -gt 0 ]; do
	[ $# -ge 2 ] || usage
	case "$1:$2" in
	--latest:yes | --latest:no) latest_mode=$2 ;;
	--dev:yes | --dev:no) dev_mode=$2 ;;
	*) usage ;;
	esac
	shift 2
done
version=${ref#v}
count=0
bad=0
hub_version=0
hub_latest=0
ghcr_dev=0

complain() {
	echo "check-tags: $1" >&2
	bad=1
}

while IFS= read -r line || [ -n "$line" ]; do
	for tag in $(echo "$line" | tr -d '\r' | tr ',' ' '); do
		count=$((count + 1))
		suffix=${tag##*:}
		case "$tag" in
		ghcr.io/* | docker.io/*) ;;
		*) complain "registry is not ghcr.io or docker.io (an implicit Docker Hub name is not allowed): $tag" ;;
		esac
		case "${tag##*/}" in
		*:?*) ;;
		*) complain "tag has no :tag part: $tag" ;;
		esac
		case "/${tag%:*}/" in
		*//*) complain "image name has an empty part: $tag" ;;
		esac
		# docker.io/<name>/dev-proxy:<suffix> with one non-empty <name>
		case "${tag%:*}" in
		docker.io/*/dev-proxy)
			name=${tag#docker.io/}
			name=${name%%/dev-proxy:*}
			case "$name" in
			"" | */*) ;;
			*)
				[ "$suffix" != "$version" ] || hub_version=1
				[ "$suffix" != latest ] || hub_latest=1
				;;
			esac
			;;
		esac
		case "$tag" in
		ghcr.io/*/dev-proxy:dev) ghcr_dev=1 ;;
		esac
		[ "$latest_mode" != no ] || [ "$suffix" != latest ] || complain "this release must not get :latest: $tag"
		[ "$dev_mode" != no ] || [ "$suffix" != dev ] || complain "this release must not get :dev: $tag"
		case "$tag" in
		docker.io/*)
			case "$suffix" in
			latest) ;;
			*[!0123456789.]* | "" | .* | *. | *..* | *.*.*.*) complain "Docker Hub tag is not :latest or :X.Y.Z: $tag" ;;
			*.*.*) ;;
			*) complain "Docker Hub tag is not :latest or :X.Y.Z: $tag" ;;
			esac
			;;
		esac
		case "$ref" in
		*-*)
			[ "$suffix" != latest ] || complain "pre-release $ref must not get :latest: $tag"
			case "$tag" in
			docker.io/*) complain "pre-release $ref must not go to Docker Hub: $tag" ;;
			esac
			;;
		esac
	done
done

[ "$count" -gt 0 ] || complain "the tag list is empty"
case "$ref" in
*-*) ;;
*)
	[ "$hub_version" -eq 1 ] || complain "stable $ref needs the Docker Hub tag docker.io/<name>/dev-proxy:$version"
	[ "$latest_mode" = no ] || [ "$hub_latest" -eq 1 ] || complain "stable $ref needs the Docker Hub tag docker.io/<name>/dev-proxy:latest"
	;;
esac
[ "$dev_mode" != yes ] || [ "$ghcr_dev" -eq 1 ] || complain "$ref needs the tag ghcr.io/<name>/dev-proxy:dev"
[ "$bad" -eq 0 ] || exit 1
echo "check-tags: ok ($count tags for $ref)"
