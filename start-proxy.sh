#!/usr/bin/env bash
# dev-proxy bootstrap (start-proxy.sh on master).
#
# It downloads the launcher binary of its own version once, checks the SHA-256,
# test-runs the binary, caches it and runs it. All other work is in the binary.
#
# FORMAT CONTRACT (permanent): the first line of this file that has the text
# "VERSION" followed by "=" is the version line. The four SHA256_<os>_<arch>
# lines follow it at once, in this order, with 64 lowercase hex characters each.
# Old scripts and the Go launcher (internal/update/bootstrap.go) read this file
# this way. "ci/check-version.sh --bootstrap" checks it. Do not use the version
# text with "=" in a line above the version line.
VERSION=1.3.0-dev.2
SHA256_linux_amd64=0000000000000000000000000000000000000000000000000000000000000000
SHA256_linux_arm64=0000000000000000000000000000000000000000000000000000000000000000
SHA256_darwin_amd64=0000000000000000000000000000000000000000000000000000000000000000
SHA256_darwin_arm64=0000000000000000000000000000000000000000000000000000000000000000
set -e

RELEASE_URL=${DEV_PROXY_TEST_RELEASE_URL:-https://github.com/dontfreakout/dev-proxy/releases/download}
OLD_SCRIPT_URL=https://raw.githubusercontent.com/dontfreakout/dev-proxy/v1.3.0/start-proxy.sh

# The path of this file. It is empty when bash reads the script from stdin
# ("curl ... | bash"). It must be read here: in a function bash gives $0 for stdin.
SELF=${BASH_SOURCE[0]-}

# Set by _ensure_binary: the platform, the cached binary and its release asset.
OS=
ARCH=
BIN=
ASSET_URL=

# Prints "<os> <arch>" (for example "linux amd64"), or a message and fails.
_platform() {
	local os arch
	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) os= ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) arch= ;;
	esac
	if [ -z "$os" ] || [ -z "$arch" ]; then
		echo "dev-proxy: unsupported platform $(uname -s) $(uname -m). Supported: Linux and macOS on amd64 (x86_64) and arm64 (aarch64)." >&2
		return 1
	fi
	echo "$os $arch"
}

_bin_path() { # <os> <arch>
	echo "${XDG_DATA_HOME:-$HOME/.local/share}/dev-proxy/bin/dev-proxy-$VERSION-$1-$2"
}

# Prints the SHA-256 of <file>.
_sha256() { # <file>
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	else
		shasum -a 256 "$1" | cut -d ' ' -f 1
	fi
}

# Prints the checksum of this version for the platform.
_expected_sum() { # <os> <arch>
	case "$1_$2" in
	linux_amd64) echo "$SHA256_linux_amd64" ;;
	linux_arm64) echo "$SHA256_linux_arm64" ;;
	darwin_amd64) echo "$SHA256_darwin_amd64" ;;
	darwin_arm64) echo "$SHA256_darwin_arm64" ;;
	esac
}

# True when <file> --version prints "dev-proxy version <VERSION>". Else prints one
# line and fails.
_test_run() { # <file>
	local got
	got=$("$1" --version 2>/dev/null) || got=
	if [ "$got" != "dev-proxy version $VERSION" ]; then
		echo "dev-proxy: test run failed for $ASSET_URL. It needs macOS 13 or newer, or Linux kernel 3.2 or newer. On an older system use the bash version 1.3.0: $OLD_SCRIPT_URL" >&2
		return 1
	fi
}

# Downloads the binary to a temporary file in the cache folder, checks it and
# moves it to $BIN. Any failure removes the temporary file and exits 1.
_download_binary() {
	local dir tmp expected actual f
	dir=$(dirname "$BIN")
	mkdir -p "$dir" || {
		echo "dev-proxy: cannot create the folder $dir" >&2
		exit 1
	}
	tmp=$(mktemp "$dir/.dev-proxy-download.XXXXXX") || {
		echo "dev-proxy: cannot write to the folder $dir" >&2
		exit 1
	}
	if ! curl -fsSL --connect-timeout 10 --max-time 600 -o "$tmp" "$ASSET_URL"; then
		rm -f "$tmp"
		echo "dev-proxy: download failed: $ASSET_URL" >&2
		exit 1
	fi
	expected=$(_expected_sum "$OS" "$ARCH")
	actual=$(_sha256 "$tmp") || actual=
	if [ -z "$actual" ] || [ "$actual" != "$expected" ]; then
		rm -f "$tmp"
		echo "dev-proxy: checksum mismatch for $ASSET_URL (expected $expected, got ${actual:-none})" >&2
		exit 1
	fi
	chmod 755 "$tmp"
	if ! _test_run "$tmp"; then
		rm -f "$tmp"
		exit 1
	fi
	if ! mv -f "$tmp" "$BIN"; then
		rm -f "$tmp"
		echo "dev-proxy: cannot move the binary to $BIN" >&2
		exit 1
	fi
	# Remove the binaries of other versions.
	for f in "$dir"/dev-proxy-*; do
		if [ -f "$f" ] && [ "$f" != "$BIN" ]; then
			rm -f "$f" || true
		fi
	done
}

# Sets OS, ARCH, BIN and ASSET_URL. Downloads the binary when it is not cached.
_ensure_binary() {
	local platform
	platform=$(_platform) || exit 1
	OS=${platform% *}
	ARCH=${platform#* }
	BIN=$(_bin_path "$OS" "$ARCH")
	ASSET_URL=$RELEASE_URL/v$VERSION/dev-proxy-$OS-$ARCH
	if [ ! -f "$BIN" ] || [ ! -x "$BIN" ]; then
		_download_binary
	fi
}

# Prints the path of this file, or nothing when it is not a file ("curl | bash").
_script_path() {
	local src=$SELF
	if [ -n "$src" ] && [ -f "$src" ]; then
		case "$src" in
		/*) ;;
		*) src=$PWD/${src#./} ;;
		esac
		echo "$src"
	fi
}

main() {
	local status=0
	_ensure_binary
	if [ "${1-}" = "--prepare-update" ]; then
		_test_run "$BIN" || exit 1
		"$BIN" "$@" || status=$?
		exit "$status"
	fi
	DEV_PROXY_SCRIPT=$(_script_path) exec "$BIN" "$@"
}

# Run main unless the file is sourced (unit tests). main runs when the script is
# executed, read from stdin ("curl ... | bash") or found through PATH
# ("bash dev-proxy"). "return" succeeds only in a function or a sourced file.
if ! (return 0 2>/dev/null); then
	main "$@"
fi
