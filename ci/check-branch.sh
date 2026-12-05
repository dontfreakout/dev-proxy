#!/usr/bin/env bash
# Release branch guard for CI.
#
#   ci/check-branch.sh [--remote NAME] [--needs-master-ancestor] TAG
#
# Run it in a git clone that has the remote branches (fetch-depth 0). Passes
# when the commit of TAG is an ancestor of NAME/develop, or of
# NAME/release/X.Y.x, where X.Y comes from TAG (v1.3.2 and v1.3.2-dev.1 both
# map to release/1.3.x). NAME defaults to origin. Otherwise it names the
# allowed branches and exits 1.
# With --needs-master-ancestor it also fails unless NAME/master is an ancestor
# of the commit of TAG. Use it for a tag that gets :latest. The message names
# the release branch of the newest stable tag in master's history.

set -eu

remote=origin
need_master=
tag=

die() {
	echo "check-branch: $1" >&2
	exit 1
}

while [ $# -gt 0 ]; do
	case "$1" in
	--remote)
		[ $# -ge 2 ] || die "--remote needs a name"
		remote=$2
		shift
		;;
	--needs-master-ancestor) need_master=1 ;;
	-*) die "unknown argument: $1" ;;
	*)
		[ -z "$tag" ] || die "more than one tag: $tag and $1"
		tag=$1
		;;
	esac
	shift
done

[ -n "$tag" ] || die "usage: $0 [--remote NAME] [--needs-master-ancestor] TAG"

re='^v([0-9]+)\.([0-9]+)\.[0-9]+(-dev\.[0-9]+)?$'
[[ $tag =~ $re ]] || die "$tag is not vX.Y.Z or vX.Y.Z-dev.N"
release_branch="release/${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.x"

commit=$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}") || die "no tag $tag in this repository"

# Passes when the commit is an ancestor of the remote branch. A missing branch fails.
on_branch() { # <branch>
	git rev-parse --verify --quiet "refs/remotes/$remote/$1^{commit}" >/dev/null &&
		git merge-base --is-ancestor "$commit" "refs/remotes/$remote/$1"
}

if ! on_branch develop && ! on_branch "$release_branch"; then
	die "$tag is not on an allowed branch: tag only a commit of develop or $release_branch"
fi

if [ -n "$need_master" ]; then
	git rev-parse --verify --quiet "refs/remotes/$remote/master^{commit}" >/dev/null || die "no $remote/master branch"
	if ! git merge-base --is-ancestor "refs/remotes/$remote/master" "$commit"; then
		# The branch to merge is the one of the version that master points to
		# (the newest stable tag in master's history), not the one of TAG.
		master_tag=$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' --exclude 'v*-*' "refs/remotes/$remote/master" 2>/dev/null) || master_tag=
		if [[ $master_tag =~ $re ]]; then
			die "master is not an ancestor of $tag: merge release/${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.x into develop first"
		fi
		die "master is not an ancestor of $tag: merge the release branch that master points to into develop first"
	fi
fi

echo "check-branch: ok ($tag)"
