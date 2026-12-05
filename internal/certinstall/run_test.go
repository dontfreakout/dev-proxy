package certinstall

import (
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"
)

// fakeSys is a System with files and command output in memory. It never
// runs a command and never reads the machine.
type fakeSys struct {
	files  map[string][]byte
	output map[string]string // by the command words joined with a space
	tools  map[string]bool
	ran    []string
}

func newFakeSys(o OSInfo) (*fakeSys, System) {
	f := &fakeSys{files: map[string][]byte{}, output: map[string]string{}, tools: map[string]bool{}}
	return f, System{
		OS:  o,
		Has: func(n string) bool { return f.tools[n] },
		ReadFile: func(p string) ([]byte, error) {
			if d, ok := f.files[p]; ok {
				return d, nil
			}
			return nil, fs.ErrNotExist
		},
		Output: func(c []string) ([]byte, error) {
			if o, ok := f.output[strings.Join(c, " ")]; ok {
				return []byte(o), nil
			}
			return nil, errors.New("exit status 1")
		},
		Run: func(c []string) error {
			f.ran = append(f.ran, strings.Join(c, " "))
			return nil
		},
	}
}

func TestInstallSystemStepsFollowBundle(t *testing.T) {
	cert := testCert(t)
	other := testCert(t)
	families := []struct {
		name    string
		os      OSInfo
		anchor  string
		bundle  string
		refresh string
	}{
		{"debian", OSInfo{GOOS: "linux", ID: "debian"}, "/usr/local/share/ca-certificates/dev-proxy-RootCa.crt", "/etc/ssl/certs/ca-certificates.crt", "sudo update-ca-certificates"},
		{"fedora", OSInfo{GOOS: "linux", ID: "fedora"}, "/etc/pki/ca-trust/source/anchors/dev-proxy-RootCa.crt", "/etc/pki/tls/certs/ca-bundle.crt", "sudo update-ca-trust"},
		{"fedora extracted bundle", OSInfo{GOOS: "linux", ID: "fedora"}, "/etc/pki/ca-trust/source/anchors/dev-proxy-RootCa.crt", "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", "sudo update-ca-trust"},
		{"suse", OSInfo{GOOS: "linux", ID: "opensuse-leap"}, "/etc/pki/trust/anchors/dev-proxy-RootCa.crt", "/etc/ssl/certs/ca-certificates.crt", "sudo update-ca-certificates"},
	}
	for _, fam := range families {
		t.Run(fam.name+" anchor missing: copy and refresh", func(t *testing.T) {
			f, sys := newFakeSys(fam.os)
			f.files["/c/RootCa.crt"] = cert
			var out bytes.Buffer
			if err := Install(sys, "/c/RootCa.crt", "RootCa", nil, false, &out); err != nil {
				t.Fatal(err)
			}
			if len(f.ran) != 2 || !strings.HasPrefix(f.ran[0], "sudo install ") || f.ran[1] != fam.refresh {
				t.Errorf("ran %v", f.ran)
			}
		})
		t.Run(fam.name+" anchor same, not in the bundle: refresh only", func(t *testing.T) {
			f, sys := newFakeSys(fam.os)
			f.files["/c/RootCa.crt"] = cert
			f.files[fam.anchor] = cert
			f.files[fam.bundle] = other // a bundle without the certificate
			var out bytes.Buffer
			if err := Install(sys, "/c/RootCa.crt", "RootCa", nil, false, &out); err != nil {
				t.Fatal(err)
			}
			if len(f.ran) != 1 || f.ran[0] != fam.refresh {
				t.Errorf("ran %v", f.ran)
			}
		})
		t.Run(fam.name+" anchor same, no bundle file: refresh only", func(t *testing.T) {
			f, sys := newFakeSys(fam.os)
			f.files["/c/RootCa.crt"] = cert
			f.files[fam.anchor] = cert
			var out bytes.Buffer
			if err := Install(sys, "/c/RootCa.crt", "RootCa", nil, false, &out); err != nil {
				t.Fatal(err)
			}
			if len(f.ran) != 1 || f.ran[0] != fam.refresh {
				t.Errorf("ran %v", f.ran)
			}
		})
		t.Run(fam.name+" anchor same, in the bundle: skip both", func(t *testing.T) {
			f, sys := newFakeSys(fam.os)
			f.files["/c/RootCa.crt"] = cert
			f.files[fam.anchor] = cert
			f.files[fam.bundle] = append(append([]byte{}, other...), cert...)
			var out bytes.Buffer
			if err := Install(sys, "/c/RootCa.crt", "RootCa", nil, false, &out); err != nil {
				t.Fatal(err)
			}
			if len(f.ran) != 0 || !strings.Contains(out.String(), "already in the system trust store") {
				t.Errorf("ran %v, out %q", f.ran, out.String())
			}
		})
	}
}

