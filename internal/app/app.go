// Package app runs one launcher command: it parses the arguments, chooses
// the engine and the settings, keeps the config file, and calls the proxy
// operations.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/term"

	"github.com/dontfreakout/dev-proxy/internal/buildinfo"
	"github.com/dontfreakout/dev-proxy/internal/certinstall"
	"github.com/dontfreakout/dev-proxy/internal/cli"
	"github.com/dontfreakout/dev-proxy/internal/config"
	"github.com/dontfreakout/dev-proxy/internal/engine"
	"github.com/dontfreakout/dev-proxy/internal/proxy"
	"github.com/dontfreakout/dev-proxy/internal/setup"
	"github.com/dontfreakout/dev-proxy/internal/testhooks"
	"github.com/dontfreakout/dev-proxy/internal/update"
)

// The default names. DEV_PROXY_TEST_DEFAULT_CONTAINER and
// DEV_PROXY_TEST_DEFAULT_NETWORK replace them in tests.
const (
	defaultContainer = "dev-proxy"
	defaultNetwork   = "proxy_network"
)

// Env is everything a run takes from the system. Tests replace it.
type Env struct {
	Getenv func(string) string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Home   string
	// Script names the launcher in messages: DEV_PROXY_SCRIPT (set by the
	// bootstrap), else the path of the binary. Bash used $0.
	Script string
	// Terminal: Stdout is a terminal (text styles, exec with a TTY).
	Terminal bool
	// Interactive: Stdin and Stdout are terminals. Only then the launcher
	// asks questions.
	Interactive bool
	// Prompt asks the setup questions. nil: setup.TerminalPrompter(Stdin, Stdout).
	Prompt setup.Prompter
	// Discover returns the engines that answer and the ones that did not.
	// pinned is the "host" of the config file, or "".
	Discover func(ctx context.Context, pinned string) ([]engine.Endpoint, []engine.Attempt)
	// Connect opens a client for an endpoint.
	Connect func(ctx context.Context, ep engine.Endpoint) (engine.Client, error)
	// SuggestPorts suggests the ports of a first setup. It may probe
	// localhost, so it runs only when the question is asked.
	SuggestPorts func(ep engine.Endpoint) setup.Ports
	// BeforeUpdate runs first in "update", before the engine is used, with
	// the original arguments: the place of the launcher self-update and the
	// hand-over to a newer version. done ends the run with code. nil: the
	// update goes on with the container at once.
	BeforeUpdate func(ctx context.Context, args []string) (code int, done bool)
	// Environ returns the environment that the hand-over passes on.
	// nil: os.Environ.
	Environ func() []string
	// Handover replaces the process with the newer launcher after a
	// self-update in "update" (update.Handover). It returns only on a
	// failure. nil: update.Handover.
	Handover func(script string, args, env []string) error
	// Cert is the system that cert-install changes and reads. nil:
	// certinstall.OSSystem.
	Cert *certinstall.System
}

// OSEnv returns the Env of the real system.
func OSEnv() Env {
	sys := engine.OSSystem()
	script := os.Getenv("DEV_PROXY_SCRIPT")
	if script == "" {
		script = os.Args[0]
	}
	env := Env{
		Getenv:      os.Getenv,
		Stdin:       os.Stdin,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		Home:        sys.Home,
		Script:      script,
		Terminal:    term.IsTerminal(int(os.Stdout.Fd())),
		Interactive: setup.Interactive(),
		Discover: func(ctx context.Context, pinned string) ([]engine.Endpoint, []engine.Attempt) {
			return engine.Discover(ctx, sys, pinned)
		},
		Connect: func(ctx context.Context, ep engine.Endpoint) (engine.Client, error) {
			return engine.Connect(ctx, ep, sys)
		},
		SuggestPorts: func(ep engine.Endpoint) setup.Ports {
			return setup.SuggestPorts(ep, runtime.GOOS, setup.OSUnprivStart, setup.OSInUse)
		},
		Environ:  os.Environ,
		Handover: update.Handover,
	}
	env.BeforeUpdate = selfUpdateFirst(env)
	return env
}

