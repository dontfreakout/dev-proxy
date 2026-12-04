#!/usr/bin/env bash
# Tag policy guard for CI.
#
#   ci/check-tags.sh REF < tags
#
# Reads image tags (one per line or comma-separated) from stdin. REF is the
# git tag, for example v1.3.0 or v1.3.0-dev.1. Fails when:
# - the list is empty;
# - a tag does not start with ghcr.io/ or docker.io/, or has no :tag part;
# - a docker.io tag does not end in :latest or :X.Y.Z (old start-proxy.sh
#   scripts break for good when Docker Hub has any other tag);
# - REF is a pre-release (contains "-") and a tag ends in :latest or starts
#   with docker.io/.
# Prints the reason and exits 1 on failure.

set -eu

[ $# -eq 1 ] || {
	echo "usage: $0 REF < tags" >&2
	exit 2
}
ref=$1
count=0
bad=0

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
		case "$tag" in
		docker.io/*)
			case "$suffix" in
			latest) ;;
			*[!0-9.]* | "" | .* | *. | *..* | *.*.*.*) complain "Docker Hub tag is not :latest or :X.Y.Z: $tag" ;;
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
[ "$bad" -eq 0 ] || exit 1
echo "check-tags: ok ($count tags for $ref)"
