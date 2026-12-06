package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dontfreakout/dev-proxy/internal/testhooks"
)

// sigFile returns a .sig file: one line with the base64 signature of data.
func sigFile(priv ed25519.PrivateKey, data []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data)) + "\n")
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// trust makes keys the release keys of this test, without the key of a
// test build.
func trust(t *testing.T, keys ...ed25519.PublicKey) {
	t.Helper()
	oldKeys, oldExtra := PublicKeys, extraKeyHex
	t.Cleanup(func() { PublicKeys, extraKeyHex = oldKeys, oldExtra })
	PublicKeys, extraKeyHex = keys, ""
}

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

// fakeBinary is a launcher stand-in: a shell script that answers --version
// like the launcher of version v.
func fakeBinary(v string) []byte {
	return []byte("#!/bin/sh\necho \"dev-proxy version " + v + "\"\n")
}

func asset() string { return "dev-proxy-" + runtime.GOOS + "-" + runtime.GOARCH }

// bootstrapFor returns a bootstrap of version v whose line for this
// platform holds sum.
func bootstrapFor(v, sum string) string {
	var lines []string
	for i, p := range []string{"linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64"} {
		s := hexOf(strconv.Itoa(i + 1))
		if p == runtime.GOOS+"_"+runtime.GOARCH {
			s = sum
		}
		lines = append(lines, "SHA256_"+p+"="+s)
	}
	return bootstrapBody(v, lines...)
}

const oldScript = "#!/bin/bash\n# the installed launcher\nVERSION=\"1.4.0\"\n"

// fixture serves master and a release with httptest, and holds the user's
// script and cache folder in a temp folder.
type fixture struct {
	t      *testing.T
	pub    ed25519.PublicKey
	priv   ed25519.PrivateKey
	hooks  testhooks.Hooks
	script string
	cache  string

	mu     sync.Mutex
	master []byte
	files  map[string][]byte // by URL path
	hits   []string

	out, err bytes.Buffer
}

// newFixture serves a correct release of version v, signed with a new key
// that is the only trusted key.
func newFixture(t *testing.T, v string) *fixture {
	t.Helper()
	f := &fixture{t: t, files: map[string][]byte{}}
	f.pub, f.priv = newKey(t)
	trust(t, f.pub)
	f.release(v, fakeBinary(v))

	handler := func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.hits = append(f.hits, r.URL.Path)
		if r.URL.Path == "/master/start-proxy.sh" {
			_, _ = w.Write(f.master)
			return
		}
		b, ok := f.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}
	srv := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(srv.Close)
	f.hooks = testhooks.Hooks{ScriptURL: srv.URL + "/master/start-proxy.sh", ReleaseURL: srv.URL + "/download"}

	dir := t.TempDir()
	f.script = filepath.Join(dir, "scripts", "start-proxy.sh")
	f.cache = filepath.Join(dir, "data", "dev-proxy", "bin")
	if err := os.MkdirAll(filepath.Dir(f.script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.script, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// release serves bin as the binary of version v with a correct signature
// and a master bootstrap with its checksum.
func (f *fixture) release(v string, bin []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files["/download/v"+v+"/"+asset()] = bin
	f.files["/download/v"+v+"/"+asset()+".sig"] = sigFile(f.priv, bin)
	f.master = []byte(bootstrapFor(v, sha256Hex(bin)))
}

func (f *fixture) set(path string, b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b == nil {
		delete(f.files, path)
		return
	}
	f.files[path] = b
}

func (f *fixture) setMaster(b string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.master = []byte(b)
}

func (f *fixture) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.hits...)
}

func (f *fixture) opts(own string) SelfUpdateOptions {
	return SelfUpdateOptions{
		HTTP:     HTTPClient(f.hooks),
		Hooks:    f.hooks,
		Own:      own,
		Script:   f.script,
		CacheDir: f.cache,
		GOOS:     runtime.GOOS,
		GOARCH:   runtime.GOARCH,
		Out:      &f.out,
		Err:      &f.err,
	}
}

func (f *fixture) run(own string) (SelfUpdateResult, error) {
	f.t.Helper()
	f.out.Reset()
	f.err.Reset()
	return SelfUpdate(context.Background(), f.opts(own))
}

