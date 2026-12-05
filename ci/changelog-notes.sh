#!/usr/bin/env bash
# Prints the CHANGELOG section of one version.
#
#   ci/changelog-notes.sh <version> [CHANGELOG file]
#
# Prints the lines after the heading "## <version>" up to the next line that
# starts with "## " (the heading itself is not printed; "### " lines stay).
# Leading and trailing empty lines are removed. Exits 1 with a message when the
# section is missing or empty.

set -eu

die() {
	echo "changelog-notes: $1" >&2
	exit 1
}

[ $# -ge 1 ] && [ $# -le 2 ] || die "usage: changelog-notes.sh <version> [CHANGELOG file]"
version=$1
file=${2:-$(cd "$(dirname "$0")/.." && pwd)/CHANGELOG.md}
[ -n "$version" ] || die "empty version"
[ -f "$file" ] || die "no file $file"

notes=$(awk -v h="## $version" '
	$0 == h { on = 1; next }
	on && /^## / { exit }
	on && /[^[:space:]]/ { for (; blank > 0; blank--) print ""; print; started = 1; next }
	on && started { blank++ }
' "$file")
[ -n "$notes" ] || die "no section '## $version' (or it is empty) in $file"
printf '%s\n' "$notes"
