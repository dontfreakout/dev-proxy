package setup

import (
	"bytes"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/dontfreakout/dev-proxy/internal/engine"
)

var (
	rootless = engine.Endpoint{Kind: engine.Podman, Rootless: true, Host: "unix:///run/user/1000/podman/podman.sock", Desc: "Podman (rootless)"}
	rootful  = engine.Endpoint{Kind: engine.Podman, Host: "unix:///run/podman/podman.sock", Desc: "Podman (rootful)"}
	docker   = engine.Endpoint{Kind: engine.Docker, Host: "unix:///var/run/docker.sock", Desc: "Docker"}
)

// fakePrompt answers questions from a script and records them.
type fakePrompt struct {
	choice    int
	ports     Ports
	asked     []string
	askedOpts []string
}

func (f *fakePrompt) Choose(q string, opts []string, def int) (int, error) {
	f.asked = append(f.asked, q)
	f.askedOpts = opts
	if f.choice >= 0 {
		return f.choice, nil
	}
	return def, nil
}

func (f *fakePrompt) Ports(q string, def Ports) (Ports, error) {
	f.asked = append(f.asked, q)
	if f.ports != (Ports{}) {
		return f.ports, nil
	}
	return def, nil
}

func newPrompt() *fakePrompt { return &fakePrompt{choice: -1} }

func unpriv(v int) func() (int, error) { return func() (int, error) { return v, nil } }
func nobusy(int) bool                  { return false }

func TestSuggestPortsRootlessLowUnpriv(t *testing.T) {
	got := SuggestPorts(rootless, "linux", unpriv(80), nobusy)
	if got != (Ports{80, 443}) {
		t.Errorf("%+v", got)
	}
	got = SuggestPorts(rootless, "linux", unpriv(0), nobusy)
	if got != (Ports{80, 443}) {
		t.Errorf("%+v", got)
	}
}

func TestSuggestPortsRootlessDefault(t *testing.T) {
	if got := SuggestPorts(rootless, "linux", unpriv(1024), nobusy); got != (Ports{8080, 8443}) {
		t.Errorf("%+v", got)
	}
	failing := func() (int, error) { return 0, errors.New("no proc") }
	if got := SuggestPorts(rootless, "linux", failing, nobusy); got != (Ports{8080, 8443}) {
		t.Errorf("read error: %+v", got)
	}
	if got := SuggestPorts(docker, "linux", unpriv(1024), nobusy); got != (Ports{80, 443}) {
		t.Errorf("docker: %+v", got)
	}
	if got := SuggestPorts(rootful, "linux", unpriv(1024), nobusy); got != (Ports{80, 443}) {
		t.Errorf("rootful: %+v", got)
	}
	// A rootless engine on macOS is not a Linux case.
	if got := SuggestPorts(rootless, "darwin", unpriv(1024), nobusy); got != (Ports{80, 443}) {
		t.Errorf("darwin: %+v", got)
	}
}

func TestSuggestPortsSkipsBusy(t *testing.T) {
	busy := map[int]bool{80: true, 443: true, 8081: true, 8444: true, 8445: true}
	got := SuggestPorts(docker, "linux", unpriv(0), func(p int) bool { return busy[p] })
	if got != (Ports{8082, 8446}) {
		t.Errorf("%+v", got)
	}
	got = SuggestPorts(docker, "linux", unpriv(0), func(p int) bool { return p == 80 })
	if got != (Ports{8081, 443}) {
		t.Errorf("%+v", got)
	}
	// 8080 busy: moves to 8081, and 443 is moved off any equal value.
	got = SuggestPorts(rootless, "linux", unpriv(1024), func(p int) bool { return p == 8080 })
	if got != (Ports{8081, 8443}) {
		t.Errorf("%+v", got)
	}
	if got.HTTP == got.HTTPS {
		t.Error("equal")
	}
}

func TestChooseEngineOptionWins(t *testing.T) {
	ep, err := ChooseEngine(EngineInputs{Option: "docker", FileEngine: "podman", Found: []engine.Endpoint{rootless, docker}})
	if err != nil || ep.Kind != engine.Docker {
		t.Fatalf("%+v %v", ep, err)
	}
}

