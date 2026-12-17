// Package config loads the runtime configuration from environment variables,
// which suits a compose deployment.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path"
	"strings"

	"github.com/voidgrid/voidgrid-management/internal/httpsec"
)

// Config holds the runtime configuration.
type Config struct {
	// ListenAddr is the address the HTTP server binds to.
	ListenAddr string

	// DBPath is the SQLite database file.
	DBPath string

	// RootKeyPath is the 0600 root encryption key file. It encrypts the TOTP
	// seed and the OIDC client secret.
	RootKeyPath string

	// HTTPAllowedNets lists networks (home LAN, VPN) whose sign-ins over plain
	// HTTP are allowed. Empty means Secure cookies everywhere.
	HTTPAllowedNets []netip.Prefix

	// DockerSocket is the Docker Engine's unix socket, as seen by this process.
	DockerSocket string

	// StackDirs are the host directories stacks are read from (design S10).
	// Containers whose compose working directory is elsewhere are never shown.
	// Empty means no stacks.
	StackDirs []string
}

// Load builds a Config from the environment, applying defaults for anything
// unset.
func Load() (Config, error) {
	nets, err := httpsec.ParseNets(os.Getenv("VGM_HTTP_ALLOWED_NETS"))
	if err != nil {
		return Config{}, fmt.Errorf("VGM_HTTP_ALLOWED_NETS: %w", err)
	}
	stackDirs, err := parseStackDirs(os.Getenv("VGM_STACK_DIRS"))
	if err != nil {
		return Config{}, fmt.Errorf("VGM_STACK_DIRS: %w", err)
	}
	return Config{
		ListenAddr:      getEnv("VGM_LISTEN_ADDR", "127.0.0.1:8800"),
		DBPath:          getEnv("VGM_DB_PATH", "/data/management.db"),
		RootKeyPath:     getEnv("VGM_ROOT_KEY_PATH", "/run/secrets/vgm-root-key"),
		HTTPAllowedNets: nets,
		DockerSocket:    getEnv("VGM_DOCKER_SOCKET", "/var/run/docker.sock"),
		StackDirs:       stackDirs,
	}, nil
}

// parseStackDirs reads a comma-separated list of absolute directories. The root
// directory is refused: it would put every compose container on the host in
// scope, which is what the setting exists to prevent.
func parseStackDirs(raw string) ([]string, error) {
	var dirs []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !path.IsAbs(part) {
			return nil, fmt.Errorf("%q is not an absolute path", part)
		}
		dir := path.Clean(part)
		if dir == "/" {
			return nil, errors.New("the root directory is not allowed")
		}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
