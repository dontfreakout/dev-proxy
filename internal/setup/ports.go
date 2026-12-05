package setup

import (
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dontfreakout/dev-proxy/internal/engine"
)

// Ports is a pair of host ports. Zero means "not set".
type Ports struct{ HTTP, HTTPS int }

const maxPort = 65535

// SuggestPorts suggests ports for a first setup.
//
// A rootless engine on Linux gets 80/443 only when unprivStart() reports 80
// or less (and does not fail), else 8080/8443. Other engines get 80/443. A
// port that inUse reports is replaced by the next free value, counting up
// from 8081 (HTTP) or 8444 (HTTPS). The two results always differ.
func SuggestPorts(ep engine.Endpoint, goos string, unprivStart func() (int, error), inUse func(port int) bool) Ports {
	p := Ports{80, 443}
	if ep.Rootless && goos == "linux" {
		n, err := unprivStart()
		if err != nil || n > 80 {
			p = Ports{8080, 8443}
		}
	}
	if inUse(p.HTTP) {
		p.HTTP = nextFree(8081, inUse, 0)
	}
	if inUse(p.HTTPS) || p.HTTPS == p.HTTP {
		p.HTTPS = nextFree(8444, inUse, p.HTTP)
	}
	return p
}

func nextFree(from int, inUse func(int) bool, not int) int {
	port := from
	for port < maxPort && (port == not || inUse(port)) {
		port++
	}
	return port
}

const unprivFile = "/proc/sys/net/ipv4/ip_unprivileged_port_start"

// OSUnprivStart reads the first unprivileged port from /proc.
func OSUnprivStart() (int, error) {
	b, err := os.ReadFile(unprivFile)
	if err != nil {
		return 0, err
	}
	return parseUnpriv(string(b))
}

func parseUnpriv(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(s))
}

// OSInUse reports whether something answers on 127.0.0.1:<port>.
func OSInUse(port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}
