package pkginstaller

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/versenilvis/iris/spec"
)

func TestLookupCompletesLocalPacmanArchive(t *testing.T) {
	dir := t.TempDir()
	spec.SetCWD(dir)
	t.Cleanup(func() { spec.SetCWD("") })
	if err := os.WriteFile(filepath.Join(dir, "example.pkg.tar.zst"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	results := spec.Lookup("pacman -U exam")
	if len(results) != 1 || results[0].Cmd != "pacman -U example.pkg.tar.zst" || !results[0].IsFile {
		t.Fatalf("expected the local package archive as a file, got %+v", results)
	}
}

func TestDetectPacmanContext(t *testing.T) {
	tests := []struct {
		name     string
		tokens   []string
		expected pkgContext
	}{
		{"pacman -S", []string{"pacman", "-S", ""}, ctxRepo},
		{"pacman -Syu", []string{"pacman", "-Syu", "neovim"}, ctxRepo},
		{"pacman -Ss", []string{"pacman", "-Ss", "ripgrep"}, ctxRepo},
		{"pacman -Si", []string{"pacman", "-Si", "htop"}, ctxRepo},
		{"pacman --sync", []string{"pacman", "--sync", "curl"}, ctxRepo},
		{"pacman -R", []string{"pacman", "-R", "neovim"}, ctxInstalled},
		{"pacman -Rs", []string{"pacman", "-Rs", "git"}, ctxInstalled},
		{"pacman -Rns", []string{"pacman", "-Rns", "fish"}, ctxInstalled},
		{"pacman -Q", []string{"pacman", "-Q", "zsh"}, ctxInstalled},
		{"pacman -Qi", []string{"pacman", "-Qi", "bash"}, ctxInstalled},
		{"pacman -Ql", []string{"pacman", "-Ql", "coreutils"}, ctxInstalled},
		{"pacman -Qo", []string{"pacman", "-Qo", "/usr/bin/ls"}, ctxInstalled},
		{"pacman -U", []string{"pacman", "-U", "pkg.tar.zst"}, ctxLocalFile},
		{"pacman -Sl", []string{"pacman", "-Sl", ""}, ctxRepoName},
		{"yay bare pkg", []string{"yay", "neovim"}, ctxRepo},
		{"paru bare pkg", []string{"paru", "ripgrep"}, ctxRepo},
		{"yay -S", []string{"yay", "-S", "htop"}, ctxRepo},
		{"yay -R", []string{"yay", "-R", "tmux"}, ctxInstalled},
		{"yay -Q", []string{"yay", "-Q", "go"}, ctxInstalled},
		{"unknown pacman", []string{"pacman", "foo"}, ctxNone},
		{"empty tokens", []string{}, ctxNone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectPacmanContext(tt.tokens)
			if got != tt.expected {
				t.Errorf("detectPacmanContext(%v) = %v, expected %v", tt.tokens, got, tt.expected)
			}
		})
	}
}

func TestFilterPrefix(t *testing.T) {
	pkgs := []CompactPkg{
		{Name: "git", Desc: "fast vcs"},
		{Name: "git-lfs", Desc: "large file support"},
		{Name: "gita", Desc: "manage multiple git repos"},
		{Name: "go", Desc: "golang"},
		{Name: "neovim", Desc: "vim-fork"},
		{Name: "ripgrep", Desc: "fast grep"},
	}

	t.Run("empty partial returns up to limit", func(t *testing.T) {
		res := filterPrefix(pkgs, "", "default")
		if len(res) != len(pkgs) {
			t.Fatalf("expected %d suggestions, got %d", len(pkgs), len(res))
		}
		if res[0].Cmd != "git" {
			t.Errorf("expected first cmd 'git', got %s", res[0].Cmd)
		}
	})

	t.Run("prefix match git", func(t *testing.T) {
		res := filterPrefix(pkgs, "git", "default")
		if len(res) != 3 {
			t.Fatalf("expected 3 suggestions matching 'git', got %d", len(res))
		}
		expected := []string{"git", "git-lfs", "gita"}
		for i, exp := range expected {
			if res[i].Cmd != exp {
				t.Errorf("index %d: expected %s, got %s", i, exp, res[i].Cmd)
			}
		}
	})

	t.Run("prefix match rip", func(t *testing.T) {
		res := filterPrefix(pkgs, "rip", "default")
		if len(res) != 1 || res[0].Cmd != "ripgrep" {
			t.Fatalf("expected ['ripgrep'], got %v", res)
		}
	})

	t.Run("no match", func(t *testing.T) {
		res := filterPrefix(pkgs, "xyz", "default")
		if len(res) != 0 {
			t.Fatalf("expected 0 matches, got %d", len(res))
		}
	})

	t.Run("empty slice", func(t *testing.T) {
		res := filterPrefix(nil, "git", "default")
		if res != nil {
			t.Fatalf("expected nil for empty slice, got %v", res)
		}
	})
}

func TestParseDesc(t *testing.T) {
	data := []byte(`%FILENAME%
ripgrep-14.1.0-1-x86_64.pkg.tar.zst

%NAME%
ripgrep

%BASE%
ripgrep

%VERSION%
14.1.0-1

%DESC%
A search tool that combines the usability of The Silver Searcher with the raw speed of grep

%CSIZE%
1457812
`)

	name, desc := parseDesc(data)
	if name != "ripgrep" {
		t.Errorf("expected name 'ripgrep', got %q", name)
	}
	if desc != "A search tool that combines the usability of The Silver Searcher with the raw speed of grep" {
		t.Errorf("expected desc 'A search tool...', got %q", desc)
	}
}

func TestPacmanCacheLoadFlatCache(t *testing.T) {
	tmpDir := t.TempDir()
	cachePath := tmpDir + "/test_cache.tsv"
	content := "curl\textra\nneovim\textra\nripgrep\textra\ngit\tcore\n"
	if err := os.WriteFile(cachePath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write test cache file: %v", err)
	}

	cache := &PacmanCache{}
	cache.loadFlatCache(cachePath, time.Now())

	res := cache.GetRepo("neo")
	if len(res) != 1 || res[0].Cmd != "neovim" {
		t.Fatalf("expected ['neovim'], got %v", res)
	}
	if res[0].Desc != "extra" {
		t.Errorf("expected desc 'extra', got %q", res[0].Desc)
	}
}

func TestSmartPacmanGenerator(t *testing.T) {
	gen := smartPacmanGenerator("pacman")

	t.Run("flag partial returns nil", func(t *testing.T) {
		res := gen([]string{"pacman", "-S", "--"}, "pacman -S ", "--")
		if res != nil {
			t.Errorf("expected nil when typing flag partial, got %v", res)
		}
	})

	t.Run("repo name context -Sl", func(t *testing.T) {
		res := gen([]string{"pacman", "-Sl", "co"}, "pacman -Sl ", "co")
		if len(res) != 1 || res[0].Cmd != "core" {
			t.Errorf("expected 'core' repo, got %v", res)
		}
	})

	t.Run("unknown context returns nil", func(t *testing.T) {
		res := gen([]string{"pacman", "foo"}, "pacman ", "foo")
		if res != nil {
			t.Errorf("expected nil for unknown context, got %v", res)
		}
	})
}
