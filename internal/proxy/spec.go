// Package proxy runs the commands of the launcher on the proxy container:
// start, stop, list, uninstall, the pull and the root CA warning.
package proxy

import (
	"strconv"

	"github.com/dontfreakout/dev-proxy/internal/engine"
	"github.com/dontfreakout/dev-proxy/internal/setup"
)

// DefaultImage is the image of the proxy when DEV_PROXY_IMAGE is not set.
const DefaultImage = "dontfreakout/dev-proxy:latest"

// Settings are the resolved settings of one run.
type Settings struct {
	Endpoint  engine.Endpoint
	Container string
	Network   string
	Image     string // empty: DefaultImage
	CertsDir  string // <config dir>/certs on the host
	Ports     setup.Ports
}

// ImageName returns DEV_PROXY_IMAGE, else DefaultImage. Testers run the dev
// image with DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:dev.
func ImageName(getenv func(string) string) string {
	if v := getenv("DEV_PROXY_IMAGE"); v != "" {
		return v
	}
	return DefaultImage
}

func (s Settings) image() string {
	if s.Image == "" {
		return DefaultImage
	}
	return s.Image
}

// Spec returns the container of the run contract (docs/compatibility.md):
// the same name, network, security option, ports, environment and volumes
// as the run command of the bash script, plus the restart policy
// unless-stopped. The image keeps its entrypoint and command.
func Spec(s Settings) engine.CreateSpec {
	http, https := strconv.Itoa(s.Ports.HTTP), strconv.Itoa(s.Ports.HTTPS)
	return engine.CreateSpec{
		Name:    s.Container,
		Image:   s.image(),
		Network: s.Network,
		Env:     []string{"HTTP_PORT=" + http, "HTTPS_PORT=" + https, "AUTOCERT=shared"},
		Ports:   []int{s.Ports.HTTP, s.Ports.HTTPS},
		Binds: []string{
			s.Endpoint.Mount + ":/tmp/docker.sock:ro",
			s.CertsDir + ":/etc/nginx/certs:z",
		},
		SecurityOpt:   []string{"label=disable"},
		RestartPolicy: "unless-stopped",
	}
}