// Run runs the command of args (without the program name) and returns the
// exit code.
func Run(ctx context.Context, args []string, env Env) int {
	r := &runner{env: env}
	inv, err := cli.Parse(args, env.Getenv)
	if err != nil {
		var ue *cli.UsageError
		if errors.As(err, &ue) {
			fmt.Fprintf(env.Stderr, "%s: %s\n", env.Script, ue.Msg)
			fmt.Fprintf(env.Stderr, "Run '%s --help' for help.\n", env.Script)
			return 1
		}
		return r.fail(err)
	}
	switch {
	case inv.Help:
		fmt.Fprint(env.Stdout, cli.Usage(env.Script, env.Terminal))
		return 0
	case inv.Version:
		fmt.Fprintln(env.Stdout, "dev-proxy version "+buildinfo.Version)
		return 0
	case inv.PrepareUpdate:
		return r.prepareUpdate(ctx, inv)
	}
	for _, w := range inv.Warnings {
		fmt.Fprintln(env.Stderr, w)
	}

	switch inv.Command {
	case "start", "list", "stop", "uninstall", "status":
	case "self-update":
		return r.selfUpdate(ctx)
	case "cert-install":
		return r.certInstall(ctx, inv)
	case "update":
		if env.BeforeUpdate != nil {
			if code, done := env.BeforeUpdate(ctx, args); done {
				return code
			}
		}
	default:
		return r.fail(fmt.Errorf("the command %s is not available in this version", inv.Command))
	}
	return r.proxyCommand(ctx, inv)
}

type runner struct {
	env Env
}

// fail prints err (unless it is printed already) and returns exit code 1.
func (r *runner) fail(err error) int {
	if !errors.Is(err, proxy.ErrReported) {
		fmt.Fprintf(r.env.Stderr, "%s: %v\n", r.env.Script, err)
	}
	return 1
}

// save writes the config file. A failure is a warning: the proxy still runs.
func (r *runner) save(path string, f config.File) bool {
	if err := config.Save(path, f); err != nil {
		fmt.Fprintf(r.env.Stderr, "%s: %v\n", r.env.Script, err)
		return false
	}
	return true
}

func (r *runner) bold(s string) string {
	if r.env.Terminal {
		return "\033[1m" + s + "\033[0m"
	}
	return s
}

