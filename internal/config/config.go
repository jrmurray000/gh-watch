package config

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Preset is a saved faceted search query shown in the filter preset picker.
type Preset struct {
	Name  string `yaml:"name"`
	Query string `yaml:"query"`
}

// Config holds user preferences loaded from ~/.config/gh-watch/config.yml
// merged with defaults and CLI flag overrides.
type Config struct {
	DefaultTab          string   `yaml:"default_tab"`
	FastIntervalSeconds int      `yaml:"fast_interval_seconds"`
	IntervalSeconds     int      `yaml:"interval_seconds"`
	SplitPercent        int      `yaml:"split_percent"`
	Presets             []Preset `yaml:"presets"`
}

// Default returns sensible out-of-the-box settings.
func Default() Config {
	return Config{
		DefaultTab:          "prs",
		FastIntervalSeconds: 8,
		IntervalSeconds:     30,
		SplitPercent:        50,
		Presets: []Preset{
			{Name: "Repo Open", Query: "repo:{{current}} is:open"},
			{Name: "My Open", Query: "is:open author:@me"},
			{Name: "Review Queue", Query: "is:open review-requested:@me"},
			{Name: "Involves Me", Query: "is:open involves:@me"},
		},
	}
}

// Load reads ~/.config/gh-watch/config.yml if present, falling back to Default.
func Load() Config {
	cfg := Default()

	path := configPath()
	if path == "" {
		return cfg
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}

	var fileCfg Config
	if err := yaml.Unmarshal(data, &fileCfg); err != nil {
		return cfg
	}

	if fileCfg.DefaultTab != "" {
		cfg.DefaultTab = strings.ToLower(strings.TrimSpace(fileCfg.DefaultTab))
	}
	if fileCfg.FastIntervalSeconds > 0 {
		cfg.FastIntervalSeconds = fileCfg.FastIntervalSeconds
	}
	if fileCfg.IntervalSeconds > 0 {
		cfg.IntervalSeconds = fileCfg.IntervalSeconds
	}
	if fileCfg.SplitPercent > 0 {
		cfg.SplitPercent = fileCfg.SplitPercent
	}
	if len(fileCfg.Presets) > 0 {
		cfg.Presets = fileCfg.Presets
	}
	return cfg
}

func configPath() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "gh-watch", "config.yml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gh-watch", "config.yml")
}

// FastInterval returns the active-CI polling duration.
func (c Config) FastInterval() time.Duration {
	if c.FastIntervalSeconds <= 0 {
		return 8 * time.Second
	}
	return time.Duration(c.FastIntervalSeconds) * time.Second
}

// Interval returns the standard polling duration.
func (c Config) Interval() time.Duration {
	if c.IntervalSeconds <= 0 {
		return 30 * time.Second
	}
	return time.Duration(c.IntervalSeconds) * time.Second
}

// Split returns the master pane split percentage clamped to [20, 80].
func (c Config) Split() int {
	if c.SplitPercent <= 0 {
		return 50
	}
	if c.SplitPercent < 20 {
		return 20
	}
	if c.SplitPercent > 80 {
		return 80
	}
	return c.SplitPercent
}

// ExpandPreset replaces {{current}} with the detected repository (owner/name).
// If currentRepo is empty, any repo:{{current}} token is removed cleanly.
func ExpandPreset(query, currentRepo string) string {
	if currentRepo != "" {
		return strings.TrimSpace(strings.ReplaceAll(query, "{{current}}", currentRepo))
	}
	cleaned := strings.ReplaceAll(query, "repo:{{current}}", "")
	cleaned = strings.ReplaceAll(cleaned, "{{current}}", "")
	return strings.Join(strings.Fields(cleaned), " ")
}
