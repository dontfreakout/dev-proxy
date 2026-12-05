// Package certinstall adds the proxy root CA to the system trust store and
// to the NSS databases of the browsers.
package certinstall

import (
	"bufio"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// OSInfo describes the system: GOOS, and on Linux the ID and ID_LIKE of
// /etc/os-release.
type OSInfo struct {
	GOOS   string
	ID     string
	IDLike []string
}

// Step is one command of a plan.
type Step struct {
	Cmd  []string
	Root bool   // run through sudo
	Desc string // short text for messages
	// DB is the NSS database of the step. It is empty for the system trust
	// store.
	DB string
	// Copy marks the step that copies the root CA to the anchor folder.
	Copy bool
}

const keychain = "/Library/Keychains/System.keychain"

// ParseOSRelease reads the ID and ID_LIKE of an os-release file.
func ParseOSRelease(goos, text string) OSInfo {
	info := OSInfo{GOOS: goos}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		key, val, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		val = strings.Trim(val, `"'`)
		switch key {
		case "ID":
			info.ID = strings.ToLower(val)
		case "ID_LIKE":
			info.IDLike = strings.Fields(strings.ToLower(val))
		}
	}
	return info
}

// family returns debian, fedora, suse, arch or macos, or "" for an unknown
// system. The ID counts first, then each word of ID_LIKE.
func family(o OSInfo) string {
	if o.GOOS == "darwin" {
		return "macos"
	}
	if o.GOOS != "linux" {
		return ""
	}
	for _, id := range append([]string{o.ID}, o.IDLike...) {
		switch {
		case id == "debian" || id == "ubuntu":
			return "debian"
		case id == "fedora" || id == "rhel" || id == "centos" || id == "rocky" || id == "almalinux":
			return "fedora"
		case strings.HasPrefix(id, "opensuse") || id == "sles" || id == "suse":
			return "suse"
		case id == "arch" || id == "manjaro" || id == "endeavouros":
			return "arch"
		}
	}
	return ""
}

// AnchorPath returns the file that the plan of o writes for the root CA
// name, or "" when the plan writes no file.
func AnchorPath(o OSInfo, name string) string {
	switch family(o) {
	case "debian":
		return "/usr/local/share/ca-certificates/dev-proxy-" + name + ".crt"
	case "fedora":
		return "/etc/pki/ca-trust/source/anchors/dev-proxy-" + name + ".crt"
	case "suse":
		return "/etc/pki/trust/anchors/dev-proxy-" + name + ".crt"
	}
	return ""
}

// Plan returns the commands that trust the certificate file crt (the root CA
// name) on o: first the system trust store, then one step for each NSS
// database when certutil exists. hasTrust matters only on an unknown Linux.
func Plan(o OSInfo, crt, name string, nssDBs []string, hasCertutil, hasTrust bool) ([]Step, error) {
	var steps []Step
	switch fam := family(o); {
	case fam == "macos":
		steps = append(steps, Step{
			Cmd:  []string{"security", "add-trusted-cert", "-d", "-r", "trustRoot", "-k", keychain, crt},
			Root: true, Desc: "add the root CA to the system keychain",
		})
	case fam == "debian" || fam == "fedora" || fam == "suse":
		update := "update-ca-certificates"
		if fam == "fedora" {
			update = "update-ca-trust"
		}
		dst := AnchorPath(o, name)
		steps = append(steps,
			Step{Cmd: []string{"install", "-m", "0644", crt, dst}, Root: true, Desc: "copy the root CA to " + dst, Copy: true},
			Step{Cmd: []string{update}, Root: true, Desc: "update the system trust store"},
		)
	case fam == "arch" || (o.GOOS == "linux" && hasTrust):
		steps = append(steps, Step{
			Cmd:  []string{"trust", "anchor", "--store", crt},
			Root: true, Desc: "add the root CA to the system trust store",
		})
	case o.GOOS == "linux":
		return nil, fmt.Errorf("the Linux distribution (ID=%q in /etc/os-release) is not known and the command 'trust' is not installed. "+
			"Install the root CA by hand: copy %s to the CA folder of your distribution and run its update command, "+
			"or install p11-kit and run 'trust anchor --store %s'. For Firefox and Chromium, import the file in the certificate settings",
			o.ID, crt, crt)
	default:
		return nil, fmt.Errorf("cert-install does not support the system %q. Import %s into your trust store by hand", o.GOOS, crt)
	}
	if hasCertutil {
		for _, db := range nssDBs {
			steps = append(steps, Step{
				Cmd:  []string{"certutil", "-A", "-n", nssNickname(name), "-t", "C,,", "-i", crt, "-d", "sql:" + db},
				Desc: "add the root CA to " + db, DB: db,
			})
		}
	}
	return steps, nil
}

// BundlePaths returns the files in which the system has the trusted
// certificates after the refresh of the trust store, or nil when the plan
// has no refresh step. The first file that exists counts.
func BundlePaths(o OSInfo) []string {
	switch family(o) {
	case "debian", "suse":
		return []string{"/etc/ssl/certs/ca-certificates.crt"}
	case "fedora":
		return []string{"/etc/pki/tls/certs/ca-bundle.crt", "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem"}
	}
	return nil
}

// nssModifyStep sets the SSL trust flag C on the certificate with the
// nickname of name in the NSS database db.
func nssModifyStep(db, name string) Step {
	return Step{
		Cmd:  []string{"certutil", "-M", "-d", "sql:" + db, "-n", nssNickname(name), "-t", "C,,"},
		Desc: "trust the root CA in " + db, DB: db,
	}
}

func nssNickname(name string) string { return "dev-proxy " + name }

// nssDeleteStep removes the certificate with the nickname of name from the
// NSS database db.
func nssDeleteStep(db, name string) Step {
	return Step{
		Cmd:  []string{"certutil", "-D", "-d", "sql:" + db, "-n", nssNickname(name)},
		Desc: "remove the old root CA from " + db, DB: db,
	}
}

// NSSDatabases returns the NSS databases below home that exist: the shared
// ~/.pki/nssdb (Chromium) and the Firefox profiles. A database counts when
// its folder has a cert9.db file.
func NSSDatabases(home string) []string {
	var out []string
	patterns := []string{
		filepath.Join(home, ".pki", "nssdb"),
		filepath.Join(home, ".mozilla", "firefox", "*"),
		filepath.Join(home, "snap", "firefox", "common", ".mozilla", "firefox", "*"),
		filepath.Join(home, ".var", "app", "org.mozilla.firefox", ".mozilla", "firefox", "*"),
		filepath.Join(home, "Library", "Application Support", "Firefox", "Profiles", "*"),
	}
	for _, p := range patterns {
		matches, _ := filepath.Glob(p)
		sort.Strings(matches)
		for _, m := range matches {
			if st, err := os.Stat(filepath.Join(m, "cert9.db")); err == nil && st.Mode().IsRegular() {
				out = append(out, m)
			}
		}
	}
	return out
}

// Fingerprint returns the SHA-256 of the first certificate in the PEM data,
// as uppercase hex (the format of the macOS command "security").
func Fingerprint(pemData []byte) (string, error) {
	for {
		var block *pem.Block
		block, pemData = pem.Decode(pemData)
		if block == nil {
			return "", fmt.Errorf("no certificate found")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return "", fmt.Errorf("the certificate is not valid: %w", err)
		}
		sum := sha256.Sum256(block.Bytes)
		return strings.ToUpper(hex.EncodeToString(sum[:])), nil
	}
}