// entries returns the names in dir; a missing dir has none.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, de := range des {
		names = append(names, de.Name())
	}
	sort.Strings(names)
	return names
}

func (f *fixture) cached(v string) string {
	return filepath.Join(f.cache, "dev-proxy-"+v+"-"+runtime.GOOS+"-"+runtime.GOARCH)
}

// assertKept checks that the old script is unchanged, that the cache holds
// exactly cache, and that no temp file is left.
func (f *fixture) assertKept(own string, cache ...string) {
	f.t.Helper()
	b, err := os.ReadFile(f.script)
	if err != nil || string(b) != oldScript {
		f.t.Errorf("script changed: %q %v", b, err)
	}
	if got := entries(f.t, filepath.Dir(f.script)); !reflect.DeepEqual(got, []string{"start-proxy.sh"}) {
		f.t.Errorf("script folder: %q", got)
	}
	sort.Strings(cache)
	if got := entries(f.t, f.cache); !reflect.DeepEqual(got, cache) && !(len(got) == 0 && len(cache) == 0) {
		f.t.Errorf("cache: %q, want %q", got, cache)
	}
	if strings.Contains(f.out.String(), "Script updated") {
		f.t.Errorf("stdout %q", f.out.String())
	}
	if want := "Could not update the script: kept version " + own + ".\n"; !strings.HasSuffix(f.err.String(), want) {
		f.t.Errorf("stderr %q does not end with %q", f.err.String(), want)
	}
}

func TestSelfUpdateInstallsNewer(t *testing.T) {
	f := newFixture(t, "1.5.0")
	res, err := f.run("1.4.0")
	if err != nil {
		t.Fatalf("%v; stderr %q", err, f.err.String())
	}
	if res != (SelfUpdateResult{Installed: true, Version: "1.5.0"}) {
		t.Errorf("result %+v", res)
	}
	b, err := os.ReadFile(f.script)
	if err != nil || string(b) != bootstrapFor("1.5.0", sha256Hex(fakeBinary("1.5.0"))) {
		t.Errorf("script %q %v", b, err)
	}
	if st, err := os.Stat(f.script); err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("script mode %v %v", st, err)
	}
	if got := entries(t, filepath.Dir(f.script)); !reflect.DeepEqual(got, []string{"start-proxy.sh"}) {
		t.Errorf("script folder: %q", got)
	}
	bin := f.cached("1.5.0")
	if got := entries(t, f.cache); !reflect.DeepEqual(got, []string{filepath.Base(bin)}) {
		t.Errorf("cache %q", got)
	}
	if b, err := os.ReadFile(bin); err != nil || !bytes.Equal(b, fakeBinary("1.5.0")) {
		t.Errorf("binary %q %v", b, err)
	}
	if st, err := os.Stat(bin); err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("binary mode %v %v", st, err)
	}
	if f.out.String() != "Script updated to version 1.5.0\n" || f.err.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", f.out.String(), f.err.String())
	}
	want := []string{"/master/start-proxy.sh", "/download/v1.5.0/" + asset(), "/download/v1.5.0/" + asset() + ".sig"}
	if got := f.requests(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests %q, want %q", got, want)
	}
}

func TestSelfUpdateNeverDowngrades(t *testing.T) {
	for _, c := range []struct{ own, master string }{
		{"1.5.0", "1.5.0"},
		{"1.6.0", "1.5.0"},
		{"1.5.1-dev.1", "1.5.0"},
		{"1.5.0", "1.5.0-dev.9"},
	} {
		f := newFixture(t, c.master)
		res, err := f.run(c.own)
		if err != nil || res.Installed {
			t.Errorf("%s over %s: %+v %v", c.master, c.own, res, err)
		}
		if got := f.requests(); !reflect.DeepEqual(got, []string{"/master/start-proxy.sh"}) {
			t.Errorf("%s over %s: requests %q", c.master, c.own, got)
		}
		if b, _ := os.ReadFile(f.script); string(b) != oldScript {
			t.Errorf("%s over %s: script changed", c.master, c.own)
		}
		if len(entries(t, f.cache)) != 0 {
			t.Errorf("%s over %s: cache %q", c.master, c.own, entries(t, f.cache))
		}
		if want := "Script is up to date (version " + c.own + ").\n"; f.out.String() != want || f.err.Len() != 0 {
			t.Errorf("%s over %s: stdout %q, stderr %q", c.master, c.own, f.out.String(), f.err.String())
		}
	}
}

