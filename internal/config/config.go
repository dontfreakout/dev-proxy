// Package config reads and writes the launcher's config file.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/dontfreakout/dev-proxy/internal/engine"
)

const header = "# Settings of the dev-proxy launcher. Command-line options win over this file.\n"

// File is the content of config.yaml. A zero port means "not set".
type File struct {
	Engine    string `yaml:"engine"`
	Host      string `yaml:"host,omitempty"`
	HTTPPort  int    `yaml:"http_port"`
	HTTPSPort int    `yaml:"https_port"`
}

// Path returns the config file path:
// ${XDG_CONFIG_HOME:-$home/.config}/dev-proxy/config.yaml.
func Path(getenv func(string) string, home string) string {
	base := getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "dev-proxy", "config.yaml")
}

// Load reads the file. A missing file returns (File{}, false, nil). A file
// that cannot be parsed returns an error with the path and the line.
func Load(path string) (File, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return File{}, false, nil
	}
	if err != nil {
		return File{}, false, fmt.Errorf("cannot read config file %s: %w", path, err)
	}
	var f File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return File{}, false, fmt.Errorf("config file %s: %w", path, err)
	}
	return f, true, nil
}

// Save writes the file through a temp file in the same folder and a rename.
func Save(path string, f File) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot create %s: %w", dir, err)
	}
	var buf bytes.Buffer
	buf.WriteString(header)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("cannot write config file %s: %w", path, err)
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("cannot write config file %s: %w", path, err)
	}
	if _, err := io.Copy(tmp, &buf); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		return fail(err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("cannot write config file %s: %w", path, err)
	}
	return nil
}

// FromContainer builds the file for an existing container (import).
//
// Ports: HTTP_PORT and HTTPS_PORT from the container environment ("080" is
// 80). Only when both variables are missing or empty, the host ports: HostPorts is
// sorted by container port and has no container port numbers, so it is used
// only when it holds exactly two valid ports; the first (lower container
// port) is HTTP, the second HTTPS. Every other case leaves the port 0 and
// the caller uses its defaults.
//
// Host is set only for rootful Podman while a rootless Podman endpoint
// exists, because "engine: podman" alone would pick the rootless one.
func FromContainer(c engine.Container, ep engine.Endpoint, all []engine.Endpoint) File {
	f := File{Engine: string(ep.Kind)}
	f.HTTPPort = parsePort(c.Env["HTTP_PORT"])
	f.HTTPSPort = parsePort(c.Env["HTTPS_PORT"])
	// An empty variable counts as missing.
	if c.Env["HTTP_PORT"] == "" && c.Env["HTTPS_PORT"] == "" && len(c.HostPorts) == 2 {
		h, s := parsePort(c.HostPorts[0]), parsePort(c.HostPorts[1])
		if h != 0 && s != 0 {
			f.HTTPPort, f.HTTPSPort = h, s
		}
	}
	if ep.Kind == engine.Podman && !ep.Rootless {
		for _, o := range all {
			if o.Kind == engine.Podman && o.Rootless {
				f.Host = ep.Host
				break
			}
		}
	}
	return f
}

func parsePort(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 65535 {
		return 0
	}
	return n
}
