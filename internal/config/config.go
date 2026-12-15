// Package config loads the runtime configuration from environment variables,
// which suits a compose deployment.
package config

import (
	"fmt"
	"net/netip"
	"os"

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
}

// Load builds a Config from the environment, applying defaults for anything
// unset.
func Load() (Config, error) {
	nets, err := httpsec.ParseNets(os.Getenv("VGM_HTTP_ALLOWED_NETS"))
	if err != nil {
		return Config{}, fmt.Errorf("VGM_HTTP_ALLOWED_NETS: %w", err)
	}
	return Config{
		ListenAddr:      getEnv("VGM_LISTEN_ADDR", "127.0.0.1:8800"),
		DBPath:          getEnv("VGM_DB_PATH", "/data/management.db"),
		RootKeyPath:     getEnv("VGM_ROOT_KEY_PATH", "/run/secrets/vgm-root-key"),
		HTTPAllowedNets: nets,
	}, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
