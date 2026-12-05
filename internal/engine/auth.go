package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// hubKey is the Docker Hub key in the Docker config file.
const hubKey = "https://index.docker.io/v1/"

const helperTimeout = 10 * time.Second

// RegistryAuth returns the value of the X-Registry-Auth header for a pull of
// image, or an empty string. An empty string means an anonymous pull. Every
// failure gives an empty string: a missing file, bad JSON, no entry or a
// helper that fails.
func RegistryAuth(image string, kind Kind, sys System) string {
	key := registryKey(image)
	for _, f := range authFiles(kind, sys) {
		data, err := sys.ReadFile(f)
		if err != nil {
			continue
		}
		if cred, ok := lookupAuth(data, key, sys); ok {
			return encodeAuth(cred)
		}
	}
	return ""
}

// registryKey returns the config key for the registry of image: the Docker
// Hub key for Docker Hub images, else the registry host.
func registryKey(image string) string {
	first, _, found := strings.Cut(image, "/")
	if !found {
		return hubKey
	}
	if !strings.ContainsAny(first, ".:") && first != "localhost" {
		return hubKey
	}
	switch first {
	case "docker.io", "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		return hubKey
	}
	return first
}

func authFiles(kind Kind, sys System) []string {
	var files []string
	if kind == Podman {
		// Podman order: REGISTRY_AUTH_FILE, then the runtime dir, then the
		// config dir, then (below) the Docker config.
		if f := sys.Getenv("REGISTRY_AUTH_FILE"); f != "" {
			files = append(files, f)
		}
		if x := sys.Getenv("XDG_RUNTIME_DIR"); x != "" {
			files = append(files, filepath.Join(x, "containers", "auth.json"))
		}
		cfg := sys.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(sys.Home, ".config")
		}
		files = append(files, filepath.Join(cfg, "containers", "auth.json"))
	}
	dir := sys.Getenv("DOCKER_CONFIG")
	if dir == "" {
		dir = filepath.Join(sys.Home, ".docker")
	}
	return append(files, filepath.Join(dir, "config.json"))
}

type credential struct {
	Username      string `json:"username,omitempty"`
	Password      string `json:"password,omitempty"`
	IdentityToken string `json:"identitytoken,omitempty"`
	ServerAddress string `json:"serveraddress"`
}

func encodeAuth(c credential) string {
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.URLEncoding.EncodeToString(raw)
}

type authConfig struct {
	Auths map[string]struct {
		Auth          string `json:"auth"`
		IdentityToken string `json:"identitytoken"`
	} `json:"auths"`
	CredHelpers map[string]string `json:"credHelpers"`
	CredsStore  string            `json:"credsStore"`
}

// lookupAuth finds the credentials for key in one config file: first the
// auths entry, then credHelpers, then credsStore.
func lookupAuth(data []byte, key string, sys System) (credential, bool) {
	var cfg authConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return credential{}, false
	}
	names := []string{key}
	if key == hubKey {
		names = append(names, "index.docker.io", "docker.io")
	}
	for _, n := range names {
		e, ok := cfg.Auths[n]
		if !ok {
			continue
		}
		if e.IdentityToken != "" {
			return credential{IdentityToken: e.IdentityToken, ServerAddress: key}, true
		}
		if e.Auth != "" {
			raw, err := base64.StdEncoding.DecodeString(e.Auth)
			if err != nil {
				continue
			}
			user, pass, ok := strings.Cut(string(raw), ":")
			if !ok || user == "" {
				continue
			}
			return credential{Username: user, Password: pass, ServerAddress: key}, true
		}
	}
	helper := cfg.CredsStore
	for _, n := range names {
		if h := cfg.CredHelpers[n]; h != "" {
			helper = h
			break
		}
	}
	if helper == "" || sys.RunHelper == nil {
		return credential{}, false
	}
	out, err := sys.RunHelper(helper, key)
	if err != nil {
		return credential{}, false
	}
	var h struct{ Username, Secret string }
	if json.Unmarshal(out, &h) != nil || h.Secret == "" {
		return credential{}, false
	}
	if h.Username == "<token>" {
		return credential{IdentityToken: h.Secret, ServerAddress: key}, true
	}
	return credential{Username: h.Username, Password: h.Secret, ServerAddress: key}, true
}

func osRunHelper(name, server string) ([]byte, error) {
	if name == "" || strings.ContainsAny(name, `/\`) {
		return nil, exec.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(context.Background(), helperTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker-credential-"+name, "get")
	cmd.Stdin = strings.NewReader(server)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
