package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dontfreakout/dev-proxy/internal/testhooks"
	"github.com/dontfreakout/dev-proxy/internal/versions"
)

// ReleaseURL is the download base of the release assets:
// <ReleaseURL>/v<VERSION>/<asset>.
const ReleaseURL = "https://github.com/dontfreakout/dev-proxy/releases/download"

const (
	masterTimeout  = 10 * time.Second // bash: curl --max-time 10
	sigTimeout     = 10 * time.Second
	binaryTimeout  = 10 * time.Minute
	testRunTimeout = 30 * time.Second
	maxBinary      = 256 << 20
	maxSig         = 4 << 10
)

// SelfUpdateOptions is the input of SelfUpdate.
type SelfUpdateOptions struct {
	HTTP  *http.Client // nil: DownloadClient(Hooks)
	Hooks testhooks.Hooks
	// Own is the version of the running launcher.
	Own string
	// Script is the bootstrap file to replace (DEV_PROXY_SCRIPT).
	Script string
	// CacheDir is the binary cache folder,
	// ${XDG_DATA_HOME:-$HOME/.local/share}/dev-proxy/bin.
	CacheDir     string
	GOOS, GOARCH string
	Out, Err     io.Writer
}

// SelfUpdateResult is the outcome of SelfUpdate.
type SelfUpdateResult struct {
	// Installed: a newer version is in place (binary and script).
	Installed bool
	// Version is the version of master ("" when master was not read).
	Version string
}

// ErrInterrupted is the error of a SelfUpdate stopped by SIGINT or
// SIGTERM. Nothing was changed.
var ErrInterrupted = errors.New("interrupted")

var errSyntax = errors.New("the new script has a syntax error")

var errNotAFile = errors.New("the script is not a file")

// SelfUpdate replaces the launcher by the version of master when that
// version is newer than o.Own:
//
//  1. Download master's bootstrap. Not newer (also a -dev version against
//     the same stable): nothing to do.
//  2. Download the release binary for o.GOOS/o.GOARCH and its .sig. The
//     SHA-256 must match the bootstrap, and a release key must verify the
//     signature.
//  3. Write the binary to a temp file in o.CacheDir, test-run it (it must
//     print "dev-proxy version <new>") and rename it into place.
//  4. Write the bootstrap to a temp file next to o.Script and rename it
//     over o.Script.
//
// Any failure keeps every old file and removes the temp files. SelfUpdate
// prints its outcome (to o.Out, failures to o.Err); the error only tells
// the caller that it failed.
func SelfUpdate(ctx context.Context, o SelfUpdateOptions) (SelfUpdateResult, error) {
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Err == nil {
		o.Err = io.Discard
	}
	if o.Script == "" {
		fmt.Fprintln(o.Err, "Could not update the script: dev-proxy was not started from a script file.")
		return SelfUpdateResult{}, errNotAFile
	}
	if !isFile(o.Script) {
		fmt.Fprintf(o.Err, "Could not update the script: %s is not a file.\n", o.Script)
		return SelfUpdateResult{}, errNotAFile
	}
	// Ctrl-C cancels the work instead of ending the process, so that the
	// temp files go away.
	sctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	res, err := selfUpdate(sctx, o)
	if err != nil {
		if ctx.Err() == nil && sctx.Err() != nil {
			err = fmt.Errorf("%w: %w", ErrInterrupted, err)
		}
		fmt.Fprintf(o.Err, "self-update: %v\n", err)
		fmt.Fprintf(o.Err, "Could not update the script: kept version %s.\n", o.Own)
		return res, err
	}
	return res, nil
}

// selfUpdateClient is o.HTTP, or the download client.
func selfUpdateClient(o SelfUpdateOptions) *http.Client {
	if o.HTTP != nil {
		return o.HTTP
	}
	return DownloadClient(o.Hooks)
}

