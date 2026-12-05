package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/dontfreakout/dev-proxy/internal/versions"
)

// MinAPIVersion is the oldest engine API the launcher works with.
const MinAPIVersion = "1.40"

// Container is what the launcher needs to know about a container.
type Container struct {
	Name          string
	State         string // "running", "exited", "created", ...
	Image         string
	Env           map[string]string
	Labels        map[string]string
	HostPorts     []string // host ports of the port bindings, sorted by container port
	RestartPolicy string   // "", "no", "unless-stopped", ...
}

// CreateSpec describes a container to create. Every port in Ports is
// published as P/tcp on host port P on all interfaces.
type CreateSpec struct {
	Name          string
	Image         string
	Network       string
	Env           []string // KEY=value
	Ports         []int
	Binds         []string
	SecurityOpt   []string
	RestartPolicy string
	Cmd           []string // empty: the command of the image
}

// Client is the engine operations of the launcher.
type Client interface {
	// Container returns the container with name. The bool is false when it does not exist.
	Container(ctx context.Context, name string) (Container, bool, error)
	NetworkExists(ctx context.Context, name string) (bool, error)
	CreateNetwork(ctx context.Context, name string) error
	RemoveNetwork(ctx context.Context, name string) error
	// Create creates a container. It does not start it.
	Create(ctx context.Context, spec CreateSpec) error
	Start(ctx context.Context, name string) error
	Stop(ctx context.Context, name string) error
	// Remove removes a container, also when it runs.
	Remove(ctx context.Context, name string) error
	// Pull pulls image and waits until the pull ends.
	Pull(ctx context.Context, image string) error
	// Exec runs cmd in a running container and returns its exit code. With
	// tty the output is one raw stream on stdout. Without tty stdout and
	// stderr are separate.
	Exec(ctx context.Context, name string, cmd []string, tty bool, stdout, stderr io.Writer) (int, error)
	Close() error
}

// mobyClient implements Client on the moby API.
type mobyClient struct {
	cli  *client.Client
	sys  System
	kind Kind
}

// connectTimeout limits the first ping of Connect, so that a socket that
// accepts connections but never answers cannot hang the launcher.
var connectTimeout = 5 * time.Second

// Connect connects to the engine at ep, negotiates the API version and
// checks that it is at least MinAPIVersion.
func Connect(ctx context.Context, ep Endpoint, sys System) (Client, error) {
	cli, err := client.New(client.WithHost(ep.Host))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ep.Desc, err)
	}
	pctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	ping, err := cli.Ping(pctx, client.PingOptions{NegotiateAPIVersion: true})
	// The negotiation fails on an API below the minimum with the moby
	// text; the version check comes first, so the message names ours.
	if ping.APIVersion != "" && versions.Compare(ping.APIVersion, MinAPIVersion) < 0 {
		_ = cli.Close()
		return nil, fmt.Errorf("%s uses engine API %s; dev-proxy needs %s or later (Docker 19.03, Podman 3)",
			ep.Desc, ping.APIVersion, MinAPIVersion)
	}
	if err != nil {
		_ = cli.Close()
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return nil, fmt.Errorf("%s at %s did not answer within %s", ep.Desc, ep.Host, connectTimeout)
		}
		return nil, fmt.Errorf("%s: %w", ep.Desc, err)
	}
	return &mobyClient{cli: cli, sys: sys, kind: ep.Kind}, nil
}

func (c *mobyClient) Close() error { return c.cli.Close() }

func (c *mobyClient) Container(ctx context.Context, name string) (Container, bool, error) {
	res, err := c.cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return Container{}, false, nil
		}
		return Container{}, false, err
	}
	r := res.Container
	out := Container{
		Name: strings.TrimPrefix(r.Name, "/"),
		Env:  map[string]string{},
	}
	if r.State != nil {
		out.State = string(r.State.Status)
	}
	if r.Config != nil {
		out.Image = r.Config.Image
		out.Labels = r.Config.Labels
		for _, kv := range r.Config.Env {
			k, v, _ := strings.Cut(kv, "=")
			out.Env[k] = v
		}
	}
	if r.HostConfig != nil {
		out.RestartPolicy = string(r.HostConfig.RestartPolicy.Name)
		out.HostPorts = hostPorts(r.HostConfig.PortBindings)
	}
	return out, true, nil
}

func hostPorts(m network.PortMap) []string {
	ports := make([]network.Port, 0, len(m))
	for p := range m {
		ports = append(ports, p)
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Num() < ports[j].Num() })
	var out []string
	for _, p := range ports {
		for _, b := range m[p] {
			out = append(out, b.HostPort)
		}
	}
	return out
}

