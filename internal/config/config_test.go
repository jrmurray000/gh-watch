package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadXDGAndPartialOverrides(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	cfgDir := filepath.Join(tmp, "gh-watch")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `default_tab: actions
fast_interval_seconds: 5
list_percent: 40
merge_method: squash
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.yml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if cfg.DefaultTab != "actions" || cfg.FastIntervalSeconds != 5 || cfg.IntervalSeconds != 30 || cfg.ListPercent != 40 || cfg.MergeMethod != "squash" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadInvalidYAMLAndBadValuesWarn(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfgDir := filepath.Join(tmp, "gh-watch")
	_ = os.MkdirAll(cfgDir, 0o755)
	cfgFile := filepath.Join(cfgDir, "config.yml")

	// Invalid YAML produces a warning and falls back to defaults.
	_ = os.WriteFile(cfgFile, []byte("default_tab: [broken"), 0o644)
	cfg, warnings := Load()
	if len(warnings) == 0 || !strings.Contains(warnings[0], "invalid YAML") {
		t.Fatalf("expected invalid YAML warning, got %v", warnings)
	}
	if cfg.DefaultTab != "prs" {
		t.Fatalf("expected default tab fallback 'prs', got %q", cfg.DefaultTab)
	}

	// Unknown tab and out-of-range list_percent produce warnings.
	_ = os.WriteFile(cfgFile, []byte("default_tab: bogus\nlist_percent: 95\n"), 0o644)
	cfg, warnings = Load()
	if len(warnings) < 2 {
		t.Fatalf("expected 2 warnings for bad tab and list_percent, got %v", warnings)
	}
	if cfg.DefaultTab != "prs" || cfg.ListPct() != 80 {
		t.Fatalf("unexpected fallback/clamped values: tab=%q listPct=%d", cfg.DefaultTab, cfg.ListPct())
	}
}

func TestExpandPreset(t *testing.T) {
	if got := ExpandPreset("repo:{{current}} is:open", "acme/app"); got != "repo:acme/app is:open" {
		t.Errorf("with repo: got %q", got)
	}
	if got := ExpandPreset("repo:{{current}} is:open", ""); got != "is:open" {
		t.Errorf("without repo: got %q", got)
	}
}
