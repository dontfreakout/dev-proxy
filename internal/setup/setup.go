// Package setup chooses the engine and the ports, and asks the setup
// questions.
package setup

import (
	"fmt"
	"strings"

	"github.com/dontfreakout/dev-proxy/internal/engine"
)

// EngineInputs is everything ChooseEngine needs.
type EngineInputs struct {
	Option     string // --engine
	FileEngine string // engine in the config file
	FileHost   string // host in the config file
	ConfigPath string // for error messages
	// WithContainer holds the found endpoints that already have the container.
	WithContainer []engine.Endpoint
	// Found holds the endpoints that answered, in discovery order.
	Found       []engine.Endpoint
	Attempts    []engine.Attempt
	Interactive bool
	Prompt      Prompter
}

// ChooseEngine follows the rules of the spec "Engine choice", in order.
//
// A pinned host (FileHost) counts first: without --engine, or when --engine
// names the engine of the config file. Without an engine key the pinned
// endpoint has the kind that its socket answers as.
//
// "Today's choice" is the first found endpoint: discovery lists rootless
// Podman, then rootful Podman, then Docker.
func ChooseEngine(in EngineInputs) (engine.Endpoint, error) {
	pinned := pinnedHost(in)
	if pinned == "" && len(in.Found) == 0 && len(in.WithContainer) == 0 {
		return engine.Endpoint{}, noEngineError(in.Attempts)
	}

	configured := in.Option
	if configured == "" {
		configured = in.FileEngine
	}
	kind := engine.Kind(strings.ToLower(configured))
	if configured != "" && kind != engine.Podman && kind != engine.Docker {
		return engine.Endpoint{}, fmt.Errorf("unknown engine %q: use podman or docker", configured)
	}
	if pinned != "" {
		for _, ep := range in.Found {
			if ep.Host == pinned {
				return ep, nil
			}
		}
		return pinnedMissing(in, pinned)
	}
	if configured != "" {
		for _, ep := range in.Found {
			if ep.Kind == kind {
				return ep, nil
			}
		}
		return configuredMissing(in, configured, kind)
	}

	if len(in.WithContainer) > 0 {
		for _, ep := range in.WithContainer {
			if ep.Kind == engine.Podman {
				return ep, nil
			}
		}
		return in.WithContainer[0], nil
	}

	if len(in.Found) == 1 {
		return in.Found[0], nil
	}
	if in.Interactive && in.Prompt != nil {
		return askEngine(in, "Which engine do you want to use?")
	}
	return in.Found[0], nil
}

// pinnedHost returns the host of the config file when it counts for this
// run: always without --engine; with --engine only when it names the engine
// of the config file.
func pinnedHost(in EngineInputs) string {
	if in.FileHost == "" {
		return ""
	}
	if in.Option == "" || strings.EqualFold(in.Option, in.FileEngine) {
		return in.FileHost
	}
	return ""
}

func configPathText(in EngineInputs) string {
	if in.ConfigPath == "" {
		return "the config file"
	}
	return in.ConfigPath
}