func (c *mobyClient) NetworkExists(ctx context.Context, name string) (bool, error) {
	_, err := c.cli.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (c *mobyClient) CreateNetwork(ctx context.Context, name string) error {
	_, err := c.cli.NetworkCreate(ctx, name, client.NetworkCreateOptions{Driver: "bridge"})
	return err
}

func (c *mobyClient) RemoveNetwork(ctx context.Context, name string) error {
	_, err := c.cli.NetworkRemove(ctx, name, client.NetworkRemoveOptions{})
	return err
}

func (c *mobyClient) Create(ctx context.Context, spec CreateSpec) error {
	exposed := network.PortSet{}
	bindings := network.PortMap{}
	for _, n := range spec.Ports {
		p, err := network.ParsePort(strconv.Itoa(n) + "/tcp")
		if err != nil {
			return fmt.Errorf("invalid port %d: %w", n, err)
		}
		exposed[p] = struct{}{}
		// An empty HostIP binds the port on all interfaces.
		bindings[p] = []network.PortBinding{{HostIP: netip.Addr{}, HostPort: strconv.Itoa(n)}}
	}
	_, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: spec.Name,
		Config: &container.Config{
			Image:        spec.Image,
			Env:          spec.Env,
			Cmd:          spec.Cmd,
			ExposedPorts: exposed,
		},
		HostConfig: &container.HostConfig{
			NetworkMode:   container.NetworkMode(spec.Network),
			PortBindings:  bindings,
			Binds:         spec.Binds,
			SecurityOpt:   spec.SecurityOpt,
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyMode(spec.RestartPolicy)},
		},
		NetworkingConfig: &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{spec.Network: {}},
		},
	})
	return err
}

func (c *mobyClient) Start(ctx context.Context, name string) error {
	_, err := c.cli.ContainerStart(ctx, name, client.ContainerStartOptions{})
	return err
}

func (c *mobyClient) Stop(ctx context.Context, name string) error {
	_, err := c.cli.ContainerStop(ctx, name, client.ContainerStopOptions{})
	return err
}

func (c *mobyClient) Remove(ctx context.Context, name string) error {
	_, err := c.cli.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true})
	return err
}

func (c *mobyClient) Pull(ctx context.Context, image string) error {
	resp, err := c.cli.ImagePull(ctx, image, client.ImagePullOptions{
		RegistryAuth: RegistryAuth(image, c.kind, c.sys),
	})
	if err != nil {
		return err
	}
	defer func() { _ = resp.Close() }()
	return readPullStream(resp)
}

// pullLine is a line of the pull progress stream. Docker sets error and
// errorDetail. Podman can set only error, or write an error body
// (cause, message, response) into a stream that already answered 200.
type pullLine struct {
	Error       string `json:"error"`
	ErrorDetail *struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
	Message  string `json:"message"`
	Response int    `json:"response"`
}

// readPullStream reads the stream to its end. It returns the first error
// that the engine reports in any of these forms.
func readPullStream(r io.Reader) error {
	dec := json.NewDecoder(r)
	var first error
	for {
		var l pullLine
		if err := dec.Decode(&l); err != nil {
			if err == io.EOF {
				return first
			}
			if first != nil {
				return first
			}
			return fmt.Errorf("read pull progress: %w", err)
		}
		if first != nil {
			continue // keep draining
		}
		switch {
		case l.ErrorDetail != nil && l.ErrorDetail.Message != "":
			first = errors.New(l.ErrorDetail.Message)
		case l.Error != "":
			first = errors.New(l.Error)
		case l.ErrorDetail != nil:
			first = errors.New("pull failed")
		case l.Message != "" && l.Response >= 400:
			first = errors.New(l.Message)
		}
	}
}

const (
	execPollInterval = 50 * time.Millisecond
	execPollTimeout  = 10 * time.Second
)

func (c *mobyClient) Exec(ctx context.Context, name string, cmd []string, tty bool, stdout, stderr io.Writer) (int, error) {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	created, err := c.cli.ExecCreate(ctx, name, client.ExecCreateOptions{
		Cmd:          cmd,
		TTY:          tty,
		AttachStdout: true,
		AttachStderr: !tty, // a TTY has one stream
	})
	if err != nil {
		return -1, err
	}
	att, err := c.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: tty})
	if err != nil {
		return -1, err
	}
	defer att.Close()
	if tty {
		_, err = io.Copy(stdout, att.Reader)
	} else {
		_, err = stdcopy.StdCopy(stdout, stderr, att.Reader)
	}
	if err != nil {
		return -1, err
	}
	// The stream ends before the engine records the exit code.
	deadline := time.Now().Add(execPollTimeout)
	for {
		res, err := c.cli.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
		if err != nil {
			return -1, err
		}
		if !res.Running {
			return res.ExitCode, nil
		}
		if time.Now().After(deadline) {
			return -1, fmt.Errorf("exec in %s did not end", name)
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(execPollInterval):
		}
	}
}