// While master still holds the old bash launcher (no checksum lines), a
// newer launcher has nothing to do. A newer version without checksum lines
// is a failure.
func TestSelfUpdateOldBashMaster(t *testing.T) {
	old, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "scripts", "start-proxy-1.3.0.sh"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, "1.5.0")
	f.setMaster(string(old))
	if res, err := f.run("1.4.0-dev.1"); err != nil || res.Installed {
		t.Errorf("old master: %+v %v; stderr %q", res, err, f.err.String())
	}
	f.setMaster(strings.Replace(string(old), "VERSION=1.3.0", "VERSION=1.5.0", 1))
	if res, err := f.run("1.4.0"); err == nil || res.Installed {
		t.Errorf("newer bash master: %+v %v", res, err)
	}
	f.assertKept("1.4.0")
}

func TestSelfUpdateDevOlderThanStable(t *testing.T) {
	f := newFixture(t, "1.5.0")
	if res, err := f.run("1.5.0-dev.3"); err != nil || !res.Installed {
		t.Errorf("1.5.0 over 1.5.0-dev.3: %+v %v; stderr %q", res, err, f.err.String())
	}
	// Pre-release bootstraps (testers) compare by their number.
	f = newFixture(t, "1.5.0-dev.4")
	if res, err := f.run("1.5.0-dev.3"); err != nil || !res.Installed {
		t.Errorf("dev.4 over dev.3: %+v %v; stderr %q", res, err, f.err.String())
	}
	f = newFixture(t, "1.5.0-dev.2")
	if res, err := f.run("1.5.0-dev.3"); err != nil || res.Installed {
		t.Errorf("dev.2 over dev.3: %+v %v", res, err)
	}
}

// serveMarker makes the release binary of v a stand-in that creates a
// marker file in a temp folder when it runs, and then answers --version
// correctly. It returns the binary and the marker path. The tests of the
// failed checks prove with it that an unverified binary never runs.
func (f *fixture) serveMarker(v string) ([]byte, string) {
	marker := filepath.Join(f.t.TempDir(), "binary-ran")
	bin := []byte("#!/bin/sh\ntouch '" + marker + "'\necho \"dev-proxy version " + v + "\"\n")
	f.release(v, bin)
	return bin, marker
}