// proxyCommand runs start, list, stop, uninstall and the container part of
// update.
func (r *runner) proxyCommand(ctx context.Context, inv cli.Invocation) int {
	env := r.env
	hooks := testhooks.FromEnv(env.Getenv)
	defContainer, defNetwork := defaultNames(hooks)
	name, network := inv.Container, inv.Network
	if name == "" {
		name = defContainer
	}
	if network == "" {
		network = defNetwork
	}
	// The config file belongs to the configured (default) container and
	// network: only their runs write it, and only they take its ports.
	// Its engine is the user's choice for every run.
	configured := name == defContainer && network == defNetwork

	cfgPath := config.Path(env.Getenv, env.Home)
	file, fileExists, err := config.Load(cfgPath)
	if err != nil {
		return r.fail(err) // never overwrite a file that cannot be read
	}

	// Questions only for the setup of the configured container, and only
	// for the commands that create it.
	creates := inv.Command == "start" || inv.Command == "update"
	ask := env.Interactive && configured && creates
	var prompt setup.Prompter
	if ask {
		prompt = env.Prompt
		if prompt == nil {
			prompt = setup.TerminalPrompter(env.Stdin, env.Stdout)
		}
	}

	conns := &connections{connect: env.Connect}
	defer conns.close()
	found, attempts := env.Discover(ctx, file.Host)
	var withContainer []engine.Endpoint
	if !engineChosen(inv, file) && needsCheck(found, attempts) {
		withContainer, err = conns.withContainer(ctx, found, attempts, name)
		if err != nil {
			return r.fail(err)
		}
	}
	ep, err := setup.ChooseEngine(setup.EngineInputs{
		Option:        inv.Engine,
		FileEngine:    file.Engine,
		FileHost:      file.Host,
		ConfigPath:    cfgPath,
		WithContainer: withContainer,
		Found:         found,
		Attempts:      attempts,
		Interactive:   ask,
		Prompt:        prompt,
	})
	if err != nil {
		return r.fail(err)
	}
	client, err := conns.get(ctx, ep)
	if err != nil {
		return r.fail(err)
	}

	if inv.Command == "status" {
		// Status only reads: no certs folder, no config import, no pull.
		p := r.newProxy(client, proxy.Settings{
			Endpoint:  ep,
			Container: name,
			Network:   network,
			Image:     proxy.ImageName(env.Getenv),
		}, hooks)
		p.ConfigPath, p.ConfigExists = cfgPath, fileExists
		code, err := p.Status(ctx)
		if err != nil {
			return r.fail(err)
		}
		return code
	}

	// Like "mkdir -p" in bash: the container mounts this folder.
	certs := filepath.Join(filepath.Dir(cfgPath), "certs")
	if err := os.MkdirAll(certs, 0o755); err != nil {
		return r.fail(fmt.Errorf("cannot create %s: %w", certs, err))
	}

	c, exists, err := client.Container(ctx, name)
	if err != nil {
		return r.fail(fmt.Errorf("cannot inspect the container %s: %w", name, err))
	}

	// First launcher run with a container made by an old script or another
	// launcher: keep its settings.
	if configured && !fileExists && exists {
		file = config.FromContainer(c, ep, found)
		if r.save(cfgPath, file) {
			fmt.Fprintf(env.Stdout, "Imported the settings of the container %s into %s\n", name, cfgPath)
		}
		fileExists = true
	}

	option := setup.Ports{HTTP: inv.HTTPPort, HTTPS: inv.HTTPSPort}
	var filePorts setup.Ports
	if configured {
		filePorts = setup.Ports{HTTP: file.HTTPPort, HTTPS: file.HTTPSPort}
	}
	var have *setup.Ports
	if exists {
		p := proxy.ContainerPorts(c, setup.Ports{})
		have = &p
	}
	firstSetup := !fileExists && !exists
	var suggest setup.Ports
	if firstSetup && ask && option == (setup.Ports{}) && env.SuggestPorts != nil {
		suggest = env.SuggestPorts(ep)
	}
	ports := setup.ChoosePorts(setup.PortInputs{
		Option:      option,
		File:        filePorts,
		Container:   have,
		FirstSetup:  firstSetup,
		Interactive: ask,
		Suggest:     suggest,
		Default:     defaultPorts(ep),
		Prompt:      prompt,
	})

	p := r.newProxy(client, proxy.Settings{
		Endpoint:  ep,
		Container: name,
		Network:   network,
		Image:     proxy.ImageName(env.Getenv),
		CertsDir:  certs,
		Ports:     ports,
	}, hooks)

	switch inv.Command {
	case "list":
		if err = p.List(ctx, env.Terminal); err == nil {
			p.UpdateNotes(ctx)
		}
	case "stop":
		err = p.Stop(ctx)
	case "uninstall":
		err = p.Uninstall(ctx)
	case "update":
		// The new container gets a freshly pulled image. Update pulls
		// before it removes the old container and network.
		if configured {
			r.save(cfgPath, fileFor(ep, found, ports, file))
		}
		if err = p.Update(ctx); err == nil {
			p.WarnRootCA(ctx)
		}
	default: // start
		if configured && !exists {
			r.save(cfgPath, fileFor(ep, found, ports, file))
		}
		if err = p.Start(ctx); err == nil {
			if exists {
				r.portsNote(name, *have, option, filePorts, cfgPath)
			}
			p.WarnRootCA(ctx)
			p.UpdateNotes(ctx)
		}
	}
	if err != nil {
		return r.fail(err)
	}
	return 0
}

