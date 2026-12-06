package certinstall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// System is everything Install takes from the machine. Tests replace it.
type System struct {
	OS OSInfo
	// Has tells whether a command is installed.
	Has func(name string) bool
	// ReadFile reads a file.
	ReadFile func(path string) ([]byte, error)
	// Output runs a read-only command and returns its output.
	Output func(cmd []string) ([]byte, error)
	// Run runs a command that changes something.
	Run func(cmd []string) error
}

// OSSystem returns the System of the real machine.
func OSSystem(goos string) System {
	info := OSInfo{GOOS: goos}
	if goos == "linux" {
		for _, p := range []string{"/etc/os-release", "/usr/lib/os-release"} {
			if data, err := os.ReadFile(p); err == nil {
				info = ParseOSRelease(goos, string(data))
				break
			}
		}
	}
	return System{
		OS: info,
		Has: func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		},
		ReadFile: os.ReadFile,
		Output: func(cmd []string) ([]byte, error) {
			return exec.Command(cmd[0], cmd[1:]...).Output()
		},
		Run: func(cmd []string) error {
			c := exec.Command(cmd[0], cmd[1:]...)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			return c.Run()
		},
	}
}

// quote shows one word of a command so that a shell reads it back as one word.
func quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'$`\\;&|<>()*?[]{}!#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func show(cmd []string) string {
	words := make([]string, len(cmd))
	for i, w := range cmd {
		words[i] = quote(w)
	}
	return "$ " + strings.Join(words, " ")
}

// Run prints each step as "$ command" (root steps with sudo) and runs it
// with runner, in order. It stops at the first failure. With dryRun it
// prints only.
func Run(steps []Step, dryRun bool, out io.Writer, runner func(cmd []string) error) error {
	for _, s := range steps {
		cmd := s.Cmd
		if s.Root {
			cmd = append([]string{"sudo"}, cmd...)
		}
		fmt.Fprintln(out, show(cmd))
		if dryRun {
			continue
		}
		if err := runner(cmd); err != nil {
			return fmt.Errorf("the step to %s failed (%s): %w", s.Desc, exitText(err), err)
		}
	}
	return nil
}

func exitText(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Sprintf("exit code %d", ee.ExitCode())
	}
	return "could not run"
}

// Install trusts the certificate file crt (the root CA name) in the system
// trust store and in the NSS databases nssDBs. It skips what is installed
// already. With dryRun it prints the plan and changes nothing.
func Install(sys System, crt, name string, nssDBs []string, dryRun bool, out io.Writer) error {
	data, err := sys.ReadFile(crt)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", crt, err)
	}
	fp, err := Fingerprint(data)
	if err != nil {
		return fmt.Errorf("%s: %w", crt, err)
	}
	hasCertutil, hasTrust := sys.Has("certutil"), sys.Has("trust")
	steps, err := Plan(sys.OS, crt, name, nssDBs, hasCertutil, hasTrust)
	if err != nil {
		return err
	}

	var todo []Step
	anchorSame, systemDone := sys.systemState(crt, name, data, fp)
	for _, s := range steps {
		if s.DB == "" {
			switch {
			case systemDone:
			case s.Copy && anchorSame:
				// The file is in place, but the trust store has no
				// certificate yet (an earlier refresh failed): refresh only.
				fmt.Fprintln(out, "The root CA file is in place already, but the system trust store does not have it. Skipped the copy.")
			default:
				todo = append(todo, s)
			}
			continue
		}
		switch sys.nssState(s.DB, name, fp) {
		case nssSame:
			// The same certificate under the nickname is not enough:
			// it must have the SSL trust flag C.
			if sys.nssTrusted(s.DB, name) {
				fmt.Fprintf(out, "The root CA is already trusted in the NSS database %s. Skipped.\n", s.DB)
			} else {
				todo = append(todo, nssModifyStep(s.DB, name))
			}
		case nssOther:
			// An older root (for example before a renewal) has the
			// nickname: remove it first, else the new root is not added.
			todo = append(todo, nssDeleteStep(s.DB, name), s)
		default:
			todo = append(todo, s)
		}
	}
	if systemDone {
		fmt.Fprintln(out, "The root CA is already in the system trust store. Skipped.")
	}
	if len(nssDBs) > 0 && !hasCertutil {
		fmt.Fprintf(out, "Note: 'certutil' is not installed. Firefox and Chromium may need a manual import of %s.\n", crt)
	}
	if len(todo) == 0 {
		fmt.Fprintln(out, "Nothing to do.")
		return nil
	}
	if err := Run(todo, dryRun, out, sys.Run); err != nil {
		return err
	}
	if dryRun {
		fmt.Fprintln(out, "Dry run: nothing was changed.")
	} else {
		fmt.Fprintln(out, "Done. Restart the browsers to use the root CA.")
	}
	return nil
}