func assertNotRun(t *testing.T, name, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); err == nil {
		t.Errorf("%s: the unverified binary ran", name)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// The positive control of the marker: a verified marker binary runs (the
// test run) and creates its marker.
func TestSelfUpdateMarkerBinaryRunsWhenVerified(t *testing.T) {
	f := newFixture(t, "1.5.0")
	_, marker := f.serveMarker("1.5.0")
	if res, err := f.run("1.4.0"); err != nil || !res.Installed {
		t.Fatalf("%+v %v; stderr %q", res, err, f.err.String())
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the verified marker binary did not run: %v", err)
	}
}

func TestSelfUpdateChecksumMismatchKeepsFiles(t *testing.T) {
	f := newFixture(t, "1.5.0")
	_, marker := f.serveMarker("1.5.0")
	if err := os.MkdirAll(f.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Base(f.cached("1.4.0"))
	if err := os.WriteFile(filepath.Join(f.cache, old), []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.setMaster(bootstrapFor("1.5.0", hexOf("e")))
	res, err := f.run("1.4.0")
	if err == nil || res.Installed {
		t.Errorf("%+v %v", res, err)
	}
	f.assertKept("1.4.0", old)
	if !strings.Contains(f.err.String(), "SHA-256") {
		t.Errorf("stderr does not name the checksum: %q", f.err.String())
	}
	assertNotRun(t, "checksum mismatch", marker)
}

func TestSelfUpdateBadSignatureKeepsFiles(t *testing.T) {
	_, otherPriv := newKey(t)
	for name, sigOf := range map[string]func(f *fixture, bin []byte) []byte{
		"untrusted key":     func(_ *fixture, bin []byte) []byte { return sigFile(otherPriv, bin) },
		"other data signed": func(f *fixture, _ []byte) []byte { return sigFile(f.priv, []byte("other bytes")) },
		"garbage":           func(*fixture, []byte) []byte { return []byte("bm90IGEgc2lnbmF0dXJl\n") },
		"two signatures": func(f *fixture, bin []byte) []byte {
			return append(sigFile(otherPriv, bin), sigFile(f.priv, bin)...)
		},
	} {
		f := newFixture(t, "1.5.0")
		bin, marker := f.serveMarker("1.5.0")
		f.set("/download/v1.5.0/"+asset()+".sig", sigOf(f, bin))
		res, err := f.run("1.4.0")
		if err == nil || res.Installed {
			t.Errorf("%s: %+v %v", name, res, err)
		}
		f.assertKept("1.4.0")
		assertNotRun(t, name, marker)
	}
}

func TestSelfUpdateBackupKeyAccepted(t *testing.T) {
	f := newFixture(t, "1.5.0")
	primary, _ := newKey(t)
	trust(t, primary, f.pub)
	if res, err := f.run("1.4.0"); err != nil || !res.Installed {
		t.Errorf("backup key: %+v %v; stderr %q", res, err, f.err.String())
	}

	// The key of a test build (extraKeyHex) is trusted next to the
	// release keys; with the placeholders alone nothing verifies.
	placeholder, _ := hex.DecodeString(placeholderKeyHex)
	f = newFixture(t, "1.5.0")
	_, marker := f.serveMarker("1.5.0")
	trust(t, placeholder, placeholder)
	if res, err := f.run("1.4.0"); err == nil || res.Installed {
		t.Errorf("placeholders verified: %+v %v", res, err)
	}
	f.assertKept("1.4.0")
	assertNotRun(t, "placeholder keys", marker)
	extraKeyHex = hex.EncodeToString(f.pub)
	if res, err := f.run("1.4.0"); err != nil || !res.Installed {
		t.Errorf("test build key: %+v %v; stderr %q", res, err, f.err.String())
	}
}

func TestSelfUpdateUnsignedRejected(t *testing.T) {
	for name, sig := range map[string][]byte{"no .sig file": nil, "empty .sig file": {}, "blank .sig file": []byte("\n")} {
		f := newFixture(t, "1.5.0")
		_, marker := f.serveMarker("1.5.0")
		f.set("/download/v1.5.0/"+asset()+".sig", sig)
		res, err := f.run("1.4.0")
		if err == nil || res.Installed {
			t.Errorf("%s: %+v %v", name, res, err)
		}
		f.assertKept("1.4.0")
		assertNotRun(t, name, marker)
	}
}

func TestSelfUpdateTestRunFailureKeepsFiles(t *testing.T) {
	for name, bin := range map[string]string{
		"other version": "#!/bin/sh\necho 'dev-proxy version 1.5.1'\n",
		"extra output":  "#!/bin/sh\necho 'dev-proxy version 1.5.0'\necho more\n",
		"exit code":     "#!/bin/sh\necho 'dev-proxy version 1.5.0'\nexit 1\n",
		"not a program": "\x7fELF garbage",
	} {
		f := newFixture(t, "1.5.0")
		f.release("1.5.0", []byte(bin))
		res, err := f.run("1.4.0")
		if err == nil || res.Installed {
			t.Errorf("%s: %+v %v", name, res, err)
		}
		f.assertKept("1.4.0")
	}
}

func TestSelfUpdateUnwritableDirKeepsFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to read-only folders")
	}
	readOnly := func(t *testing.T, dir string) {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}

	// The script folder: the new binary (a new file) goes away again.
	f := newFixture(t, "1.5.0")
	readOnly(t, filepath.Dir(f.script))
	if res, err := f.run("1.4.0"); err == nil || res.Installed {
		t.Errorf("script folder: %+v %v", res, err)
	}
	f.assertKept("1.4.0")

	// The cache folder: nothing is written.
	f = newFixture(t, "1.5.0")
	if err := os.MkdirAll(f.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	readOnly(t, f.cache)
	if res, err := f.run("1.4.0"); err == nil || res.Installed {
		t.Errorf("cache folder: %+v %v", res, err)
	}
	f.assertKept("1.4.0")

	// A cache folder that cannot be created.
	f = newFixture(t, "1.5.0")
	data := filepath.Dir(filepath.Dir(f.cache))
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	readOnly(t, data)
	if res, err := f.run("1.4.0"); err == nil || res.Installed {
		t.Errorf("no cache folder: %+v %v", res, err)
	}
	f.assertKept("1.4.0")
}

func TestSelfUpdateRemovesOtherVersions(t *testing.T) {
	f := newFixture(t, "1.5.0")
	if err := os.MkdirAll(f.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{filepath.Base(f.cached("1.4.0")), "dev-proxy-1.3.9-darwin-arm64", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(f.cache, n), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := f.run("1.4.0"); err != nil || !res.Installed {
		t.Fatalf("%+v %v", res, err)
	}
	want := []string{filepath.Base(f.cached("1.5.0")), "notes.txt"}
	sort.Strings(want)
	if got := entries(t, f.cache); !reflect.DeepEqual(got, want) {
		t.Errorf("cache %q, want %q", got, want)
	}
}

// The old script must be a file: bash 1.3.0 printed the same message. Then
// nothing is downloaded.
func TestSelfUpdateScriptNotAFile(t *testing.T) {
	f := newFixture(t, "1.5.0")
	dir := t.TempDir()
	for _, script := range []string{dir, filepath.Join(dir, "missing.sh")} {
		o := f.opts("1.4.0")
		o.Script = script
		f.out.Reset()
		f.err.Reset()
		res, err := SelfUpdate(context.Background(), o)
		if err == nil || res.Installed {
			t.Errorf("%q: %+v %v", script, res, err)
		}
		if want := "Could not update the script: " + script + " is not a file.\n"; f.err.String() != want {
			t.Errorf("%q: stderr %q, want %q", script, f.err.String(), want)
		}
	}
	if got := f.requests(); len(got) != 0 {
		t.Errorf("requests %q", got)
	}
}

func TestSelfUpdateMasterFailures(t *testing.T) {
	for name, body := range map[string]string{
		"html":       "<!DOCTYPE html><html><body>login</body></html>\n",
		"no version": "#!/bin/bash\necho hi\n",
		"bad sums":   bootstrapBody("1.5.0", "SHA256_linux_amd64=x"),
	} {
		f := newFixture(t, "1.5.0")
		f.setMaster(body)
		if res, err := f.run("1.4.0"); err == nil || res.Installed {
			t.Errorf("%s: %+v %v", name, res, err)
		}
		f.assertKept("1.4.0")
		if got := f.requests(); !reflect.DeepEqual(got, []string{"/master/start-proxy.sh"}) {
			t.Errorf("%s: requests %q", name, got)
		}
	}

	f := newFixture(t, "1.5.0")
	f.hooks.ScriptURL = strings.Replace(f.hooks.ScriptURL, "/master/", "/missing/", 1)
	if res, err := f.run("1.4.0"); err == nil || res.Installed {
		t.Errorf("404: %+v %v", res, err)
	}
	f.assertKept("1.4.0")

	f = newFixture(t, "1.5.0")
	f.hooks.Offline = true
	if res, err := f.run("1.4.0"); err == nil || res.Installed {
		t.Errorf("offline: %+v %v", res, err)
	}
	f.assertKept("1.4.0")
	if got := f.requests(); len(got) != 0 {
		t.Errorf("offline: requests %q", got)
	}
}

// A platform without a release binary gets a clear failure.
func TestSelfUpdateUnknownPlatform(t *testing.T) {
	f := newFixture(t, "1.5.0")
	o := f.opts("1.4.0")
	o.GOOS = "freebsd"
	res, err := SelfUpdate(context.Background(), o)
	if err == nil || res.Installed {
		t.Errorf("%+v %v", res, err)
	}
	if !strings.Contains(f.err.String(), "freebsd") {
		t.Errorf("stderr %q", f.err.String())
	}
	f.assertKept("1.4.0")
}

// A cancel (Ctrl-C) during the test run leaves no temp file.
func TestSelfUpdateCancelLeavesNoTempFiles(t *testing.T) {
	f := newFixture(t, "1.5.0")
	f.release("1.5.0", []byte("#!/bin/sh\nexec sleep 10\n"))
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for i := 0; i < 500; i++ { // wait for the temp file of the binary
			if des, _ := os.ReadDir(f.cache); len(des) > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	res, err := SelfUpdate(ctx, f.opts("1.4.0"))
	if err == nil || res.Installed {
		t.Errorf("%+v %v", res, err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Errorf("took %s", d)
	}
	f.assertKept("1.4.0")
}

func TestAssetURL(t *testing.T) {
	if got := assetURL("", "1.5.0", "dev-proxy-linux-amd64"); got != "https://github.com/dontfreakout/dev-proxy/releases/download/v1.5.0/dev-proxy-linux-amd64" {
		t.Errorf("default: %q", got)
	}
	if got := assetURL("file:///tmp/rel/", "1.5.0-dev.1", "dev-proxy-darwin-arm64.sig"); got != "file:///tmp/rel/v1.5.0-dev.1/dev-proxy-darwin-arm64.sig" {
		t.Errorf("test URL: %q", got)
	}
}

// An empty DEV_PROXY_SCRIPT (curl | bash, or the binary run directly) has
// its own message: no empty path in the text.
func TestSelfUpdateNoScriptMessage(t *testing.T) {
	f := newFixture(t, "1.5.0")
	o := f.opts("1.4.0")
	o.Script = ""
	res, err := SelfUpdate(context.Background(), o)
	if err == nil || res.Installed {
		t.Errorf("%+v %v", res, err)
	}
	want := "Could not update the script: dev-proxy was not started from a script file.\n"
	if f.err.String() != want {
		t.Errorf("stderr %q, want %q", f.err.String(), want)
	}
	if got := f.requests(); len(got) != 0 {
		t.Errorf("requests %q", got)
	}
}

// The downloads use a client with a 10 s dial timeout (a redirect goes to
// another host, and DNS counts); the update checks keep 1 s.
func TestDownloadClientHasLongerDialTimeout(t *testing.T) {
	dial := func(c *http.Client) time.Duration { return c.Transport.(*hookTransport).dial }
	if got := dial(HTTPClient(testhooks.Hooks{})); got != time.Second {
		t.Errorf("check client dial timeout %v, want 1s", got)
	}
	if got := dial(DownloadClient(testhooks.Hooks{})); got != 10*time.Second {
		t.Errorf("download client dial timeout %v, want 10s", got)
	}
	tr := DownloadClient(testhooks.Hooks{}).Transport.(*hookTransport).base.(*http.Transport)
	if tr.Proxy == nil {
		t.Error("the download client has no proxy function")
	}
	// SelfUpdate uses it when no client is given.
	if selfUpdateClient(SelfUpdateOptions{}).Transport.(*hookTransport).dial != 10*time.Second {
		t.Error("SelfUpdate default client is not the download client")
	}
}

// The new bootstrap must parse in bash before it replaces the script. Its
// head is valid (version, checksums of a signed binary); the rest has a
// syntax error.
func TestSelfUpdateBashSyntaxErrorKeepsFiles(t *testing.T) {
	f := newFixture(t, "1.5.0")
	f.setMaster(bootstrapFor("1.5.0", sha256Hex(fakeBinary("1.5.0"))) + "if then fi (\n")
	res, err := f.run("1.4.0")
	if err == nil || res.Installed {
		t.Fatalf("%+v %v", res, err)
	}
	f.assertKept("1.4.0")
	if !strings.Contains(f.err.String(), "syntax") {
		t.Errorf("stderr %q has no reason line", f.err.String())
	}
}

// A cached binary that was there before stays when the bash check fails.
func TestSelfUpdateBashSyntaxErrorKeepsExistingBinary(t *testing.T) {
	f := newFixture(t, "1.5.0")
	if err := os.MkdirAll(f.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.cached("1.5.0"), fakeBinary("1.5.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.setMaster(bootstrapFor("1.5.0", sha256Hex(fakeBinary("1.5.0"))) + "if then fi (\n")
	if _, err := f.run("1.4.0"); err == nil {
		t.Fatal("no error")
	}
	f.assertKept("1.4.0", filepath.Base(f.cached("1.5.0")))
}