// defaultNames returns the names of the configured container and network:
// dev-proxy and proxy_network, or the test names of hooks.
func defaultNames(hooks testhooks.Hooks) (container, network string) {
	container, network = defaultContainer, defaultNetwork
	if hooks.DefaultContainer != "" {
		container = hooks.DefaultContainer
	}
	if hooks.DefaultNetwork != "" {
		network = hooks.DefaultNetwork
	}
	return container, network
}

// prepareUpdate is "--prepare-update <original arguments>", the contract of
// the hand-over from bash 1.3.0: the old script runs it (through the
// bootstrap) before it hands "update" over to this version. It checks,
// without changing anything, that this version can update the container
// named by the arguments (-c, else the default name):
//
//   - exit 0 when the container is on an engine that this version can use
//     (a unix socket with engine API 1.40 or later: Connect checks it);
//   - exit 0 when no usable engine has the container, at least one usable
//     engine answers, and no engine could hold it unseen;
//   - else exit 1 with one line that names the problem.
//
// An engine that answers but cannot be used (API too old, inspect fails),
// or a Docker endpoint that is not a unix socket, could hold the container:
// then the old script must keep the update.
func (r *runner) prepareUpdate(ctx context.Context, inv cli.Invocation) int {
	env := r.env
	name := inv.Container
	if name == "" {
		name, _ = defaultNames(testhooks.FromEnv(env.Getenv))
	}
	conns := &connections{connect: env.Connect}
	defer conns.close()
	found, attempts := env.Discover(ctx, "")

	var problems []string
	usable := 0
	for _, ep := range found {
		cl, err := conns.get(ctx, ep)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		usable++
		_, ok, err := cl.Container(ctx, name)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", ep.Desc, err))
			continue
		}
		if ok {
			return 0
		}
	}
	for _, a := range attempts {
		// engine.Discover reports a Docker endpoint that it cannot use
		// (DOCKER_HOST or a context that is not unix://) as host "docker".
		// A missing or closed socket is no engine.
		if a.Host == "docker" {
			problems = append(problems, a.Err.Error())
		}
	}
	if len(problems) > 0 {
		fmt.Fprintf(env.Stderr, "dev-proxy: cannot reach the engine of container %s: %s\n", name, singleLine(problems[0]))
		return 1
	}
	if usable > 0 {
		return 0
	}
	tried := make([]string, len(attempts))
	for i, a := range attempts {
		tried[i] = a.Host + ": " + singleLine(a.Err.Error())
	}
	msg := "dev-proxy: no container engine found. Start Podman or Docker."
	if len(tried) > 0 {
		msg += " Tried " + strings.Join(tried, "; ")
	}
	fmt.Fprintln(env.Stderr, msg)
	return 1
}

// singleLine joins the lines of s with spaces: the bootstrap shows one line.
func singleLine(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
}

// newProxy returns the Proxy on client, with the update check of this run.
func (r *runner) newProxy(client engine.Client, s proxy.Settings, hooks testhooks.Hooks) *proxy.Proxy {
	env := r.env
	return &proxy.Proxy{
		Client: client,
		S:      s,
		Out:    env.Stdout,
		Err:    env.Stderr,
		Script: env.Script,
		Styled: env.Terminal,
		Hooks:  hooks,
		Notes: func(ctx context.Context, imageLabel string) []string {
			return update.CheckForUpdates(ctx, update.HTTPClient(hooks), hooks, buildinfo.Version,
				imageLabel, env.Getenv("DEV_PROXY_IMAGE") != "", env.Script, env.Terminal)
		},
	}
}