func TestChooseEngineFileWins(t *testing.T) {
	ep, err := ChooseEngine(EngineInputs{FileEngine: "docker", Found: []engine.Endpoint{rootless, docker}, WithContainer: []engine.Endpoint{rootless}})
	if err != nil || ep.Kind != engine.Docker {
		t.Fatalf("%+v %v", ep, err)
	}
	// A pinned host selects that endpoint.
	ep, err = ChooseEngine(EngineInputs{FileEngine: "podman", FileHost: rootful.Host, Found: []engine.Endpoint{rootless, rootful}})
	if err != nil || ep.Host != rootful.Host {
		t.Fatalf("%+v %v", ep, err)
	}
	// engine: podman without a pin: rootless first.
	ep, err = ChooseEngine(EngineInputs{FileEngine: "podman", Found: []engine.Endpoint{docker, rootless, rootful}})
	if err != nil || ep.Host != rootless.Host {
		t.Fatalf("%+v %v", ep, err)
	}
}

func TestChooseEngineExistingContainerPodmanFirst(t *testing.T) {
	ep, err := ChooseEngine(EngineInputs{WithContainer: []engine.Endpoint{docker, rootful}, Found: []engine.Endpoint{rootless, rootful, docker}})
	if err != nil || ep.Host != rootful.Host {
		t.Fatalf("%+v %v", ep, err)
	}
	ep, err = ChooseEngine(EngineInputs{WithContainer: []engine.Endpoint{docker}, Found: []engine.Endpoint{rootless, docker}})
	if err != nil || ep.Kind != engine.Docker {
		t.Fatalf("%+v %v", ep, err)
	}
}

func TestChooseEngineSingleFound(t *testing.T) {
	p := newPrompt()
	ep, err := ChooseEngine(EngineInputs{Found: []engine.Endpoint{docker}, Interactive: true, Prompt: p})
	if err != nil || ep.Kind != engine.Docker || len(p.asked) != 0 {
		t.Fatalf("%+v %v %v", ep, err, p.asked)
	}
}

func TestChooseEngineAsksWithPodmanDefault(t *testing.T) {
	p := newPrompt()
	ep, err := ChooseEngine(EngineInputs{Found: []engine.Endpoint{rootless, docker}, Interactive: true, Prompt: p})
	if err != nil || ep.Host != rootless.Host || len(p.asked) != 1 {
		t.Fatalf("%+v %v %v", ep, err, p.asked)
	}
	if len(p.askedOpts) != 2 || p.askedOpts[0] != "Podman (rootless)" || p.askedOpts[1] != "Docker" {
		t.Errorf("options %v", p.askedOpts)
	}
	p = newPrompt()
	p.choice = 1
	ep, _ = ChooseEngine(EngineInputs{Found: []engine.Endpoint{rootless, docker}, Interactive: true, Prompt: p})
	if ep.Kind != engine.Docker {
		t.Errorf("%+v", ep)
	}
}

func TestChooseEngineNoTerminalTakesPodman(t *testing.T) {
	p := newPrompt()
	ep, err := ChooseEngine(EngineInputs{Found: []engine.Endpoint{rootless, rootful, docker}, Prompt: p})
	if err != nil || ep.Host != rootless.Host || len(p.asked) != 0 {
		t.Fatalf("%+v %v", ep, err)
	}
}

func TestChooseEngineConfiguredMissingAsks(t *testing.T) {
	p := newPrompt()
	ep, err := ChooseEngine(EngineInputs{FileEngine: "podman", Found: []engine.Endpoint{docker}, Interactive: true, Prompt: p, ConfigPath: "/c/config.yaml"})
	if err != nil || ep.Kind != engine.Docker || len(p.asked) != 1 {
		t.Fatalf("%+v %v %v", ep, err, p.asked)
	}
	if !strings.Contains(p.asked[0], "podman") || !strings.Contains(p.asked[0], "Docker") {
		t.Errorf("question: %q", p.asked[0])
	}
}

