package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/dontfreakout/dev-proxy/internal/buildinfo"
	"github.com/dontfreakout/dev-proxy/internal/setup"
)

// Status prints the state of the proxy as "label: value" lines in a fixed
// order. It asks nothing, pulls nothing and changes nothing. It returns 0
// when the container runs, 3 when it does not run (also when it does not
// exist), and 1 with an error when the engine fails.
func (p *Proxy) Status(ctx context.Context) (int, error) {
	c, exists, err := p.container(ctx)
	if err != nil {
		return 1, err
	}
	line := func(label, value string) { fmt.Fprintf(p.Out, "%s: %s\n", label, value) }

	line("launcher", buildinfo.Version)
	line("engine", p.S.Endpoint.Desc)
	line("engine host", p.S.Endpoint.Host)
	line("container", p.S.Container)
	label := ""
	running := false
	if !exists {
		line("state", "not found")
	} else {
		running = c.State == "running"
		label = c.Labels["version"]
		line("state", c.State)
		line("image", c.Image)
		line("image version", orUnknown(label))
		ports := ContainerPorts(c, setup.Ports{})
		line("http port", portText(ports.HTTP))
		line("https port", portText(ports.HTTPS))
		line("restart policy", restartPolicy(c.RestartPolicy))
	}
	if running {
		line("vhosts", p.vhostCount(ctx))
		if ca := p.rootCALine(ctx); ca != "" {
			line("root CA", ca)
		}
	}
	state := "missing"
	if p.ConfigExists {
		state = "exists"
	}
	line("config file", p.ConfigPath+" ("+state+")")
	if p.Notes != nil {
		for _, n := range p.Notes(ctx, label) {
			line("update", n)
		}
	}
	if !running {
		return 3, nil
	}
	return 0, nil
}

// UpdateNotes prints the update notes (see Notes) of the container, as the
// bash script did after "list" and after a start.
func (p *Proxy) UpdateNotes(ctx context.Context) {
	if p.Notes == nil {
		return
	}
	label := ""
	if c, ok, err := p.Client.Container(ctx, p.S.Container); err == nil && ok {
		label = c.Labels["version"]
	}
	for _, n := range p.Notes(ctx, label) {
		fmt.Fprintln(p.Out, n)
	}
}

// vhostCount counts the lines of "show-vhosts.sh --list". Exit code 1 means
// no vhosts (the script prints a message then).
func (p *Proxy) vhostCount(ctx context.Context) string {
	var out bytes.Buffer
	code, err := p.Client.Exec(ctx, p.S.Container, []string{"/app/show-vhosts.sh", "--list"}, false, &out, io.Discard)
	switch {
	case err != nil:
		return "unknown"
	case code == 1:
		return "0"
	case code != 0:
		return "unknown"
	}
	n := 0
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return strconv.Itoa(n)
}

// rootCALine returns the output of /app/check-root-ca.sh, or "" when the
// image has no such script (1.2.x) or the script fails.
func (p *Proxy) rootCALine(ctx context.Context) string {
	var out bytes.Buffer
	code, err := p.Client.Exec(ctx, p.S.Container, []string{"/app/check-root-ca.sh"}, false, &out, io.Discard)
	if err != nil || code != 0 {
		return ""
	}
	return strings.TrimSpace(out.String())
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func portText(n int) string {
	if n == 0 {
		return "unknown"
	}
	return strconv.Itoa(n)
}

func restartPolicy(s string) string {
	if s == "" {
		return "no"
	}
	return s
}
