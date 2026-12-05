// Package enginetest holds an in-memory engine.Client for tests.
package enginetest

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/dontfreakout/dev-proxy/internal/engine"
)

// ExecResult is the answer of Fake to an exec command.
type ExecResult struct {
	Stdout string
	Stderr string
	Exit   int
	Err    error // returned by Exec instead of the exit code
}

// Fake is an engine.Client that keeps containers and networks in memory.
//
// Set the exported fields before the code under test runs. Calls record
// strings in Calls, in order:
//
//	"pull <image>", "create <name>", "start <name>", "stop <name>",
//	"remove <name>", "network create <name>", "network remove <name>",
//	"exec <name> <cmd...>", "exec -t <name> <cmd...>" (with a TTY)
//
// The read calls Container and NetworkExists are not recorded.
//
// A missing object gives an error that wraps cerrdefs.ErrNotFound, and an
// object that exists already (or a container that does not run, for exec)
// one that wraps cerrdefs.ErrConflict, as the real client does.
type Fake struct {
	// Errors maps an operation to the error it returns. The keys are "container",
	// "network exists", "network create", "network remove", "create", "start",
	// "stop", "remove", "pull" and "exec". The call is still recorded, but
	// the state does not change.
	Errors map[string]error
	// ExecResults maps a command (the words joined with one space) to its
	// result. A command that is not in the map ends with exit code 0 and no output.
	ExecResults map[string]ExecResult
	// Containers and Networks hold the state. Fill them to start with objects.
	Containers map[string]engine.Container
	Networks   map[string]bool
	// Calls is the list of recorded calls.
	Calls []string

	mu sync.Mutex
}

var _ engine.Client = (*Fake)(nil)

// New returns an empty Fake.
func New() *Fake {
	return &Fake{
		Errors:      map[string]error{},
		ExecResults: map[string]ExecResult{},
		Containers:  map[string]engine.Container{},
		Networks:    map[string]bool{},
	}
}

// Recorded returns a copy of the recorded calls.
func (f *Fake) Recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.Calls...)
}

// record adds a call and returns the configured error for op. The caller holds f.mu.
func (f *Fake) record(op, call string) error {
	if call != "" {
		f.Calls = append(f.Calls, call)
	}
	return f.Errors[op]
}

func (f *Fake) init() {
	if f.Containers == nil {
		f.Containers = map[string]engine.Container{}
	}
	if f.Networks == nil {
		f.Networks = map[string]bool{}
	}
}

func (f *Fake) Container(_ context.Context, name string) (engine.Container, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("container", ""); err != nil {
		return engine.Container{}, false, err
	}
	c, ok := f.Containers[name]
	return c, ok, nil
}

func (f *Fake) NetworkExists(_ context.Context, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("network exists", ""); err != nil {
		return false, err
	}
	return f.Networks[name], nil
}

func (f *Fake) CreateNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.init()
	if err := f.record("network create", "network create "+name); err != nil {
		return err
	}
	if f.Networks[name] {
		return fmt.Errorf("network %s already exists: %w", name, cerrdefs.ErrConflict)
	}
	f.Networks[name] = true
	return nil
}

func (f *Fake) RemoveNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.init()
	if err := f.record("network remove", "network remove "+name); err != nil {
		return err
	}
	if !f.Networks[name] {
		return fmt.Errorf("network %s not found: %w", name, cerrdefs.ErrNotFound)
	}
	delete(f.Networks, name)
	return nil
}

// Create adds a container in the state "created".
func (f *Fake) Create(_ context.Context, spec engine.CreateSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.init()
	if err := f.record("create", "create "+spec.Name); err != nil {
		return err
	}
	if _, ok := f.Containers[spec.Name]; ok {
		return fmt.Errorf("container name %s is already in use: %w", spec.Name, cerrdefs.ErrConflict)
	}
	c := engine.Container{
		Name:          spec.Name,
		State:         "created",
		Image:         spec.Image,
		Env:           map[string]string{},
		RestartPolicy: spec.RestartPolicy,
	}
	for _, kv := range spec.Env {
		k, v, _ := strings.Cut(kv, "=")
		c.Env[k] = v
	}
	for _, p := range spec.Ports {
		c.HostPorts = append(c.HostPorts, strconv.Itoa(p))
	}
	f.Containers[spec.Name] = c
	return nil
}

func (f *Fake) setState(op, name, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.init()
	if err := f.record(op, op+" "+name); err != nil {
		return err
	}
	c, ok := f.Containers[name]
	if !ok {
		return notFound(name)
	}
	c.State = state
	f.Containers[name] = c
	return nil
}

func (f *Fake) Start(_ context.Context, name string) error {
	return f.setState("start", name, "running")
}

func (f *Fake) Stop(_ context.Context, name string) error {
	return f.setState("stop", name, "exited")
}

func (f *Fake) Remove(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.init()
	if err := f.record("remove", "remove "+name); err != nil {
		return err
	}
	if _, ok := f.Containers[name]; !ok {
		return notFound(name)
	}
	delete(f.Containers, name)
	return nil
}

func (f *Fake) Pull(_ context.Context, image string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.record("pull", "pull "+image)
}

// Exec answers from ExecResults. The container must exist and run.
func (f *Fake) Exec(_ context.Context, name string, cmd []string, tty bool, stdout, stderr io.Writer) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(cmd, " ")
	call := "exec " + name + " " + line
	if tty {
		call = "exec -t " + name + " " + line
	}
	if err := f.record("exec", call); err != nil {
		return -1, err
	}
	c, ok := f.Containers[name]
	if !ok {
		return -1, notFound(name)
	}
	if c.State != "running" {
		return -1, fmt.Errorf("container %s is not running: %w", name, cerrdefs.ErrConflict)
	}
	res := f.ExecResults[line]
	if res.Err != nil {
		return -1, res.Err
	}
	if stdout != nil {
		_, _ = io.WriteString(stdout, res.Stdout)
	}
	if stderr != nil {
		_, _ = io.WriteString(stderr, res.Stderr)
	}
	return res.Exit, nil
}

func (f *Fake) Close() error { return nil }

func notFound(name string) error {
	return fmt.Errorf("container %s not found: %w", name, cerrdefs.ErrNotFound)
}
