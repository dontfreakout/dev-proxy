package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

const defaultDockerHost = "unix:///var/run/docker.sock"

// DockerHost resolves the Docker endpoint like the docker command does. The
// order is: DOCKER_CONTEXT (it overrides DOCKER_HOST), else DOCKER_HOST, else
// currentContext of the config file, else the default socket. The context
// name "default" means the default endpoint: DOCKER_HOST when it is set, else
// the default socket. The second result is the name of the non-default
// context that selected the endpoint, or an empty string. Only unix:// hosts
// are supported.
func DockerHost(sys System) (host, context string, err error) {
	cfgDir := sys.Getenv("DOCKER_CONFIG")
	if cfgDir == "" {
		cfgDir = filepath.Join(sys.Home, ".docker")
	}
	name := sys.Getenv("DOCKER_CONTEXT")
	if name == "" {
		if h := sys.Getenv("DOCKER_HOST"); h != "" {
			host, err = checkUnix(h)
			return host, "", err
		}
		name, err = currentContext(sys, cfgDir)
		if err != nil {
			return "", "", err
		}
	}
	if name == "default" {
		if h := sys.Getenv("DOCKER_HOST"); h != "" {
			host, err = checkUnix(h)
			return host, "", err
		}
	}
	if name == "" || name == "default" {
		return defaultDockerHost, "", nil
	}
	sum := sha256.Sum256([]byte(name))
	metaPath := filepath.Join(cfgDir, "contexts", "meta", hex.EncodeToString(sum[:]), "meta.json")
	data, err := sys.ReadFile(metaPath)
	if err != nil {
		return "", "", fmt.Errorf("docker context %q: cannot read %s: %w", name, metaPath, err)
	}
	var meta struct {
		Endpoints map[string]struct{ Host string }
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", "", fmt.Errorf("docker context %q: invalid %s: %w", name, metaPath, err)
	}
	h := meta.Endpoints["docker"].Host
	if h == "" {
		return "", "", fmt.Errorf("docker context %q has no docker endpoint host", name)
	}
	host, err = checkUnix(h)
	if err != nil {
		return "", "", fmt.Errorf("docker context %q: %w", name, err)
	}
	return host, name, nil
}

func currentContext(sys System, cfgDir string) (string, error) {
	path := filepath.Join(cfgDir, "config.json")
	data, err := sys.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("cannot read %s: %w", path, err)
	}
	var cfg struct {
		CurrentContext string `json:"currentContext"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", fmt.Errorf("invalid %s: %w", path, err)
	}
	return cfg.CurrentContext, nil
}

func checkUnix(h string) (string, error) {
	if strings.HasPrefix(h, "unix://") && len(h) > len("unix://") {
		return h, nil
	}
	if i := strings.Index(h, "://"); i > 0 {
		return "", fmt.Errorf("docker host %q uses the scheme %q; only unix:// is supported", h, h[:i])
	}
	return "", fmt.Errorf("docker host %q is not a unix:// host; only unix:// is supported", h)
}
