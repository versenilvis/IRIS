package pkginstaller

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBrewInstallGeneratorFlag(t *testing.T) {
	gen := brewInstallGenerator()
	res := gen([]string{"brew", "install", "--cask"}, "brew install ", "--cask")
	if res != nil {
		t.Errorf("expected nil when typing flag partial, got %v", res)
	}
}

func TestBrewCacheInstalledFromDir(t *testing.T) {
	tmpDir := t.TempDir()
	cellar := filepath.Join(tmpDir, "Cellar")
	if err := os.MkdirAll(filepath.Join(cellar, "ripgrep"), 0o755); err != nil {
		t.Fatalf("failed to create fake formula dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cellar, "neovim"), 0o755); err != nil {
		t.Fatalf("failed to create fake formula dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cellar, ".metadata"), 0o755); err != nil {
		t.Fatalf("failed to create dot dir: %v", err)
	}

	t.Setenv("HOMEBREW_CELLAR", cellar)

	cache := &BrewCache{}
	cache.refreshInstalled()

	res := cache.GetInstalled("rip")
	if len(res) != 1 || res[0].Cmd != "ripgrep" {
		t.Fatalf("expected ['ripgrep'], got %v", res)
	}

	all := cache.GetInstalled("")
	if len(all) != 2 {
		t.Fatalf("expected 2 installed formulae (ignoring .metadata), got %d", len(all))
	}
}

func TestBrewCacheLoadFlatRepoCache(t *testing.T) {
	tmpDir := t.TempDir()
	cachePath := filepath.Join(tmpDir, "brew_test.tsv")
	content := "ripgrep\tformula\ngit\tformula\ngoogle-chrome\tcask\n"
	if err := os.WriteFile(cachePath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write test cache: %v", err)
	}

	cache := &BrewCache{}
	cache.loadFlatRepoCache(cachePath, time.Now())

	res := cache.GetRepo("goo")
	if len(res) != 1 || res[0].Cmd != "google-chrome" {
		t.Fatalf("expected ['google-chrome'], got %v", res)
	}
	if res[0].Desc != "cask" {
		t.Errorf("expected desc 'cask', got %q", res[0].Desc)
	}
}