func TestChooseEngineConfiguredMissingNoTerminalFails(t *testing.T) {
	_, err := ChooseEngine(EngineInputs{FileEngine: "podman", Found: []engine.Endpoint{docker}, ConfigPath: "/c/config.yaml"})
	if err == nil || !strings.Contains(err.Error(), "--engine") || !strings.Contains(err.Error(), "/c/config.yaml") {
		t.Fatalf("%v", err)
	}
	_, err = ChooseEngine(EngineInputs{Option: "docker", Found: []engine.Endpoint{rootless}, ConfigPath: "/c/config.yaml"})
	if err == nil || !strings.Contains(err.Error(), "--engine") {
		t.Fatalf("%v", err)
	}
}

func TestChooseEngineNoneListsAttempts(t *testing.T) {
	_, err := ChooseEngine(EngineInputs{Attempts: []engine.Attempt{
		{Host: "unix:///run/podman/podman.sock", Err: errors.New("no such file")},
		{Host: "unix:///var/run/docker.sock", Err: errors.New("refused")},
	}})
	if err == nil {
		t.Fatal("nil")
	}
	for _, s := range []string{"unix:///run/podman/podman.sock: no such file", "unix:///var/run/docker.sock: refused"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("missing %q in %v", s, err)
		}
	}
}

func TestChoosePortsOrder(t *testing.T) {
	c := &Ports{7000, 7443}
	in := PortInputs{Option: Ports{HTTPS: 9443}, File: Ports{HTTP: 9080, HTTPS: 9444}, Container: c, Default: Ports{80, 443}, Suggest: Ports{8081, 8444}}
	if got := ChoosePorts(in); got != (Ports{9080, 9443}) {
		t.Errorf("mix: %+v", got)
	}
	in.File = Ports{}
	if got := ChoosePorts(in); got != (Ports{7000, 9443}) {
		t.Errorf("container: %+v", got)
	}
	in.Container = nil
	if got := ChoosePorts(in); got != (Ports{80, 9443}) {
		t.Errorf("default: %+v", got)
	}
	// The question is skipped when a port is still open? No: it asks for the open ones.
	p := newPrompt()
	in = PortInputs{FirstSetup: true, Interactive: true, Suggest: Ports{8081, 8444}, Default: Ports{80, 443}, Prompt: p}
	if got := ChoosePorts(in); got != (Ports{8081, 8444}) || len(p.asked) != 1 {
		t.Errorf("question: %+v %v", got, p.asked)
	}
}

func TestChoosePortsQuestionOnlyFirstSetupInTerminal(t *testing.T) {
	for _, c := range []struct{ first, term bool }{{false, true}, {true, false}, {false, false}} {
		p := newPrompt()
		got := ChoosePorts(PortInputs{FirstSetup: c.first, Interactive: c.term, Suggest: Ports{8081, 8444}, Default: Ports{8080, 8443}, Prompt: p})
		if got != (Ports{8080, 8443}) || len(p.asked) != 0 {
			t.Errorf("%+v: %+v %v", c, got, p.asked)
		}
	}
	// A port from an option or the file means no question; the rest is the default.
	for _, c := range []struct {
		name      string
		opt, file Ports
		want      Ports
	}{
		{"option", Ports{HTTP: 81}, Ports{}, Ports{81, 443}},
		{"file", Ports{}, Ports{HTTPS: 9443}, Ports{80, 9443}},
	} {
		p := newPrompt()
		got := ChoosePorts(PortInputs{Option: c.opt, File: c.file, FirstSetup: true, Interactive: true, Suggest: Ports{8081, 8444}, Default: Ports{80, 443}, Prompt: p})
		if got != c.want || len(p.asked) != 0 {
			t.Errorf("%s: %+v %v", c.name, got, p.asked)
		}
	}
}

func TestTerminalPrompterDefaultOnEnter(t *testing.T) {
	var out bytes.Buffer
	pr := TerminalPrompter(strings.NewReader("\n"), &out)
	i, err := pr.Choose("Which engine?", []string{"Podman (rootless)", "Docker"}, 0)
	if err != nil || i != 0 {
		t.Fatalf("%d %v", i, err)
	}
	want := "Which engine? [1] Podman (rootless)  [2] Docker  (default 1): "
	if out.String() != want {
		t.Errorf("question %q", out.String())
	}
}

