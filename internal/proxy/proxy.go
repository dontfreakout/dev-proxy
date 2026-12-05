package proxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/dontfreakout/dev-proxy/internal/config"
	"github.com/dontfreakout/dev-proxy/internal/engine"
	"github.com/dontfreakout/dev-proxy/internal/setup"
	"github.com/dontfreakout/dev-proxy/internal/testhooks"
)

// ErrReported is returned when the command failed and its messages are
// printed already. The command exits 1 without a further message.
var ErrReported = errors.New("the error is reported")

const dashes = "-----------------------------------------------"

// Proxy runs the commands on one container. The messages are the texts of
// bash 1.3.0 (tests/fixtures/scripts/start-proxy-1.3.0.sh).
type Proxy struct {
	Client engine.Client
	S      Settings
	Out    io.Writer
	Err    io.Writer
	// Script names the launcher in messages, as $0 did in bash.
	Script string
	// Styled: Out is a terminal, so bold text is allowed.
	Styled bool
	Hooks  testhooks.Hooks
	// ConfigPath and ConfigExists tell Status about the config file.
	ConfigPath   string
	ConfigExists bool
	// Notes returns the update notes for a container image with the version
	// label imageLabel ("" without a container). nil: no notes.
	Notes func(ctx context.Context, imageLabel string) []string
}

func (p *Proxy) bold(s string) string {
	if p.Styled {
		return "\033[1m" + s + "\033[0m"
	}
	return s
}

func (p *Proxy) container(ctx context.Context) (engine.Container, bool, error) {
	c, ok, err := p.Client.Container(ctx, p.S.Container)
	if err != nil {
		return c, false, fmt.Errorf("cannot inspect the container %s: %w", p.S.Container, err)
	}
	return c, ok, nil
}

// Start creates the network when it is missing. Then it creates the
// container (with a pull first), starts a stopped container, or reports a
// running one. Only a new container pulls the image.
func (p *Proxy) Start(ctx context.Context) error {
	return p.ensure(ctx, true)
}

// Update replaces the container and the network with new ones from a
// freshly pulled image. The pull comes first, so a slow, interrupted or
// failed pull leaves the old proxy running (bash 1.3.0 removed first). A
// failed pull is only a warning: the new container then uses the local
// image. A failed stop keeps the old container.
func (p *Proxy) Update(ctx context.Context) error {
	p.Pull(ctx)
	if err := p.Uninstall(ctx); err != nil {
		return err
	}
	return p.ensure(ctx, false)
}

// ensure runs Start; pull says whether a new container pulls the image.
func (p *Proxy) ensure(ctx context.Context, pull bool) error {
	name, network := p.S.Container, p.S.Network
	ok, err := p.Client.NetworkExists(ctx, network)
	if err != nil {
		return fmt.Errorf("cannot inspect the network %s: %w", network, err)
	}
	if !ok {
		fmt.Fprintf(p.Out, "Network %s not found. Creating...\n", network)
		if err := p.Client.CreateNetwork(ctx, network); err != nil {
			return fmt.Errorf("cannot create the network %s: %w", network, err)
		}
	}

	c, exists, err := p.container(ctx)
	if err != nil {
		return err
	}
	switch {
	case !exists:
		fmt.Fprintf(p.Out, "Container %s not found. Creating...\n", name)
		if pull {
			p.Pull(ctx)
		}
		if err := p.Client.Create(ctx, Spec(p.S)); err != nil {
			return fmt.Errorf("cannot create the container %s: %w", name, err)
		}
		return p.start(ctx)
	case c.State != "running":
		fmt.Fprintf(p.Out, "Container %s not running. Starting...\n", name)
		return p.start(ctx)
	default:
		fmt.Fprintf(p.Out, "Container %s already running\n", name)
		return nil
	}
}

func (p *Proxy) start(ctx context.Context) error {
	if err := p.Client.Start(ctx, p.S.Container); err != nil {
		return fmt.Errorf("cannot start the container %s: %w", p.S.Container, err)
	}
	return nil
}

// Pull pulls the image. A failed pull (offline) is no error: the container
// is then created from the local image. The call log of the test harness
// gets the pull also when the NoPull hook skips it.
func (p *Proxy) Pull(ctx context.Context) {
	image := p.S.image()
	fmt.Fprintf(p.Out, "Pulling image %s\n", image)
	p.Hooks.Log("engine pull " + image)
	if p.Hooks.NoPull {
		return
	}
	if err := p.Client.Pull(ctx, image); err != nil {
		fmt.Fprintln(p.Err, err)
		fmt.Fprintf(p.Err, "Could not pull %s: using the local image.\n", image)
	}
}

