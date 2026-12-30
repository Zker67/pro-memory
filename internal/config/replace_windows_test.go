package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveWhileReaderClosing(t *testing.T) {
	home := t.TempDir()
	cfg := Default()
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	// Windows readers which do not share delete block atomic replacement.
	f, err := os.Open(ConfigPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	closed := make(chan error, 1)
	time.AfterFunc(12*time.Millisecond, func() { closed <- f.Close() })
	cfg.Service.Enabled = !cfg.Service.Enabled
	err = Save(home, cfg)
	if closeErr := <-closed; closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	got, err := Load(home)
	if err != nil || got.Service.Enabled != cfg.Service.Enabled {
		t.Fatalf("new settings not visible: %v", err)
	}
}

func TestSaveBlockedKeepsPreviousConfig(t *testing.T) {
	home := t.TempDir()
	cfg := Default()
	if err := Save(home, cfg); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(ConfigPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg.Service.Enabled = !cfg.Service.Enabled
	if err := Save(home, cfg); err == nil {
		t.Fatal("save succeeded through a persistent sharing violation")
	}
	got, err := Load(home)
	if err != nil || got.Service.Enabled == cfg.Service.Enabled {
		t.Fatalf("previous settings lost: %v", err)
	}
	if left, err := filepath.Glob(filepath.Join(home, "*.tmp")); err != nil || len(left) != 0 {
		t.Fatalf("unexpected temporary files: %v %v", left, err)
	}
}
