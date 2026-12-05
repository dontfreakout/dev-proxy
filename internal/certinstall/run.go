package certinstall

import (
	"bytes"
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
	systemDone := sys.systemInstalled(crt, name, data, fp)
	for _, s := range steps {
		switch {
		case s.DB == "" && systemDone:
		case s.DB != "" && sys.nssInstalled(s.DB, name):
			fmt.Fprintf(out, "The root CA is already in the NSS database %s. Skipped.\n", s.DB)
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

// systemInstalled tells whether the system trust store has the certificate
// already. It knows only the anchor file (Linux) and the keychain (macOS).
func (s System) systemInstalled(crt, name string, data []byte, fp string) bool {
	if s.OS.GOOS == "darwin" {
		o, err := s.Output([]string{"security", "find-certificate", "-a", "-Z", keychain})
		return err == nil && bytes.Contains(bytes.ToUpper(o), []byte(fp))
	}
	anchor := AnchorPath(s.OS, name)
	if anchor == "" {
		return false
	}
	have, err := s.ReadFile(anchor)
	return err == nil && bytes.Equal(have, data)
}

func (s System) nssInstalled(db, name string) bool {
	_, err := s.Output([]string{"certutil", "-L", "-d", "sql:" + db, "-n", nssNickname(name)})
	return err == nil
}