// systemState tells what the system trust store has. anchorSame: the anchor
// file has the bytes of the certificate (Linux). installed: the certificate
// is trusted, so no step is needed. On Linux that means the anchor is the
// same and the system bundle has the certificate, because a failed refresh
// leaves the anchor without the bundle. On macOS it means that the
// read-only command "security verify-cert -l -L -p basic" accepts the root
// (-l: the leaf is a CA; -L: no network; basic: any policy, which a root added
// with "add-trusted-cert -r trustRoot" passes)
// (a certificate that is only present in the keychain is not trusted).
func (s System) systemState(crt, name string, data []byte, fp string) (anchorSame, installed bool) {
	if s.OS.GOOS == "darwin" {
		_, err := s.Output([]string{"security", "verify-cert", "-c", crt, "-l", "-L", "-p", "basic"})
		return false, err == nil
	}
	anchor := AnchorPath(s.OS, name)
	if anchor == "" {
		return false, false
	}
	have, err := s.ReadFile(anchor)
	if err != nil || !bytes.Equal(have, data) {
		return false, false
	}
	return true, s.bundleHas(fp)
}

// bundleHas tells whether the system bundle has the certificate with the
// SHA-256 fingerprint fp (uppercase hex).
func (s System) bundleHas(fp string) bool {
	for _, path := range BundlePaths(s.OS) {
		b, err := s.ReadFile(path)
		if err != nil {
			continue
		}
		return pemHas(b, fp)
	}
	return false
}

func pemHas(b []byte, fp string) bool {
	for {
		var block *pem.Block
		block, b = pem.Decode(b)
		if block == nil {
			return false
		}
		sum := sha256.Sum256(block.Bytes)
		if block.Type == "CERTIFICATE" && strings.ToUpper(hex.EncodeToString(sum[:])) == fp {
			return true
		}
	}
}

// nssTrusted tells whether the listing of db ("certutil -L") shows the
// nickname of name with the SSL trust flag C. A listing line is the
// nickname, then the flags (for example "C,,"). A failed listing or a
// missing line means not trusted.
func (s System) nssTrusted(db, name string) bool {
	o, err := s.Output([]string{"certutil", "-L", "-d", "sql:" + db})
	if err != nil {
		return false
	}
	nick := nssNickname(name)
	for _, line := range strings.Split(string(o), "\n") {
		line = strings.TrimRight(line, " \t\r")
		i := strings.LastIndexAny(line, " \t")
		if i < 0 || strings.TrimSpace(line[:i]) != nick {
			continue
		}
		ssl, _, _ := strings.Cut(strings.TrimSpace(line[i:]), ",")
		return strings.Contains(ssl, "C")
	}
	return false
}

// What an NSS database holds under the nickname of the root CA.
const (
	nssNone  = iota // no certificate
	nssSame         // the certificate with the fingerprint fp
	nssOther        // another certificate
)

// nssState reads the certificates under the nickname of name in db
// ("certutil -L -a" prints each one as PEM) and compares their SHA-256
// fingerprints with fp.
func (s System) nssState(db, name, fp string) int {
	o, err := s.Output([]string{"certutil", "-L", "-d", "sql:" + db, "-n", nssNickname(name), "-a"})
	if err != nil {
		return nssNone
	}
	for {
		var block *pem.Block
		block, o = pem.Decode(o)
		if block == nil {
			return nssOther
		}
		sum := sha256.Sum256(block.Bytes)
		if block.Type == "CERTIFICATE" && strings.ToUpper(hex.EncodeToString(sum[:])) == fp {
			return nssSame
		}
	}
}
