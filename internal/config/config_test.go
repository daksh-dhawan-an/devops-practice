package config

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestLoadServerConfigDefaults(t *testing.T) {
	t.Setenv("PORT", ":9090")
	t.Setenv("TELEMETRY_INTERVAL_MS", "200")

	cfg := LoadServerConfig()
	if cfg.Port != "9090" {
		t.Fatalf("expected Port 9090, got %q", cfg.Port)
	}
	if cfg.SampleInterval.Milliseconds() != 500 {
		t.Fatalf("expected minimum SampleInterval 500ms, got %v", cfg.SampleInterval)
	}
}

func TestLoadPortfolioFromFileAndEmbed(t *testing.T) {
	validJSON := []byte(`{
		"profile": {
			"name": "Test Engineer",
			"title": "Platform SRE",
			"avatarInitials": "TE"
		}
	}`)

	embedded := fstest.MapFS{
		"config/portfolio.json": &fstest.MapFile{Data: validJSON},
	}

	tmpDir := t.TempDir()
	customPath := filepath.Join(tmpDir, "portfolio.json")
	if err := os.WriteFile(customPath, validJSON, 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	cfg, err := LoadPortfolio(customPath, embedded, "config/portfolio.json")
	if err != nil {
		t.Fatalf("unexpected error loading file config: %v", err)
	}
	if cfg.Profile.Name != "Test Engineer" {
		t.Fatalf("unexpected profile name: %q", cfg.Profile.Name)
	}
}

func TestPortfolioValidationFailsWithoutName(t *testing.T) {
	cfg := PortfolioConfig{
		Profile: Profile{Title: "DevOps", AvatarInitials: "DE"},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for missing profile.name")
	}
}
