// Package cli parses the command line of dev-proxy.
package cli

import (
	"strconv"
	"strings"
)

// Invocation is the result of Parse. A port of 0 means that no port was given.
type Invocation struct {
	Command       string // "start" when no command or an unknown word is given
	HTTPSPort     int
	HTTPPort      int
	Network       string
	Container     string
	Engine        string
	DryRun        bool
	Help          bool
	Version       bool
	PrepareUpdate bool
	Warnings      []string
}

// UsageError is a command-line error. Msg has no program name prefix.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

var commands = map[string]bool{
	"start": true, "list": true, "stop": true, "update": true, "uninstall": true,
	"status": true, "cert-install": true, "self-update": true,
}

// Parse reads the arguments (without the program name). The command can come
// before, between or after the options. -h/--help and -v/--version end the
// parse at once, as the bash launcher exits there. After --prepare-update the
// arguments are read leniently: errors are ignored.
func Parse(args []string, getenv func(string) string) (Invocation, error) {
	var inv Invocation
	var command string
	lenient := false

	fail := func(msg string) error {
		if lenient {
			return nil
		}
		return &UsageError{Msg: msg}
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		option, value, takesValue := arg, "", false

		switch {
		case arg == "-s" || arg == "-i" || arg == "-n" || arg == "-c" ||
			arg == "--secure" || arg == "--insecure" || arg == "--network" ||
			arg == "--container" || arg == "--engine":
			takesValue = true
			if i+1 >= len(args) || args[i+1] == "" {
				if err := fail("option " + option + " needs a value"); err != nil {
					return inv, err
				}
				continue
			}
			value = args[i+1]
			i++
		case len(arg) > 2 && arg[0] == '-' && strings.IndexByte("sinc", arg[1]) >= 0 && arg[1] != '-':
			takesValue = true
			option, value = arg[:2], arg[2:]
		case strings.HasPrefix(arg, "--secure=") || strings.HasPrefix(arg, "--insecure=") ||
			strings.HasPrefix(arg, "--network=") || strings.HasPrefix(arg, "--container=") ||
			strings.HasPrefix(arg, "--engine="):
			takesValue = true
			option, value, _ = strings.Cut(arg, "=")
			if value == "" {
				if err := fail("option " + option + " needs a value"); err != nil {
					return inv, err
				}
				continue
			}
		}

		if takesValue {
			var err error
			switch option {
			case "-s", "--secure":
				inv.HTTPSPort, err = port(value)
			case "-i", "--insecure":
				inv.HTTPPort, err = port(value)
			case "-n", "--network":
				inv.Network = value
			case "-c", "--container":
				inv.Container = value
			case "--engine":
				if value != "podman" && value != "docker" {
					err = &UsageError{Msg: "invalid engine " + value + " (use podman or docker)"}
				} else {
					inv.Engine = value
				}
			}
			if err != nil {
				if lenient {
					continue
				}
				return inv, err
			}
			continue
		}

		switch arg {
		case "-h", "--help":
			if lenient {
				continue
			}
			inv.Help = true
			return inv, nil
		case "-v", "--version":
			if lenient {
				continue
			}
			inv.Version = true
			return inv, nil
		case "--prepare-update":
			inv.PrepareUpdate = true
			lenient = true
		case "--dry-run":
			inv.DryRun = true
		case "--":
		default:
			if strings.HasPrefix(arg, "-") {
				if err := fail("unknown option " + arg); err != nil {
					return inv, err
				}
				continue
			}
			if command != "" {
				if err := fail("only one command is allowed: " + command + ", " + arg); err != nil {
					return inv, err
				}
				continue
			}
			command = arg
		}
	}

	if inv.PrepareUpdate {
		inv.Command = command
		if !commands[command] {
			inv.Command = "start"
		}
		if inv.DryRun && inv.Command != "cert-install" {
			inv.DryRun = false
		}
		return inv, nil
	}

	// Old scripts started the proxy for any other word: keep that, with a warning.
	switch {
	case command == "":
		command = "start"
	case !commands[command]:
		inv.Warnings = append(inv.Warnings, "Unknown command '"+command+"', starting the proxy (see --help).")
		command = "start"
	}
	inv.Command = command

	if inv.DryRun && command != "cert-install" {
		return inv, &UsageError{Msg: "option --dry-run works only with cert-install"}
	}

	// A port from the environment counts as given when no option gave one.
	// A bad value is ignored with a warning: the names are generic and may
	// be set for other tools.
	if inv.HTTPSPort == 0 {
		inv.HTTPSPort = envPort(getenv, "SECURE_PORT", &inv.Warnings)
	}
	if inv.HTTPPort == 0 {
		inv.HTTPPort = envPort(getenv, "INSECURE_PORT", &inv.Warnings)
	}
	return inv, nil
}

func envPort(getenv func(string) string, name string, warnings *[]string) int {
	if getenv == nil {
		return 0
	}
	v := getenv(name)
	if v == "" {
		return 0
	}
	n, err := port(v)
	if err != nil {
		*warnings = append(*warnings, "ignoring "+name+"="+v+": not a valid port")
		return 0
	}
	return n
}

// port reads a port of 1 to 65535 made of digits ("080" is 80).
func port(v string) (int, error) {
	bad := &UsageError{Msg: "invalid port " + v}
	if v == "" || strings.Trim(v, "0123456789") != "" {
		return 0, bad
	}
	n, err := strconv.Atoi(strings.TrimLeft(v, "0") + "0")
	if err != nil {
		return 0, bad
	}
	n /= 10
	if n < 1 || n > 65535 {
		return 0, bad
	}
	return n, nil
}
