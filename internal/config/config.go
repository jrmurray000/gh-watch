package config

import (
	"fmt"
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
	DefaultTab          string            `yaml:"default_tab"`
	FastIntervalSeconds int               `yaml:"fast_interval_seconds"`
	IntervalSeconds     int               `yaml:"interval_seconds"`
	ListPercent         int               `yaml:"list_percent"`
	Icons               string            `yaml:"icons"`
	MergeMethod         string            `yaml:"merge_method"`
	RepoMergeMethods    map[string]string `yaml:"repo_merge_methods"`
	Presets             []Preset          `yaml:"presets"`
}

// Default returns sensible out-of-the-box settings.
func Default() Config {
	return Config{
		DefaultTab:          "prs",
		FastIntervalSeconds: 8,
		IntervalSeconds:     30,
		ListPercent:         50,
		Icons:               "auto",
		Presets: []Preset{
			{Name: "Repo Open", Query: "repo:{{current}} is:open"},
			{Name: "My Open", Query: "is:open author:@me"},
			{Name: "Review Queue", Query: "is:open review-requested:@me"},
			{Name: "Involves Me", Query: "is:open involves:@me"},
		},
	}
}

// ValidTab reports whether s is a recognized tab name ("prs", "issues", or "actions").
func ValidTab(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "prs", "issues", "actions":
		return true
	default:
		return false
	}
}

// ValidIcons reports whether s is a recognized icon mode ("auto", "nerd", or "unicode").
func ValidIcons(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "auto", "nerd", "unicode":
		return true
	default:
		return false
	}
}

// Load reads ~/.config/gh-watch/config.yml if present, falling back to Default.
// Any parse errors or invalid config values are returned as human-readable warnings.
func Load() (Config, []string) {
	cfg := Default()
	var warnings []string

	path := configPath()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			warnings = append(warnings, fmt.Sprintf("could not read %s: %v", path, err))
		}
		return cfg, warnings
	}

	var fileCfg Config
	if err := yaml.Unmarshal(data, &fileCfg); err != nil {
		warnings = append(warnings, fmt.Sprintf("invalid YAML in %s: %v (using defaults)", path, err))
		return cfg, warnings
	}

	if fileCfg.DefaultTab != "" {
		tab := strings.ToLower(strings.TrimSpace(fileCfg.DefaultTab))
		if ValidTab(tab) {
			cfg.DefaultTab = tab
		} else {
			warnings = append(warnings, fmt.Sprintf("%s: unknown default_tab %q (expected prs, issues, or actions)", path, fileCfg.DefaultTab))
		}
	}
	if fileCfg.FastIntervalSeconds > 0 {
		cfg.FastIntervalSeconds = fileCfg.FastIntervalSeconds
	}
	if fileCfg.IntervalSeconds > 0 {
		cfg.IntervalSeconds = fileCfg.IntervalSeconds
	}
	if fileCfg.ListPercent != 0 {
		if fileCfg.ListPercent < 20 || fileCfg.ListPercent > 80 {
			warnings = append(warnings, fmt.Sprintf("%s: list_percent %d out of range 20-80 (clamping)", path, fileCfg.ListPercent))
		}
		cfg.ListPercent = fileCfg.ListPercent
	}
	if fileCfg.Icons != "" {
		ic := strings.ToLower(strings.TrimSpace(fileCfg.Icons))
		if ValidIcons(ic) {
			cfg.Icons = ic
		} else {
			warnings = append(warnings, fmt.Sprintf("%s: unknown icons %q (expected auto, nerd, or unicode)", path, fileCfg.Icons))
		}
	}
	if fileCfg.MergeMethod != "" {
		m := strings.ToLower(strings.TrimSpace(fileCfg.MergeMethod))
		switch m {
		case "merge", "squash", "rebase":
			cfg.MergeMethod = m
		default:
			warnings = append(warnings, fmt.Sprintf("%s: unknown merge_method %q (expected merge, squash, or rebase)", path, fileCfg.MergeMethod))
		}
	}
	if len(fileCfg.RepoMergeMethods) > 0 {
		cfg.RepoMergeMethods = make(map[string]string, len(fileCfg.RepoMergeMethods))
		for k, v := range fileCfg.RepoMergeMethods {
			cfg.RepoMergeMethods[strings.ToLower(strings.TrimSpace(k))] = strings.ToLower(strings.TrimSpace(v))
		}
	}
	if len(fileCfg.Presets) > 0 {
		cfg.Presets = fileCfg.Presets
	}
	return cfg, warnings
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

// ListPct returns the list (master) pane percentage clamped to [20, 80].
func (c Config) ListPct() int {
	if c.ListPercent <= 0 {
		return 50
	}
	if c.ListPercent < 20 {
		return 20
	}
	if c.ListPercent > 80 {
		return 80
	}
	return c.ListPercent
}

// PreferredMergeMethod returns the user-configured merge method for repo (or global fallback),
// or "" if none is configured.
func (c Config) PreferredMergeMethod(repo string) string {
	if repo != "" && len(c.RepoMergeMethods) > 0 {
		if m := c.RepoMergeMethods[strings.ToLower(strings.TrimSpace(repo))]; m != "" {
			return m
		}
	}
	return c.MergeMethod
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
