package setup

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"
)

// Prompter asks the user questions.
type Prompter interface {
	// Choose asks for one of options and returns its index. def is the
	// index of the default answer.
	Choose(question string, options []string, def int) (int, error)
	// Ports asks for the HTTP and HTTPS port.
	Ports(question string, def Ports) (Ports, error)
}

// Interactive reports whether both stdin and stdout are terminals.
func Interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

const maxTries = 3

type terminalPrompter struct {
	in  *bufio.Reader
	out io.Writer
}

// TerminalPrompter reads plain lines from in. Enter takes the default. An
// invalid answer is asked again; after three invalid answers (or at the end
// of the input) the default is used.
func TerminalPrompter(in io.Reader, out io.Writer) Prompter {
	return &terminalPrompter{in: bufio.NewReader(in), out: out}
}

// readLine returns the trimmed line. eof is true when the input has ended
// and no text was read.
func (p *terminalPrompter) readLine() (line string, eof bool) {
	s, err := p.in.ReadString('\n')
	if err != nil && strings.TrimSpace(s) == "" {
		return "", true
	}
	return strings.TrimSpace(s), false
}

func (p *terminalPrompter) Choose(question string, options []string, def int) (int, error) {
	if len(options) == 0 {
		return 0, errors.New("no options to choose from")
	}
	if def < 0 || def >= len(options) {
		def = 0
	}
	var b strings.Builder
	b.WriteString(question)
	for i, o := range options {
		fmt.Fprintf(&b, " [%d] %s ", i+1, o)
	}
	fmt.Fprintf(&b, " (default %d): ", def+1)
	text := b.String()
	for try := 0; try < maxTries; try++ {
		fmt.Fprint(p.out, text)
		line, eof := p.readLine()
		if eof {
			fmt.Fprintln(p.out)
			return def, nil
		}
		if line == "" {
			return def, nil
		}
		if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
		fmt.Fprintf(p.out, "Please type a number from 1 to %d.\n", len(options))
	}
	return def, nil
}

func (p *terminalPrompter) Ports(question string, def Ports) (Ports, error) {
	fmt.Fprintln(p.out, question)
	http := p.askPort("HTTP port", def.HTTP, 0)
	// The HTTPS default differs from the HTTP answer, so every fallback
	// (Enter, end of input, no valid answer) gives two different ports.
	https := p.askPort("HTTPS port", distinctPort(def.HTTPS, http), http)
	return Ports{HTTP: http, HTTPS: https}, nil
}

// askPort asks for one port. other is a port that the answer must not equal.
func (p *terminalPrompter) askPort(label string, def, other int) int {
	for try := 0; try < maxTries; try++ {
		fmt.Fprintf(p.out, "%s (default %d): ", label, def)
		line, eof := p.readLine()
		if eof {
			fmt.Fprintln(p.out)
			return def
		}
		if line == "" {
			return def
		}
		n, err := strconv.Atoi(line)
		switch {
		case err != nil || n < 1 || n > maxPort:
			fmt.Fprintln(p.out, "Please type a port from 1 to 65535.")
		case n == other:
			fmt.Fprintln(p.out, "The HTTPS port must differ from the HTTP port.")
		default:
			return n
		}
	}
	return def
}

// distinctPort returns def, or when def equals other the next port from 8444
// that differs from other (the rule of SuggestPorts, without a busy check).
func distinctPort(def, other int) int {
	if def != other {
		return def
	}
	port := 8444
	for port == other {
		port++
	}
	return port
}
