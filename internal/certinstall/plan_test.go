package certinstall

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func cmds(steps []Step) [][]string {
	var out [][]string
	for _, s := range steps {
		out = append(out, s.Cmd)
	}
	return out
}

func mustPlan(t *testing.T, o OSInfo, nss []string, certutil, trust bool) []Step {
	t.Helper()
	steps, err := Plan(o, "/c/RootCa.crt", "RootCa", nss, certutil, trust)
	if err != nil {
		t.Fatal(err)
	}
	return steps
}

func TestPlanDebian(t *testing.T) {
	for _, o := range []OSInfo{
		{GOOS: "linux", ID: "debian"},
		{GOOS: "linux", ID: "ubuntu"},
		{GOOS: "linux", ID: "linuxmint", IDLike: []string{"ubuntu", "debian"}},
	} {
		steps := mustPlan(t, o, nil, false, false)
		want := [][]string{
			{"install", "-m", "0644", "/c/RootCa.crt", "/usr/local/share/ca-certificates/dev-proxy-RootCa.crt"},
			{"update-ca-certificates"},
		}
		if !reflect.DeepEqual(cmds(steps), want) || !steps[0].Root || !steps[1].Root {
			t.Errorf("%v: %v", o, steps)
		}
	}
}

func TestPlanFedora(t *testing.T) {
	for _, o := range []OSInfo{
		{GOOS: "linux", ID: "fedora"},
		{GOOS: "linux", ID: "rocky", IDLike: []string{"rhel", "centos", "fedora"}},
		{GOOS: "linux", ID: "nobara", IDLike: []string{"fedora"}},
	} {
		// Fedora has "trust" too, but uses its own plan.
		steps := mustPlan(t, o, nil, false, true)
		want := [][]string{
			{"install", "-m", "0644", "/c/RootCa.crt", "/etc/pki/ca-trust/source/anchors/dev-proxy-RootCa.crt"},
			{"update-ca-trust"},
		}
		if !reflect.DeepEqual(cmds(steps), want) {
			t.Errorf("%v: %v", o, cmds(steps))
		}
	}
}

func TestPlanOpenSUSE(t *testing.T) {
	for _, id := range []string{"opensuse-leap", "opensuse-tumbleweed", "sles"} {
		steps := mustPlan(t, OSInfo{GOOS: "linux", ID: id}, nil, false, false)
		want := [][]string{
			{"install", "-m", "0644", "/c/RootCa.crt", "/etc/pki/trust/anchors/dev-proxy-RootCa.crt"},
			{"update-ca-certificates"},
		}
		if !reflect.DeepEqual(cmds(steps), want) {
			t.Errorf("%s: %v", id, cmds(steps))
		}
	}
}

func TestPlanArch(t *testing.T) {
	for _, o := range []OSInfo{
		{GOOS: "linux", ID: "arch"},
		{GOOS: "linux", ID: "cachyos", IDLike: []string{"arch"}},
	} {
		steps := mustPlan(t, o, nil, false, false)
		want := [][]string{{"trust", "anchor", "--store", "/c/RootCa.crt"}}
		if !reflect.DeepEqual(cmds(steps), want) || !steps[0].Root {
			t.Errorf("%v: %v", o, steps)
		}
	}
}

func TestPlanUnknownLinuxUsesTrust(t *testing.T) {
	steps := mustPlan(t, OSInfo{GOOS: "linux", ID: "void"}, nil, false, true)
	if want := [][]string{{"trust", "anchor", "--store", "/c/RootCa.crt"}}; !reflect.DeepEqual(cmds(steps), want) {
		t.Errorf("%v", cmds(steps))
	}
}

func TestPlanMacOS(t *testing.T) {
	steps := mustPlan(t, OSInfo{GOOS: "darwin"}, nil, false, false)
	want := [][]string{{"security", "add-trusted-cert", "-d", "-r", "trustRoot", "-k", "/Library/Keychains/System.keychain", "/c/RootCa.crt"}}
	if !reflect.DeepEqual(cmds(steps), want) || !steps[0].Root {
		t.Errorf("%v", steps)
	}
}