func TestTerminalPrompterAnswers(t *testing.T) {
	var out bytes.Buffer
	pr := TerminalPrompter(strings.NewReader("9\nx\n2\n"), &out)
	i, err := pr.Choose("Q?", []string{"A", "B"}, 0)
	if err != nil || i != 1 {
		t.Fatalf("%d %v", i, err)
	}
	// Three bad answers: default.
	pr = TerminalPrompter(strings.NewReader("9\n9\n9\n2\n"), &out)
	if i, _ = pr.Choose("Q?", []string{"A", "B"}, 0); i != 0 {
		t.Errorf("default after 3: %d", i)
	}
	// End of input: default.
	pr = TerminalPrompter(strings.NewReader(""), &out)
	if i, err = pr.Choose("Q?", []string{"A", "B"}, 1); err != nil || i != 1 {
		t.Errorf("eof: %d %v", i, err)
	}
}

func TestTerminalPrompterPorts(t *testing.T) {
	var out bytes.Buffer
	pr := TerminalPrompter(strings.NewReader("\n\n"), &out)
	got, err := pr.Ports("Ports?", Ports{8080, 8443})
	if err != nil || got != (Ports{8080, 8443}) {
		t.Fatalf("%+v %v", got, err)
	}
	out.Reset()
	pr = TerminalPrompter(strings.NewReader("0\n70000\nabc\n9090\n9443\n"), &out)
	got, _ = pr.Ports("Ports?", Ports{80, 443})
	// Three invalid answers for HTTP: default 80; then HTTPS 9090.
	if got != (Ports{80, 9090}) {
		t.Errorf("%+v", got)
	}
	out.Reset()
	pr = TerminalPrompter(strings.NewReader("8000\n8000\n8001\n"), &out)
	got, _ = pr.Ports("Ports?", Ports{80, 443})
	if got != (Ports{8000, 8001}) {
		t.Errorf("same port: %+v", got)
	}
}

func TestTerminalPrompterPortsNeverEqual(t *testing.T) {
	cases := []struct {
		name  string
		def   Ports
		input string
		want  Ports
	}{
		{"HTTP is the suggested HTTPS port, Enter for HTTPS", Ports{80, 8443}, "8443\n\n", Ports{8443, 8444}},
		{"HTTP is the suggested HTTPS port, EOF for HTTPS", Ports{80, 8443}, "8443\n", Ports{8443, 8444}},
		{"the next free value skips the HTTP port", Ports{80, 8444}, "8444\n\n", Ports{8444, 8445}},
		{"HTTPS answer equals HTTP, then a valid one", Ports{80, 443}, "9000\n9000\n9001\n", Ports{9000, 9001}},
		{"HTTPS answer equals HTTP three times", Ports{80, 8443}, "8443\n8443\n8443\n8443\n", Ports{8443, 8444}},
		{"HTTPS answer equals HTTP, then EOF", Ports{80, 443}, "9000\n9000\n", Ports{9000, 443}},
		{"invalid answers for HTTPS exhaust the tries", Ports{80, 8443}, "8443\nabc\n0\n99999\n", Ports{8443, 8444}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := TerminalPrompter(strings.NewReader(c.input), &out).Ports("Ports?", c.def)
			if err != nil || got != c.want || got.HTTP == got.HTTPS {
				t.Errorf("got %+v %v, want %+v", got, err, c.want)
			}
		})
	}
	// The prompt shows the distinct default.
	var out bytes.Buffer
	_, _ = TerminalPrompter(strings.NewReader("8443\n\n"), &out).Ports("Ports?", Ports{80, 8443})
	if !strings.Contains(out.String(), "HTTPS port (default 8444)") {
		t.Errorf("prompt %q", out.String())
	}
}

