// Package config loads Castledge's configuration.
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
//
// The structure mirrors the shape of the configuration file: the sections are
// grouped by what they affect, so a reader can find the setting they want
// without knowing the implementation.
type Config struct {
	// Media configures the library.
	Media MediaConfig `yaml:"media"`

	// Network configures discovery and the media server.
	Network NetworkConfig `yaml:"network"`

	// Transcode configures the on-the-fly conversion.
	Transcode TranscodeConfig `yaml:"transcode"`

	// Subtitles configures how subtitles are delivered.
	Subtitles SubtitlesConfig `yaml:"subtitles"`

	// UI configures the web interface.
	UI UIConfig `yaml:"ui"`

	// Log configures the logging.
	Log LogConfig `yaml:"log"`
}

// MediaConfig configures the library.
type MediaConfig struct {
	// Roots are the folders scanned for media.
	Roots []string `yaml:"roots"`

	// Exclude are glob patterns skipped during a scan.
	Exclude []string `yaml:"exclude"`
}

// NetworkConfig configures discovery and the media server.
type NetworkConfig struct {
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

	// DataDir is where the catalogue database is kept. When empty, the
	// platform's configuration directory is used.
	DataDir string `yaml:"data_dir"`
}

// TranscodeConfig configures the on-the-fly conversion.
type TranscodeConfig struct {
	// Enabled turns transcoding on.
	Enabled bool `yaml:"enabled"`

	// VideoEncoder is the encoder to prefer, or "auto".
	VideoEncoder string `yaml:"video_encoder"`

	// AudioEncoder is the audio encoder to prefer, or "auto".
	AudioEncoder string `yaml:"audio_encoder"`

	// MaxResolution caps the output resolution, or 0 for no cap.
	MaxResolution string `yaml:"max_resolution"`

	// MaxBitrate caps the output bitrate in bits per second, or 0.
	MaxBitrate int64 `yaml:"max_bitrate"`

	// Cache configures the on-disk cache.
	Cache CacheConfig `yaml:"cache"`
}

// CacheConfig configures the on-disk cache.
type CacheConfig struct {
	// Enabled turns the cache on.
	Enabled bool `yaml:"enabled"`

	// Dir is the cache directory. When empty, a default is used.
	Dir string `yaml:"dir"`

	// MaxSize is the cache size limit, such as "20GB".
	MaxSize string `yaml:"max_size"`
}

// SubtitlesConfig configures how subtitles are delivered.
type SubtitlesConfig struct {
	// Default is the delivery mode: auto, sidecar, embed, burn or off.
	Default string `yaml:"default"`

	// Languages is the preferred subtitle languages.
	Languages []string `yaml:"languages"`

	// Offset is the timing offset in seconds.
	Offset float64 `yaml:"offset"`

	// Burn configures the burn-in style.
	Burn BurnStyle `yaml:"burn"`
}

// BurnStyle configures how subtitles are rendered into the picture.
type BurnStyle struct {
	// Font is the font name.
	Font string `yaml:"font"`

	// FontFile is a font file path, passed to libass.
	FontFile string `yaml:"font_file"`

	// Size is the font size.
	Size float64 `yaml:"size"`

	// Outline is the outline thickness.
	Outline float64 `yaml:"outline"`

	// MarginV is the vertical margin from the bottom.
	MarginV int `yaml:"margin_v"`
}

// UIConfig configures the web interface.
type UIConfig struct {
	// Bind is the address the web UI listens on.
	Bind string `yaml:"bind"`

	// LANAccess allows the web UI to be reached from the network.
	LANAccess bool `yaml:"lan_access"`
}

// LogConfig configures the logging.
type LogConfig struct {
	// Level is the log level: debug, info, warn or error.
	Level string `yaml:"level"`

	// File is the log file. Empty means stderr only.
	File string `yaml:"file"`
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		Media: MediaConfig{
			Roots:   []string{},
			Exclude: []string{"**/.*", "**/*.sample.*"},
		},
		Network: NetworkConfig{
			Interface:         "auto",
			Host:              "auto",
			Port:              0,
			DiscoveryInterval: "30s",
			SSDPMX:            3,
		},
		Transcode: TranscodeConfig{
			Enabled:      true,
			VideoEncoder: "auto",
			AudioEncoder: "auto",
			Cache: CacheConfig{
				Enabled: true,
				MaxSize: "20GB",
			},
		},
		Subtitles: SubtitlesConfig{
			Default:   "auto",
			Languages: []string{"en", "pt", "es"},
			Burn: BurnStyle{
				Size:    24,
				Outline: 2,
				MarginV: 60,
			},
		},
		UI: UIConfig{
			Bind: "127.0.0.1",
		},
		Log: LogConfig{
			Level: "info",
		},
	}
}

// DefaultPath returns the platform's configuration file path.
func DefaultPath() string {
	switch runtime.GOOS {
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "Castledge", "config.yaml")
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "Castledge", "config.yaml")
		}
	default:
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".config", "castledge", "config.yaml")
		}
	}
	return "config.yaml"
}

// Load reads the configuration.
//
// The file is optional: a missing file is not an error, and the defaults
// are used. This keeps "run it with no setup" working.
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

	// The file is merged onto the defaults, so a partial file only
	// changes what it mentions.
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}

	cfg.applyEnv()
	cfg.expandPaths()
	return cfg, nil
}

// applyEnv applies the environment overrides.
func (c *Config) applyEnv() {
	if v := os.Getenv("STREAMCAST_INTERFACE"); v != "" {
		c.Network.Interface = v
	}
	if v := os.Getenv("STREAMCAST_HOST"); v != "" {
		c.Network.Host = v
	}
	if v := os.Getenv("STREAMCAST_PORT"); v != "" {
		var p int
		if _, err := fmt.Sscanf(v, "%d", &p); err == nil {
			c.Network.Port = p
		}
	}
	if v := os.Getenv("STREAMCAST_LOG_LEVEL"); v != "" {
		c.Log.Level = v
	}
}

// expandPaths resolves ~ in the media roots.
func (c *Config) expandPaths() {
	home, _ := os.UserHomeDir()
	for i, root := range c.Media.Roots {
		p := root
		if strings.HasPrefix(p, "~/") && home != "" {
			p = filepath.Join(home, p[2:])
		}
		c.Media.Roots[i] = filepath.Clean(p)
	}
}