// portsNote prints a note when the ports of an existing container differ
// from the options or the config file: an existing container always starts
// as it is, and "update" applies new ports.
func (r *runner) portsNote(name string, have, option, file setup.Ports, cfgPath string) {
	if have.HTTP == 0 || have.HTTPS == 0 {
		return // the container does not tell its ports
	}
	want := have
	for _, p := range []setup.Ports{file, option} {
		if p.HTTP != 0 {
			want.HTTP = p.HTTP
		}
		if p.HTTPS != 0 {
			want.HTTPS = p.HTTPS
		}
	}
	if want == have {
		return
	}
	update := r.bold(r.env.Script + " update")
	if (option.HTTP != 0 && option.HTTP != have.HTTP) || (option.HTTPS != 0 && option.HTTPS != have.HTTPS) {
		fmt.Fprintf(r.env.Stdout, "Container %s uses ports %d/%d, the options ask for %d/%d: run '%s' with these options to apply them.\n",
			name, have.HTTP, have.HTTPS, want.HTTP, want.HTTPS, update)
		return
	}
	fmt.Fprintf(r.env.Stdout, "Container %s uses ports %d/%d, the config file %s says %d/%d: run '%s' to apply the config file.\n",
		name, have.HTTP, have.HTTPS, cfgPath, want.HTTP, want.HTTPS, update)
}

// defaultPorts are the ports of bash 1.3.0: 8080/8443 for rootless Podman,
// else 80/443.
func defaultPorts(ep engine.Endpoint) setup.Ports {
	if ep.Kind == engine.Podman && ep.Rootless {
		return setup.Ports{HTTP: 8080, HTTPS: 8443}
	}
	return setup.Ports{HTTP: 80, HTTPS: 443}
}

// fileFor returns the config file for a container created on ep with
// ports. host is kept when the old file pinned this endpoint, and is set
// for rootful Podman while a rootless Podman exists (config.FromContainer).
func fileFor(ep engine.Endpoint, found []engine.Endpoint, ports setup.Ports, old config.File) config.File {
	f := config.FromContainer(engine.Container{}, ep, found)
	f.HTTPPort, f.HTTPSPort = ports.HTTP, ports.HTTPS
	if old.Host != "" && old.Host == ep.Host {
		f.Host = old.Host
	}
	return f
}

// connections opens one client per endpoint and remembers failures, so a
// slow endpoint is not tried twice.
type connections struct {
	connect func(ctx context.Context, ep engine.Endpoint) (engine.Client, error)
	clients map[string]engine.Client
	errs    map[string]error
}

func (c *connections) get(ctx context.Context, ep engine.Endpoint) (engine.Client, error) {
	if cl, ok := c.clients[ep.Host]; ok {
		return cl, nil
	}
	if err, ok := c.errs[ep.Host]; ok {
		return nil, err
	}
	if c.clients == nil {
		c.clients, c.errs = map[string]engine.Client{}, map[string]error{}
	}
	cl, err := c.connect(ctx, ep)
	if err != nil {
		c.errs[ep.Host] = err
		return nil, err
	}
	c.clients[ep.Host] = cl
	return cl, nil
}

// checkFailure is an engine that could not be asked for a container.
type checkFailure struct {
	ep  engine.Endpoint
	err error
}

// having returns the endpoints of found that have the container name, and
// the endpoints that could not be checked (connect or inspect failed).
func (c *connections) having(ctx context.Context, found []engine.Endpoint, name string) ([]engine.Endpoint, []checkFailure) {
	var out []engine.Endpoint
	var failed []checkFailure
	for _, ep := range found {
		cl, err := c.get(ctx, ep)
		if err != nil {
			failed = append(failed, checkFailure{ep, err})
			continue
		}
		_, ok, err := cl.Container(ctx, name)
		switch {
		case err != nil:
			failed = append(failed, checkFailure{ep, err})
		case ok:
			out = append(out, ep)
		}
	}
	return out, failed
}