func TestParseUnprivAndInUse(t *testing.T) {
	if n, err := parseUnpriv("1024\n"); err != nil || n != 1024 {
		t.Errorf("%d %v", n, err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback listener")
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if !OSInUse(port) {
		t.Error("open port not reported")
	}
	_ = ln.Close()
	if OSInUse(port) {
		t.Error("closed port reported")
	}
}

// A pinned host without an engine key: the endpoint of that host, of the
// kind it answers as. It wins over the other engines and over "today's
// choice".
func TestChooseEnginePinnedHostWithoutEngine(t *testing.T) {
	custom := engine.Endpoint{Kind: engine.Docker, Host: "unix:///srv/docker/engine.sock", Desc: "Docker"}
	ep, err := ChooseEngine(EngineInputs{FileHost: custom.Host, Found: []engine.Endpoint{custom, rootless}})
	if err != nil || ep.Host != custom.Host {
		t.Fatalf("%+v %v", ep, err)
	}
	podman := engine.Endpoint{Kind: engine.Podman, Host: "unix:///home/u/podman.sock", Desc: "Podman"}
	p := newPrompt()
	ep, err = ChooseEngine(EngineInputs{FileHost: podman.Host, Found: []engine.Endpoint{podman, rootless, docker}, Interactive: true, Prompt: p})
	if err != nil || ep.Host != podman.Host || len(p.asked) != 0 {
		t.Fatalf("%+v %v %v", ep, err, p.asked)
	}
	// --engine for another engine: the pin does not count.
	ep, err = ChooseEngine(EngineInputs{Option: "docker", FileHost: podman.Host, Found: []engine.Endpoint{podman, rootless, docker}})
	if err != nil || ep.Host != docker.Host {
		t.Fatalf("option: %+v %v", ep, err)
	}
}

// A pinned host that does not answer: an error that names the file and the
// host (and the reason), never another engine without a question.
func TestChooseEnginePinnedHostNotAnswering(t *testing.T) {
	host := "unix:///srv/gone.sock"
	atts := []engine.Attempt{{Host: host, Err: errors.New("connect: no such file or directory")}}
	for name, found := range map[string][]engine.Endpoint{"others found": {rootless, docker}, "none found": nil} {
		for _, fileEngine := range []string{"", "docker"} {
			_, err := ChooseEngine(EngineInputs{FileEngine: fileEngine, FileHost: host, Found: found, Attempts: atts, ConfigPath: "/c/config.yaml"})
			if err == nil {
				t.Fatalf("%s, engine %q: no error", name, fileEngine)
			}
			for _, s := range []string{host, "/c/config.yaml", "no such file or directory", "--engine"} {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("%s, engine %q: %q does not contain %q", name, fileEngine, err, s)
				}
			}
		}
	}
	// In a terminal: the question names the host, the answer is used.
	p := newPrompt()
	p.choice = 1
	ep, err := ChooseEngine(EngineInputs{FileHost: host, Found: []engine.Endpoint{rootless, docker}, Attempts: atts, ConfigPath: "/c/config.yaml", Interactive: true, Prompt: p})
	if err != nil || ep.Host != docker.Host || len(p.asked) != 1 || !strings.Contains(p.asked[0], host) {
		t.Fatalf("%+v %v %v", ep, err, p.asked)
	}
}

// The message of a configured engine that does not answer has the reason of
// that engine (for example a tcp:// DOCKER_HOST).
func TestChooseEngineConfiguredMissingNamesTheReason(t *testing.T) {
	atts := []engine.Attempt{
		{Host: rootful.Host, Kind: engine.Podman, Err: errors.New("permission denied")},
		{Host: "docker", Kind: engine.Docker, Err: errors.New(`docker host "tcp://h:1" uses the scheme "tcp"; only unix:// is supported`)},
	}
	_, err := ChooseEngine(EngineInputs{FileEngine: "docker", Found: []engine.Endpoint{rootless}, Attempts: atts, ConfigPath: "/c/config.yaml"})
	if err == nil || !strings.Contains(err.Error(), "only unix:// is supported") || strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("%v", err)
	}
	for _, s := range []string{`"docker"`, "--engine", "/c/config.yaml", "Podman (rootless)"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("%q does not contain %q", err, s)
		}
	}
	p := newPrompt()
	_, _ = ChooseEngine(EngineInputs{FileEngine: "docker", Found: []engine.Endpoint{rootless}, Attempts: atts, Interactive: true, Prompt: p})
	if len(p.asked) != 1 || !strings.Contains(p.asked[0], "only unix:// is supported") {
		t.Errorf("question %v", p.asked)
	}
}