func selfUpdate(ctx context.Context, o SelfUpdateOptions) (SelfUpdateResult, error) {
	c := selfUpdateClient(o)
	masterURL := ScriptURL
	if o.Hooks.ScriptURL != "" {
		masterURL = o.Hooks.ScriptURL
	}
	body, err := download(ctx, c, masterURL, masterTimeout, maxBody)
	if err != nil {
		return SelfUpdateResult{}, fmt.Errorf("cannot download %s: %w", masterURL, err)
	}
	v := ScriptVersion(string(body))
	if !IsReleaseVersion(v) {
		return SelfUpdateResult{}, fmt.Errorf("%s has no VERSION=X.Y.Z line", masterURL)
	}
	res := SelfUpdateResult{Version: v}
	if versions.Compare(v, o.Own) <= 0 {
		fmt.Fprintf(o.Out, "Script is up to date (version %s).\n", o.Own)
		return res, nil
	}

	b, err := ParseBootstrap(body)
	if err != nil {
		return res, fmt.Errorf("%s: %w", masterURL, err)
	}
	want, ok := b.Checksums[o.GOOS+"_"+o.GOARCH]
	if !ok {
		return res, fmt.Errorf("version %s has no binary for %s/%s", v, o.GOOS, o.GOARCH)
	}
	binURL := assetURL(o.Hooks.ReleaseURL, v, "dev-proxy-"+o.GOOS+"-"+o.GOARCH)
	bin, err := download(ctx, c, binURL, binaryTimeout, maxBinary)
	if err != nil {
		return res, fmt.Errorf("cannot download %s: %w", binURL, err)
	}
	sig, err := download(ctx, c, binURL+".sig", sigTimeout, maxSig)
	if err != nil {
		return res, fmt.Errorf("cannot download %s.sig: %w", binURL, err)
	}
	if sum := sha256.Sum256(bin); hex.EncodeToString(sum[:]) != want {
		return res, fmt.Errorf("the SHA-256 of %s does not match the bootstrap of version %s", binURL, v)
	}
	if err := CheckSignature(bin, sig, trustedKeys()); err != nil {
		return res, fmt.Errorf("%s: %w", binURL, err)
	}

	// Only a verified binary reaches the disk.
	name := "dev-proxy-" + v + "-" + o.GOOS + "-" + o.GOARCH
	if err := install(ctx, o, v, name, bin, b.Raw); err != nil {
		return res, err
	}
	res.Installed = true
	fmt.Fprintf(o.Out, "Script updated to version %s\n", v)
	removeOtherVersions(o.CacheDir, name)
	return res, nil
}

// install puts the verified binary into the cache as name, then the
// bootstrap over o.Script. A failure leaves the old files and no temp file.
func install(ctx context.Context, o SelfUpdateOptions, v, name string, bin, bootstrap []byte) error {
	if err := os.MkdirAll(o.CacheDir, 0o755); err != nil {
		return fmt.Errorf("cannot create %s: %w", o.CacheDir, err)
	}
	tmp, err := writeTemp(o.CacheDir, ".dev-proxy-*", bin)
	if err != nil {
		return fmt.Errorf("cannot write to %s: %w", o.CacheDir, err)
	}
	defer func() {
		if tmp != "" {
			_ = os.Remove(tmp)
		}
	}()
	if err := testRun(ctx, tmp, v); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	final := filepath.Join(o.CacheDir, name)
	_, statErr := os.Lstat(final)
	existed := statErr == nil
	if err := os.Rename(tmp, final); err != nil {
		return fmt.Errorf("cannot write %s: %w", final, err)
	}
	tmp = ""

	script, err := writeTemp(filepath.Dir(o.Script), ".start-proxy.*", bootstrap)
	if err == nil {
		// Parse only: nothing of the new bootstrap runs.
		if err = bashSyntaxCheck(ctx, script); err == nil {
			err = os.Rename(script, o.Script)
		}
		if err != nil {
			_ = os.Remove(script)
		}
	}
	if err != nil {
		if !existed {
			_ = os.Remove(final) // the old bootstrap does not use it
		}
		if errors.Is(err, errSyntax) {
			return err
		}
		return fmt.Errorf("cannot replace %s: %w", o.Script, err)
	}
	return nil
}

// bashSyntaxCheck runs "bash -n <path>" (bash from PATH, else /bin/bash).
// It parses the file and executes nothing.
func bashSyntaxCheck(ctx context.Context, path string) error {
	bash, err := exec.LookPath("bash")
	if err != nil {
		bash = "/bin/bash"
	}
	ctx, cancel := context.WithTimeout(ctx, testRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bash, "-n", path)
	cmd.WaitDelay = time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%w (bash -n): %s", errSyntax, msg)
	}
	return nil
}

// writeTemp writes data to a new file in dir (mode 0755) and returns its
// path. On a failure no file is left.
func writeTemp(dir, pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o755)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// testRun runs "<path> --version", which must print exactly
// "dev-proxy version <v>" (the bootstrap checks the same).
func testRun(ctx context.Context, path, v string) error {
	ctx, cancel := context.WithTimeout(ctx, testRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("the test run of version %s failed: %w", v, err)
	}
	if got := strings.TrimRight(string(out), "\n"); got != "dev-proxy version "+v {
		return fmt.Errorf("the test run of version %s printed %q", v, got)
	}
	return nil
}

// removeOtherVersions removes the cached binaries (dev-proxy-*) other than
// keep. Errors are ignored: an old binary only takes space.
func removeOtherVersions(dir, keep string) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, de := range des {
		n := de.Name()
		if n != keep && strings.HasPrefix(n, "dev-proxy-") && de.Type().IsRegular() {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
}

// assetURL returns <base>/v<v>/<name>; an empty base is ReleaseURL.
func assetURL(base, v, name string) string {
	if base == "" {
		base = ReleaseURL
	}
	return strings.TrimRight(base, "/") + "/v" + v + "/" + name
}

func isFile(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// download returns the body of url, like curl -f: a status of 400 or more
// is a failure. A body larger than limit is a failure.
func download(ctx context.Context, c *http.Client, url string, total time.Duration, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, total)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, errors.New(resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("larger than %d bytes", limit)
	}
	return b, nil
}
