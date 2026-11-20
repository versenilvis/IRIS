package pkginstaller

import (
	"path/filepath"
	"testing"
	"time"
	"os"
)

func TestDnfInstallGeneratorFlag(t *testing.T) {
	gen := dnfInstallGenerator()
	res := gen([]string{"dnf", "install", "-y"}, "dnf install ", "-y")
	if res != nil {
		t.Errorf("expected nil when typing flag partial, got %v", res)
	}
}

func TestRpmCacheLoadFlatRepoCache(t *testing.T) {
	tmpDir := t.TempDir()
	cachePath := filepath.Join(tmpDir, "dnf_test.tsv")
	content := "curl\nneovim\nripgrep\n"
	if err := os.WriteFile(cachePath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write test cache: %v", err)
	}

	cache := &RpmCache{}
	cache.loadFlatRepoCache(cachePath, time.Now())

	res := cache.GetRepo("neo")
	if len(res) != 1 || res[0].Cmd != "neovim" {
		t.Fatalf("expected ['neovim'], got %v", res)
	}
	if res[0].Desc != "rpm" {
		t.Errorf("expected desc 'rpm', got %q", res[0].Desc)
	}
}