func TestInstallNSSTrustFlags(t *testing.T) {
	cert := testCert(t)
	other := testCert(t)
	const db = "/h/.pki/nssdb"
	list := "Certificate Nickname                                         Trust Attributes\n" +
		"                                                             SSL,S/MIME,JAR/XPI\n\n"
	setup := func(stored []byte, flags string) *fakeSys {
		f, _ := newFakeSys(OSInfo{GOOS: "linux", ID: "arch"})
		f.tools["certutil"] = true
		f.files["/c/RootCa.crt"] = cert
		f.output["certutil -L -d sql:"+db+" -n dev-proxy RootCa -a"] = string(stored)
		f.output["certutil -L -d sql:"+db] = list + "dev-proxy RootCa                                             " + flags + "\nsome other                                                   CT,C,C\n"
		return f
	}
	run := func(f *fakeSys) []string {
		_, sys := newFakeSys(OSInfo{GOOS: "linux", ID: "arch"})
		sys.Has = func(n string) bool { return f.tools[n] }
		sys.ReadFile = func(p string) ([]byte, error) {
			if d, ok := f.files[p]; ok {
				return d, nil
			}
			return nil, fs.ErrNotExist
		}
		sys.Output = func(c []string) ([]byte, error) {
			if o, ok := f.output[strings.Join(c, " ")]; ok {
				return []byte(o), nil
			}
			return nil, errors.New("exit status 1")
		}
		sys.Run = func(c []string) error { f.ran = append(f.ran, strings.Join(c, " ")); return nil }
		var out bytes.Buffer
		// "trust anchor" step of arch is out of scope here: it is the first
		// command; look only at certutil commands.
		if err := Install(sys, "/c/RootCa.crt", "RootCa", []string{db}, false, &out); err != nil {
			t.Fatal(err)
		}
		var cu []string
		for _, c := range f.ran {
			if strings.HasPrefix(c, "certutil") {
				cu = append(cu, c)
			}
		}
		return cu
	}
	if got := run(setup(cert, "C,,  ")); len(got) != 0 {
		t.Errorf("matching with C,,: ran %v", got)
	}
	got := run(setup(cert, ",,  "))
	if len(got) != 1 || got[0] != "certutil -M -d sql:"+db+" -n dev-proxy RootCa -t C,," {
		t.Errorf("matching with ,,: ran %v", got)
	}
	got = run(setup(other, "C,,  "))
	if len(got) != 2 || !strings.HasPrefix(got[0], "certutil -D ") || !strings.HasPrefix(got[1], "certutil -A ") {
		t.Errorf("different: ran %v", got)
	}
}

func TestInstallNSSModifyDryRunRunsNothing(t *testing.T) {
	cert := testCert(t)
	const db = "/h/.pki/nssdb"
	f, sys := newFakeSys(OSInfo{GOOS: "linux", ID: "arch"})
	f.tools["certutil"] = true
	f.files["/c/RootCa.crt"] = cert
	f.output["certutil -L -d sql:"+db+" -n dev-proxy RootCa -a"] = string(cert)
	f.output["certutil -L -d sql:"+db] = "dev-proxy RootCa                  ,,\n"
	var out bytes.Buffer
	if err := Install(sys, "/c/RootCa.crt", "RootCa", []string{db}, true, &out); err != nil {
		t.Fatal(err)
	}
	if len(f.ran) != 0 || !strings.Contains(out.String(), "$ certutil -M -d sql:"+db+" -n 'dev-proxy RootCa' -t C,,") || strings.Contains(out.String(), "sudo certutil") {
		t.Errorf("ran %v, out %q", f.ran, out.String())
	}
}

func TestInstallMacOSNeedsTrust(t *testing.T) {
	cert := testCert(t)
	verify := "security verify-cert -c /c/RootCa.crt -l -L -p basic"
	// Trusted: skip.
	f, sys := newFakeSys(OSInfo{GOOS: "darwin"})
	f.files["/c/RootCa.crt"] = cert
	f.output[verify] = "...certificate verification successful.\n"
	var out bytes.Buffer
	if err := Install(sys, "/c/RootCa.crt", "RootCa", nil, false, &out); err != nil {
		t.Fatal(err)
	}
	if len(f.ran) != 0 {
		t.Errorf("trusted: ran %v", f.ran)
	}
	// Present in the keychain, but not trusted (verify-cert fails): add.
	f, sys = newFakeSys(OSInfo{GOOS: "darwin"})
	f.files["/c/RootCa.crt"] = cert
	f.output["security find-certificate -a -Z /Library/Keychains/System.keychain"] = "SHA-256 hash: present\n"
	out.Reset()
	if err := Install(sys, "/c/RootCa.crt", "RootCa", nil, false, &out); err != nil {
		t.Fatal(err)
	}
	want := "sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain /c/RootCa.crt"
	if len(f.ran) != 1 || f.ran[0] != want {
		t.Errorf("not trusted: ran %v", f.ran)
	}
}