// withContainer returns the endpoints of found that have the container
// name. It fails when none has it and one could not be checked: that
// engine may hold the container, so another engine must not take its place
// (a second proxy, or a command on the wrong one).
func (c *connections) withContainer(ctx context.Context, found []engine.Endpoint, attempts []engine.Attempt, name string) ([]engine.Endpoint, error) {
	have, unchecked := c.having(ctx, found, name)
	if len(have) == 0 {
		// A socket that accepted the connect but did not answer in time
		// is an engine that could not be checked.
		for _, a := range attempts {
			if a.Slow {
				desc := "engine"
				if a.Kind != "" {
					desc = strings.ToUpper(string(a.Kind[:1])) + string(a.Kind[1:])
				}
				unchecked = append(unchecked, checkFailure{engine.Endpoint{Host: a.Host, Desc: desc}, a.Err})
			}
		}
	}
	if len(have) == 0 && len(unchecked) > 0 {
		u := unchecked[0]
		return nil, fmt.Errorf("cannot check engine %s (%s) for container %s: %w. To use another engine, choose it with --engine podman|docker",
			u.ep.Desc, u.ep.Host, name, u.err)
	}
	return have, nil
}

// needsCheck tells whether the engines must be asked for the container: more
// than one engine answered, or one answered and another accepted the
// connect but did not answer in time.
func needsCheck(found []engine.Endpoint, attempts []engine.Attempt) bool {
	if len(found) > 1 {
		return true
	}
	if len(found) == 0 {
		return false
	}
	for _, a := range attempts {
		if a.Slow {
			return true
		}
	}
	return false
}

// engineChosen tells whether --engine or the config file (its engine or its
// host) chooses the engine of this run. Else the engine that has the
// container counts.
func engineChosen(inv cli.Invocation, file config.File) bool {
	return inv.Engine != "" || file.Engine != "" || file.Host != ""
}

func (c *connections) close() {
	for _, cl := range c.clients {
		_ = cl.Close()
	}
}

// selfUpdateOptions are the self-update settings of a run: the script file
// of DEV_PROXY_SCRIPT (never the binary itself), the binary cache, this
// platform and version.
func selfUpdateOptions(env Env) update.SelfUpdateOptions {
	hooks := testhooks.FromEnv(env.Getenv)
	data := env.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(env.Home, ".local", "share")
	}
	return update.SelfUpdateOptions{
		HTTP:     update.DownloadClient(hooks),
		Hooks:    hooks,
		Own:      buildinfo.Version,
		Script:   env.Getenv("DEV_PROXY_SCRIPT"),
		CacheDir: filepath.Join(data, "dev-proxy", "bin"),
		GOOS:     runtime.GOOS,
		GOARCH:   runtime.GOARCH,
		Out:      env.Stdout,
		Err:      env.Stderr,
	}
}

// selfUpdate is the "self-update" command: exit 0 when a newer version is
// installed or this one is current, 1 on a failure, 130 on Ctrl-C.
func (r *runner) selfUpdate(ctx context.Context) int {
	_, err := update.SelfUpdate(ctx, selfUpdateOptions(r.env))
	switch {
	case errors.Is(err, update.ErrInterrupted):
		return 130
	case err != nil:
		return 1
	}
	return 0
}

// selfUpdateFirst returns the BeforeUpdate step of a real run. Without
// DEV_PROXY_HANDOVER, "update" first updates the launcher. When a newer
// version was installed, its script takes over with the original arguments
// (they contain "update") and DEV_PROXY_HANDOVER=1, so the new version
// updates the container: the hand-over of the bridge (bash 1.3.0).
// Otherwise the update goes on in this version: a failed self-update never
// stops "update". In a hand-over run the script is new already.
func selfUpdateFirst(env Env) func(ctx context.Context, args []string) (int, bool) {
	return func(ctx context.Context, args []string) (int, bool) {
		if env.Getenv(update.HandoverVar) != "" {
			return 0, false
		}
		o := selfUpdateOptions(env)
		res, err := update.SelfUpdate(ctx, o)
		if errors.Is(err, update.ErrInterrupted) {
			return 130, true
		}
		if err != nil || !res.Installed {
			return 0, false
		}
		environ, handover := env.Environ, env.Handover
		if environ == nil {
			environ = os.Environ
		}
		if handover == nil {
			handover = update.Handover
		}
		err = handover(o.Script, args, update.HandoverEnv(environ()))
		if err != nil {
			fmt.Fprintf(env.Stderr, "%s: cannot start version %s: %v\n", env.Script, res.Version, err)
			return 0, false
		}
		return 0, true // only a fake hand-over returns
	}
}

