// Package config loads StreamCast's configuration.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is the effective configuration.
type Config struct {
	// MediaRoots are the folders scanned for media.
	MediaRoots []string `yaml:"roots"`

	// Exclude are glob patterns skipped during a scan.
	Exclude []string `yaml:"exclude"`

	// Interface is the network interface name, or "auto".
	Interface string `yaml:"interface"`

	// Host is the address advertised in media URLs, or "auto".
	Host string `yaml:"host"`

	// Port is the media server and web UI port. 0 means ephemeral.
	Port int `yaml:"port"`

	// DiscoveryInterval is how often discovery runs.
	DiscoveryInterval string `yaml:"discovery_interval"`

	// SSDPMX is the SSDP MX value.
	SSDPMX int `yaml:"ssdp_mx"`

	// LogLevel is the slog level name.
	LogLevel string `yaml:"level"`
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		MediaRoots:        []string{},
		Exclude:           []string{"**/.*", "**/*.sample.*"},
		Interface:         "auto",
		Host:              "auto",
		Port:              0,
		DiscoveryInterval: "30s",
		SSDPMX:            3,
		LogLevel:          "info",
	}
}

// DefaultPath returns the platform's configuration file path.
func DefaultPath() string {
	switch runtime.GOOS {
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "StreamCast", "config.yaml")
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "StreamCast", "config.yaml")
		}
	default:
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".config", "streamcast", "config.yaml")
		}
	}
	return "config.yaml"
}

// Load reads the configuration.
//
// The file is optional: a missing file is not an error, and the defaults are
// used. This keeps "run it with no setup" working.
func Load(path string) (Config, error) {
	cfg := Default()

	if path == "" {
		path = DefaultPath()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}

	if err := cfg.applyEnv(); err != nil {
		return cfg, err
	}
	cfg.expandPaths()
	return cfg, nil
}

// applyEnv applies the environment overrides.
func (c *Config) applyEnv() error {
	if v := os.Getenv("STREAMCAST_INTERFACE"); v != "" {
		c.Interface = v
	}
	if v := os.Getenv("STREAMCAST_HOST"); v != "" {
		c.Host = v
	}
	if v := os.Getenv("STREAMCAST_PORT"); v != "" {
		var p int
		if _, err := fmt.Sscanf(v, "%d", &p); err == nil {
			c.Port = p
		}
	}
	if v := os.Getenv("STREAMCAST_LOG_LEVEL"); v != "" {
		c.LogLevel = v
	}
	return nil
}

// expandPaths resolves ~ and relative paths in the media roots.
func (c *Config) expandPaths() {
	home, _ := os.UserHomeDir()
	for i, root := range c.MediaRoots {
		p := root
		if strings.HasPrefix(p, "~/") && home != "" {
			p = filepath.Join(home, p[2:])
		}
		c.MediaRoots[i] = filepath.Clean(p)
	}
}
