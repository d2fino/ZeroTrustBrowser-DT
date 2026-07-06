// broker/internal/config/config_test.go
package config

import (
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "test-signing-key")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ListenAddr != ":8090" {
		t.Errorf("ListenAddr = %q, want :8090", cfg.ListenAddr)
	}
	if cfg.Namespace != "zerotrust-rbi" {
		t.Errorf("Namespace = %q, want zerotrust-rbi", cfg.Namespace)
	}
	if cfg.SessionTTL != 30*time.Minute {
		t.Errorf("SessionTTL = %v, want 30m", cfg.SessionTTL)
	}
}

func TestLoad_MissingSigningKey(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("Load() expected error for missing JWT_SIGNING_KEY, got nil")
	}
}
