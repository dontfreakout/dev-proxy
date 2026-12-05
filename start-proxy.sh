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
VERSION=1.4.0-dev.1
SHA256_linux_amd64=d9a59ad1d49a4a5e52a44fd100a927ad787f1afec27a3f117cf170fe17e4d975
SHA256_linux_arm64=e4d9a2bcda8039460cf31c377f3e6f61fa0f23173813f96b100916350fed8ada
SHA256_darwin_amd64=cb5d095509d579f5581175101da51ccac02780ae4e24eafef619aeef339629af
SHA256_darwin_arm64=b8a4878375b03945c63580446fd9e0bd360e58980556457df6235b5776fdc607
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
		echo "dev-proxy: unsupported platform $(uname -s) $(uname -m). Supported: Linux and macOS on amd64 (x86_64) and arm64 (aarch64). On another system use the bash version 1.3.0: $OLD_SCRIPT_URL" >&2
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
# line and fails. The line has the first error line of the run (for example
# "cannot execute binary file", or "Permission denied" on a noexec folder), else
# the output of the run.
_test_run() { # <file>
	local got reason
	got=$("$1" --version 2>/dev/null) || got=
	if [ "$got" != "dev-proxy version $VERSION" ]; then
		# Run it again for its stderr only. No temp file: the folder may be noexec or full.
		reason=$("$1" --version 2>&1 >/dev/null | sed -n 1p) || reason=
		if [ -z "$reason" ]; then
			reason="it printed '$(printf '%s\n' "$got" | sed -n 1p)'"
		fi
		echo "dev-proxy: test run failed for $ASSET_URL: $reason. It may need macOS 13 or newer, or Linux kernel 3.2 or newer. On an older system use the bash version 1.3.0: $OLD_SCRIPT_URL" >&2
		return 1
	fi
}

# The temporary download file. The signal trap and _download_fail remove it.
TMP_FILE=

# Removes the temporary file, clears the signal trap, prints the failed step and
# the manual steps (two lines) and exits 1.
_download_fail() { # <message>
	rm -f "$TMP_FILE"
	trap - INT TERM HUP
	echo "dev-proxy: $1 (asset $ASSET_URL)" >&2
	echo "dev-proxy: to install it by hand, download $ASSET_URL, check that its SHA-256 is $(_expected_sum "$OS" "$ARCH"), save it as $BIN and make it executable (chmod +x). Or use the bash version 1.3.0: $OLD_SCRIPT_URL" >&2
	exit 1
}

# Downloads the binary to a temporary file in the cache folder, checks it and
# moves it to $BIN. Any failure removes the temporary file and exits 1. A stop
# signal (INT, TERM, HUP) also removes it and exits 130.
_download_binary() {
	local dir expected actual f
	dir=$(dirname "$BIN")
	echo "Downloading dev-proxy $VERSION for $OS/$ARCH (first run of this version) ..." >&2
	mkdir -p "$dir" 2>/dev/null || _download_fail "cannot create the folder $dir"
	TMP_FILE=$(mktemp "$dir/.dev-proxy-download.XXXXXX" 2>/dev/null) || _download_fail "cannot write to the folder $dir"
	trap 'rm -f "$TMP_FILE"; exit 130' INT TERM HUP
	curl -fsSL --connect-timeout 10 --max-time 600 -o "$TMP_FILE" "$ASSET_URL" || _download_fail "download failed"
	expected=$(_expected_sum "$OS" "$ARCH")
	actual=$(_sha256 "$TMP_FILE") || actual=
	if [ -z "$actual" ] || [ "$actual" != "$expected" ]; then
		_download_fail "checksum mismatch (expected $expected, got ${actual:-none})"
	fi
	chmod 755 "$TMP_FILE" 2>/dev/null || _download_fail "cannot make the binary executable"
	if ! _test_run "$TMP_FILE"; then
		rm -f "$TMP_FILE"
		trap - INT TERM HUP
		exit 1
	fi
	mv -f "$TMP_FILE" "$BIN" 2>/dev/null || _download_fail "cannot move the binary to $BIN"
	trap - INT TERM HUP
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