func TestPlanAddsNSSWithCertutil(t *testing.T) {
	o := OSInfo{GOOS: "linux", ID: "arch"}
	steps := mustPlan(t, o, []string{"/h/.pki/nssdb", "/h/ff/p1"}, true, false)
	if len(steps) != 3 {
		t.Fatalf("%v", cmds(steps))
	}
	want := []string{"certutil", "-A", "-n", "dev-proxy RootCa", "-t", "C,,", "-i", "/c/RootCa.crt", "-d", "sql:/h/ff/p1"}
	if !reflect.DeepEqual(steps[2].Cmd, want) || steps[2].Root {
		t.Errorf("%v", steps[2])
	}
	if got := mustPlan(t, o, []string{"/h/ff/p1"}, false, false); len(got) != 1 {
		t.Errorf("no certutil, but NSS steps: %v", cmds(got))
	}
}

func TestPlanUnknownLinuxFails(t *testing.T) {
	_, err := Plan(OSInfo{GOOS: "linux", ID: "void"}, "/c/RootCa.crt", "RootCa", nil, false, false)
	if err == nil || !strings.Contains(err.Error(), `ID="void"`) || !strings.Contains(err.Error(), "/c/RootCa.crt") {
		t.Errorf("%v", err)
	}
	if _, err := Plan(OSInfo{GOOS: "windows"}, "/c", "RootCa", nil, false, false); err == nil {
		t.Error("windows: no error")
	}
}

func TestParseOSRelease(t *testing.T) {
	o := ParseOSRelease("linux", "NAME=\"Rocky\"\nID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\n")
	if o.ID != "rocky" || !reflect.DeepEqual(o.IDLike, []string{"rhel", "centos", "fedora"}) {
		t.Errorf("%+v", o)
	}
}

func TestNSSDatabases(t *testing.T) {
	home := t.TempDir()
	mk := func(rel string, withDB bool) string {
		dir := filepath.Join(home, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if withDB {
			if err := os.WriteFile(filepath.Join(dir, "cert9.db"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	a := mk(".pki/nssdb", true)
	b := mk(".mozilla/firefox/abc.default", true)
	mk(".mozilla/firefox/Crash Reports", false)
	c := mk("Library/Application Support/Firefox/Profiles/xyz.default", true)
	got := NSSDatabases(home)
	if want := []string{a, b, c}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := NSSDatabases(t.TempDir()); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

func TestRunDryRunPrintsOnly(t *testing.T) {
	var out bytes.Buffer
	steps := []Step{{Cmd: []string{"update-ca-trust"}, Root: true}, {Cmd: []string{"certutil", "-n", "dev-proxy RootCa"}}}
	err := Run(steps, true, &out, func([]string) error { t.Error("ran in dry run"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if want := "$ sudo update-ca-trust\n$ certutil -n 'dev-proxy RootCa'\n"; out.String() != want {
		t.Errorf("got %q", out.String())
	}
}

func TestRunPrefixesSudo(t *testing.T) {
	var out bytes.Buffer
	var ran [][]string
	steps := []Step{{Cmd: []string{"update-ca-trust"}, Root: true}, {Cmd: []string{"certutil", "-L"}}}
	if err := Run(steps, false, &out, func(c []string) error { ran = append(ran, c); return nil }); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"sudo", "update-ca-trust"}, {"certutil", "-L"}}
	if !reflect.DeepEqual(ran, want) || !strings.Contains(out.String(), "$ sudo update-ca-trust") {
		t.Errorf("ran %v, out %q", ran, out.String())
	}
}

func TestRunStopsAtFirstFailure(t *testing.T) {
	var out bytes.Buffer
	n := 0
	steps := []Step{{Cmd: []string{"a"}, Desc: "do a"}, {Cmd: []string{"b"}}}
	err := Run(steps, false, &out, func([]string) error { n++; return errors.New("boom") })
	if err == nil || n != 1 || !strings.Contains(err.Error(), "do a") {
		t.Errorf("n=%d err=%v", n, err)
	}
}

func testCert(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "t"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestFingerprintIsUppercaseHex(t *testing.T) {
	fp, err := Fingerprint(testCert(t))
	if err != nil || len(fp) != 64 || fp != strings.ToUpper(fp) {
		t.Errorf("%q %v", fp, err)
	}
	if _, err := Fingerprint([]byte("nope")); err == nil {
		t.Error("no error for no PEM")
	}
}
