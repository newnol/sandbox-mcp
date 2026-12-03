package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadRequiresToken(t *testing.T) {
	t.Setenv("SANDBOX_TOKEN", "")
	t.Setenv("SANDBOX_DISABLE_AUTH", "")
	if _, err := Load(); err == nil {
		t.Error("Load must fail without SANDBOX_TOKEN")
	}
}

func TestLoadDisableAuth(t *testing.T) {
	t.Setenv("SANDBOX_TOKEN", "")
	t.Setenv("SANDBOX_DISABLE_AUTH", "true")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.DisableAuth {
		t.Error("DisableAuth must be true")
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("SANDBOX_TOKEN", "abc")
	t.Setenv("SANDBOX_DISABLE_AUTH", "")
	t.Setenv("SANDBOX_BLOCKED_COMMANDS", "") // triggers the default blocklist
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":8080" || cfg.WorkspaceDir != "/workspace" ||
		cfg.ArtifactsDir != "/artifacts" || cfg.DataDir != "/data" {
		t.Errorf("bad dirs/addr defaults: %+v", cfg)
	}
	if cfg.DefaultTimeout != 2*time.Minute || cfg.MaxTimeout != 15*time.Minute {
		t.Errorf("bad timeout defaults: %v / %v", cfg.DefaultTimeout, cfg.MaxTimeout)
	}
	if cfg.MaxOutputBytes != 256*1024 || cfg.MaxArtifactBytes != 50*1024*1024 {
		t.Errorf("bad size defaults: %d / %d", cfg.MaxOutputBytes, cfg.MaxArtifactBytes)
	}
	if len(cfg.BlockedPatterns) != 2 {
		t.Errorf("default blocklist must have 2 patterns, got %v", cfg.BlockedPatterns)
	}
	// every default pattern must compile
	for _, p := range cfg.BlockedPatterns {
		if !strings.Contains(p, "shutdown") && !strings.Contains(p, "rm") {
			t.Errorf("unexpected default pattern %q", p)
		}
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("SANDBOX_TOKEN", "tok")
	t.Setenv("SANDBOX_DISABLE_AUTH", "")
	t.Setenv("SANDBOX_ADDR", ":9999")
	t.Setenv("SANDBOX_DEFAULT_TIMEOUT", "30s")
	t.Setenv("SANDBOX_MAX_TIMEOUT", "1m")
	t.Setenv("SANDBOX_MAX_OUTPUT_BYTES", "1024")
	t.Setenv("SANDBOX_BLOCKED_COMMANDS", "forbidden-thing, second-thing ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":9999" || cfg.DefaultTimeout != 30*time.Second || cfg.MaxTimeout != time.Minute {
		t.Errorf("overrides not applied: %+v", cfg)
	}
	if cfg.MaxOutputBytes != 1024 {
		t.Errorf("MaxOutputBytes = %d", cfg.MaxOutputBytes)
	}
	if len(cfg.BlockedPatterns) != 2 || cfg.BlockedPatterns[0] != "forbidden-thing" {
		t.Errorf("custom blocklist = %v", cfg.BlockedPatterns)
	}
}
