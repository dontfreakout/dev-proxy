package update

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dontfreakout/dev-proxy/internal/versions"
)

// Platforms are the <os>_<arch> keys of the bootstrap checksum lines, in
// the order of the lines.
var Platforms = []string{"linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64"}

// Bootstrap is a launcher bootstrap (start-proxy.sh on master or in a
// release): its version and the SHA-256 of the release binaries of that
// version.
type Bootstrap struct {
	Version string
	// Checksums maps "<os>_<arch>" (Platforms) to 64 lowercase hex characters.
	Checksums map[string]string
	// Raw is the file as downloaded.
	Raw []byte
}

// ParseBootstrap reads a bootstrap. The first line that contains VERSION=
// holds the version (parsed like bash: the second "=" field, quotes
// removed); it must be X.Y.Z or X.Y.Z-dev.N. The next four lines must be
// SHA256_linux_amd64=, SHA256_linux_arm64=, SHA256_darwin_amd64= and
// SHA256_darwin_arm64=, in this order, each with 64 lowercase hex
// characters (quotes removed). Anything else is not a bootstrap: an HTML
// page, or an old bash launcher without checksum lines.
func ParseBootstrap(b []byte) (Bootstrap, error) {
	lines := strings.Split(string(b), "\n")
	at := -1
	for i, l := range lines {
		if strings.Contains(l, "VERSION=") {
			at = i
			break
		}
	}
	if at < 0 {
		return Bootstrap{}, errors.New("not a launcher bootstrap: no VERSION= line")
	}
	v := ScriptVersion(lines[at])
	if !IsReleaseVersion(v) {
		return Bootstrap{}, fmt.Errorf("not a launcher bootstrap: the version %q is not X.Y.Z or X.Y.Z-dev.N", v)
	}
	sums := make(map[string]string, len(Platforms))
	for i, p := range Platforms {
		key := "SHA256_" + p + "="
		n := at + 1 + i
		if n >= len(lines) || !strings.HasPrefix(lines[n], key) {
			return Bootstrap{}, fmt.Errorf("not a launcher bootstrap: no %s line after the VERSION= line", key)
		}
		sum := strings.ReplaceAll(strings.TrimPrefix(lines[n], key), `"`, "")
		if !isSHA256Hex(sum) {
			return Bootstrap{}, fmt.Errorf("not a launcher bootstrap: %s does not hold 64 lowercase hex characters", key)
		}
		sums[p] = sum
	}
	return Bootstrap{Version: v, Checksums: sums, Raw: b}, nil
}

// IsReleaseVersion reports whether v is the version of a release: X.Y.Z or
// the pre-release X.Y.Z-dev.N.
func IsReleaseVersion(v string) bool {
	base, pre, isPre := strings.Cut(v, "-")
	if !versions.IsPlain(base) {
		return false
	}
	if !isPre {
		return true
	}
	n, ok := strings.CutPrefix(pre, "dev.")
	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}

func isSHA256Hex(s string) bool {
	return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
}