// defaultRootCA is the root CA name when the container does not tell it.
const defaultRootCA = "RootCa"

// certInstall is the "cert-install" command. It reads the root CA name from
// the container (when one exists), then trusts <certs>/<name>.crt in the
// system trust store and in the NSS databases of the browsers. It creates
// nothing, writes no config file, and asks no question.
func (r *runner) certInstall(ctx context.Context, inv cli.Invocation) int {
	env := r.env
	cfgPath := config.Path(env.Getenv, env.Home)
	name, err := r.rootCAName(ctx, inv, cfgPath)
	if err != nil {
		return r.fail(err)
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return r.fail(fmt.Errorf("the root CA name %q of the container is not valid", name))
	}
	crt := filepath.Join(filepath.Dir(cfgPath), "certs", name+".crt")
	if _, err := os.Stat(crt); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(env.Stderr, "The root CA %s does not exist yet. Start the proxy first (%s).\n", crt, env.Script)
			return 1
		}
		return r.fail(fmt.Errorf("cannot read %s: %w", crt, err))
	}
	sys := env.Cert
	if sys == nil {
		s := certinstall.OSSystem(runtime.GOOS)
		sys = &s
	}
	if err := certinstall.Install(*sys, crt, name, certinstall.NSSDatabases(env.Home), inv.DryRun, env.Stdout); err != nil {
		return r.fail(err)
	}
	return 0
}

// rootCAName returns the ROOTCA of the container, or RootCa. The engine is
// chosen as in the other commands that create nothing, and no question is
// asked. Without any engine (none found, none asked for) the name is RootCa.
// Any other failure is an error: a wrong guess could install the wrong file.
func (r *runner) rootCAName(ctx context.Context, inv cli.Invocation, cfgPath string) (string, error) {
	env := r.env
	name := inv.Container
	if name == "" {
		name, _ = defaultNames(testhooks.FromEnv(env.Getenv))
	}
	file, _, err := config.Load(cfgPath)
	if err != nil {
		return "", err
	}
	conns := &connections{connect: env.Connect}
	defer conns.close()
	found, attempts := env.Discover(ctx, file.Host)
	chosen := engineChosen(inv, file)
	if len(found) == 0 && !chosen {
		return defaultRootCA, nil
	}
	var withContainer []engine.Endpoint
	if !chosen && needsCheck(found, attempts) {
		// An engine that could not be asked may hold the container with
		// another root CA name: withContainer fails then. Do not guess.
		withContainer, err = conns.withContainer(ctx, found, attempts, name)
		if err != nil {
			return "", err
		}
	}
	ep, err := setup.ChooseEngine(setup.EngineInputs{
		Option:        inv.Engine,
		FileEngine:    file.Engine,
		FileHost:      file.Host,
		ConfigPath:    cfgPath,
		WithContainer: withContainer,
		Found:         found,
		Attempts:      attempts,
	})
	if err != nil {
		return "", err
	}
	client, err := conns.get(ctx, ep)
	if err != nil {
		return "", err
	}
	c, ok, err := client.Container(ctx, name)
	if err != nil {
		return "", fmt.Errorf("cannot inspect the container %s: %w", name, err)
	}
	if !ok || c.Env["ROOTCA"] == "" {
		return defaultRootCA, nil
	}
	return c.Env["ROOTCA"], nil
}