// reasons returns the errors of the attempts that match, as
// ": <host>: <error>; ..." (the host only when it is a socket), or "".
func reasons(atts []engine.Attempt, match func(engine.Attempt) bool) string {
	var parts []string
	for _, a := range atts {
		if !match(a) || a.Err == nil {
			continue
		}
		if strings.HasPrefix(a.Host, "unix://") {
			parts = append(parts, a.Host+": "+a.Err.Error())
		} else {
			parts = append(parts, a.Err.Error())
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return ": " + strings.Join(parts, "; ")
}

func configuredMissing(in EngineInputs, configured string, kind engine.Kind) (engine.Endpoint, error) {
	if len(in.Found) == 0 {
		return engine.Endpoint{}, noEngineError(in.Attempts)
	}
	why := reasons(in.Attempts, func(a engine.Attempt) bool { return a.Kind == kind })
	if in.Interactive && in.Prompt != nil {
		return askEngine(in, fmt.Sprintf("The engine %q does not answer%s. Found: %s. Which engine do you want to use?", configured, why, describe(in.Found)))
	}
	cfg := configPathText(in)
	return engine.Endpoint{}, fmt.Errorf(
		"the engine %q does not answer%s. Found: %s. Start it, or choose another with --engine podman|docker, or change %s",
		configured, why, describe(in.Found), cfg)
}

// pinnedMissing is a pinned host that does not answer: a question in a
// terminal, else an error that names the host and the config file.
func pinnedMissing(in EngineInputs, host string) (engine.Endpoint, error) {
	cfg := configPathText(in)
	why := ""
	for _, a := range in.Attempts {
		if a.Host == host && a.Err != nil {
			why = ": " + a.Err.Error()
			break
		}
	}
	if len(in.Found) > 0 && in.Interactive && in.Prompt != nil {
		return askEngine(in, fmt.Sprintf("The engine host %s of %s does not answer%s. Found: %s. Which engine do you want to use?",
			host, cfg, why, describe(in.Found)))
	}
	found := ""
	if len(in.Found) > 0 {
		found = " Found: " + describe(in.Found) + "."
	}
	return engine.Endpoint{}, fmt.Errorf(
		"the engine host %s of %s does not answer%s.%s Start it, or choose another with --engine podman|docker, or change %s",
		host, cfg, why, found, cfg)
}

func askEngine(in EngineInputs, question string) (engine.Endpoint, error) {
	opts := make([]string, len(in.Found))
	for i, ep := range in.Found {
		opts[i] = describeOne(ep)
	}
	i, err := in.Prompt.Choose(question, opts, 0)
	if err != nil {
		return engine.Endpoint{}, err
	}
	if i < 0 || i >= len(in.Found) {
		i = 0
	}
	return in.Found[i], nil
}

func describeOne(ep engine.Endpoint) string {
	if ep.Desc != "" {
		return ep.Desc
	}
	return string(ep.Kind)
}

func describe(eps []engine.Endpoint) string {
	parts := make([]string, len(eps))
	for i, ep := range eps {
		parts[i] = describeOne(ep)
	}
	return strings.Join(parts, ", ")
}

func noEngineError(attempts []engine.Attempt) error {
	var b strings.Builder
	b.WriteString("no container engine found. Start Podman or Docker.")
	if len(attempts) > 0 {
		b.WriteString(" Tried:")
		for _, a := range attempts {
			fmt.Fprintf(&b, "\n  %s: %v", a.Host, a.Err)
		}
	}
	return fmt.Errorf("%s", b.String())
}

// PortInputs is everything ChoosePorts needs.
type PortInputs struct {
	Option, File Ports
	Container    *Ports // ports of the existing container, nil when none
	FirstSetup   bool
	Interactive  bool
	Suggest      Ports
	Default      Ports
	Prompt       Prompter
}

// ChoosePorts picks each port on its own: option, file, existing container,
// then a question (first setup in a terminal; the default answer is the
// suggestion), else the default.
func ChoosePorts(in PortInputs) Ports {
	var out Ports
	pick := func(vals ...int) int {
		for _, v := range vals {
			if v != 0 {
				return v
			}
		}
		return 0
	}
	cHTTP, cHTTPS := 0, 0
	if in.Container != nil {
		cHTTP, cHTTPS = in.Container.HTTP, in.Container.HTTPS
	}
	out.HTTP = pick(in.Option.HTTP, in.File.HTTP, cHTTP)
	out.HTTPS = pick(in.Option.HTTPS, in.File.HTTPS, cHTTPS)
	if out.HTTP != 0 && out.HTTPS != 0 {
		return out
	}
	given := in.Option != (Ports{}) || in.File != (Ports{}) || in.Container != nil
	if in.FirstSetup && in.Interactive && in.Prompt != nil && !given {
		answer, err := in.Prompt.Ports("Which ports should the proxy use on this computer?", in.Suggest)
		if err != nil {
			answer = in.Suggest
		}
		out.HTTP = pick(out.HTTP, answer.HTTP)
		out.HTTPS = pick(out.HTTPS, answer.HTTPS)
	}
	out.HTTP = pick(out.HTTP, in.Default.HTTP)
	out.HTTPS = pick(out.HTTPS, in.Default.HTTPS)
	return out
}