// Stop stops the container. A missing container is no error. On a failure
// it prints the error of the engine and a message, and returns ErrReported.
func (p *Proxy) Stop(ctx context.Context) error {
	_, exists, err := p.container(ctx)
	if err != nil || !exists {
		return err
	}
	fmt.Fprintf(p.Out, "Stopping container %s\n", p.S.Container)
	if err := p.Client.Stop(ctx, p.S.Container); err != nil {
		fmt.Fprintln(p.Err, err)
		fmt.Fprintf(p.Err, "Could not stop the container %s.\n", p.S.Container)
		return ErrReported
	}
	return nil
}

// Uninstall stops and removes the container, then removes the network.
// It keeps a container that it could not stop. Network errors are ignored:
// the network may still have other containers.
func (p *Proxy) Uninstall(ctx context.Context) error {
	_, exists, err := p.container(ctx)
	if err != nil {
		return err
	}
	if exists {
		if err := p.Stop(ctx); err != nil {
			return err
		}
		fmt.Fprintf(p.Out, "Removing container %s\n", p.S.Container)
		if err := p.Client.Remove(ctx, p.S.Container); err != nil {
			return fmt.Errorf("cannot remove the container %s: %w", p.S.Container, err)
		}
	}
	if ok, err := p.Client.NetworkExists(ctx, p.S.Network); err == nil && ok {
		fmt.Fprintf(p.Out, "Removing network %s\n", p.S.Network)
		_ = p.Client.RemoveNetwork(ctx, p.S.Network)
	}
	return nil
}

// List prints the vhosts of the running container (the output of the
// image's show-vhosts.sh) between two lines, and the URLs of the vhost
// page. tty runs the script with a TTY: only when the output is a terminal.
// The URLs use the ports of the container; S.Ports only when the container
// does not tell them.
func (p *Proxy) List(ctx context.Context, tty bool) error {
	c, exists, err := p.container(ctx)
	if err != nil {
		return err
	}
	if !exists || c.State != "running" {
		fmt.Fprintf(p.Out, "Service not running. You can start it with %s\n", p.bold(p.Script))
		return nil
	}
	fmt.Fprintln(p.Out, "Showing available vhosts")
	fmt.Fprintln(p.Out, dashes)
	// show-vhosts.sh exits 1 when there are no vhosts, after its message.
	if _, err := p.Client.Exec(ctx, p.S.Container, []string{"/bin/bash", "-c", "/app/show-vhosts.sh"}, tty, p.Out, p.Err); err != nil {
		fmt.Fprintln(p.Err, err)
	}
	fmt.Fprintln(p.Out, dashes)
	ports := ContainerPorts(c, p.S.Ports)
	fmt.Fprintf(p.Out, "You can see the list of vhosts at http://localhost:%d or https://localhost:%d\n", ports.HTTP, ports.HTTPS)
	return nil
}

// ContainerPorts returns the ports of c: HTTP_PORT and HTTPS_PORT of its
// environment, else its host ports (config.FromContainer rules). A port
// that c does not tell comes from def.
func ContainerPorts(c engine.Container, def setup.Ports) setup.Ports {
	f := config.FromContainer(c, engine.Endpoint{}, nil)
	out := setup.Ports{HTTP: f.HTTPPort, HTTPS: f.HTTPSPort}
	if out.HTTP == 0 {
		out.HTTP = def.HTTP
	}
	if out.HTTPS == 0 {
		out.HTTPS = def.HTTPS
	}
	return out
}

// WarnRootCA prints a warning when the root CA expires within 30 days or
// has expired. The check runs in the container (the host user may not own
// the files). Images 1.2.x have no check script: then it prints nothing.
func (p *Proxy) WarnRootCA(ctx context.Context) {
	p.Hooks.Log("engine exec " + p.S.Container + " /app/check-root-ca.sh")
	var out bytes.Buffer
	code, err := p.Client.Exec(ctx, p.S.Container, []string{"/app/check-root-ca.sh"}, false, &out, io.Discard)
	if err != nil || code != 0 {
		return
	}
	for _, l := range rootCAWarning(strings.TrimRight(out.String(), "\n"), p.S.CertsDir, p.Script) {
		fmt.Fprintln(p.Err, l)
	}
}
