package pkginstaller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/versenilvis/iris/spec"
)

type NixCache struct {
	mu             sync.RWMutex
	installedPkgs  []CompactPkg
	installedMtime time.Time
}

var (
	globalNixCache *NixCache
	nixCacheOnce   sync.Once
)

func getNixCache() *NixCache {
	nixCacheOnce.Do(func() {
		globalNixCache = &NixCache{}
		globalNixCache.refreshInstalled()
	})
	return globalNixCache
}

func (c *NixCache) refreshInstalled() {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}

	manifestPaths := []string{
		filepath.Join(home, ".nix-profile", "manifest.json"),
		filepath.Join(home, ".local", "state", "nix", "profiles", "profile", "manifest.json"),
	}

	var targetPath string
	var stat os.FileInfo
	for _, p := range manifestPaths {
		if s, sErr := os.Stat(p); sErr == nil {
			targetPath = p
			stat = s
			break
		}
	}

	if targetPath == "" || stat == nil {
		return
	}

	c.mu.RLock()
	if !c.installedMtime.IsZero() && stat.ModTime().Equal(c.installedMtime) {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()

	data, err := os.ReadFile(targetPath)
	if err != nil {
		return
	}

	pkgs := parseNixManifest(data)
	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	c.mu.Lock()
	c.installedPkgs = pkgs
	c.installedMtime = stat.ModTime()
	c.mu.Unlock()
}

func parseNixManifest(data []byte) []CompactPkg {
	var raw struct {
		Elements any `json:"elements"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}

	seen := make(map[string]bool)
	var pkgs []CompactPkg

	addPkg := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" && !seen[name] {
			seen[name] = true
			pkgs = append(pkgs, CompactPkg{Name: name, Desc: "installed"})
		}
	}

	switch v := raw.Elements.(type) {
	case []any:
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if attr, ok := m["attrPath"].(string); ok && attr != "" {
				// attrPath e.g. packages.x86_64-linux.ripgrep or legacyPackages.x86_64-linux.git
				parts := strings.Split(attr, ".")
				addPkg(parts[len(parts)-1])
				continue
			}
			if paths, ok := m["storePaths"].([]any); ok && len(paths) > 0 {
				if sPath, ok := paths[0].(string); ok {
					// format: /nix/store/<hash>-<name>-<ver>
					base := filepath.Base(sPath)
					dash := strings.Index(base, "-")
					if dash > 0 && dash+1 < len(base) {
						nameWithVer := base[dash+1:]
						lastDash := strings.LastIndex(nameWithVer, "-")
						if lastDash > 0 {
							addPkg(nameWithVer[:lastDash])
						} else {
							addPkg(nameWithVer)
						}
					}
				}
			}
		}
	case map[string]any:
		for k := range v {
			addPkg(k)
		}
	}

	return pkgs
}

func (c *NixCache) GetInstalled(partial string) []spec.Suggestion {
	c.refreshInstalled()
	c.mu.RLock()
	defer c.mu.RUnlock()
	return filterPrefix(c.installedPkgs, partial, "installed")
}

func nixInstalledGenerator() spec.GeneratorFunc {
	cache := getNixCache()
	return func(tokens []string, prefix string, partial string) []spec.Suggestion {
		if strings.HasPrefix(partial, "-") {
			return nil
		}
		return cache.GetInstalled(partial)
	}
}

func nixInstallableGenerator() spec.GeneratorFunc {
	return func(tokens []string, prefix string, partial string) []spec.Suggestion {
		if strings.HasPrefix(partial, "-") {
			return nil
		}
		// common flake prefixes and top level inputs
		flakePrefixes := []CompactPkg{
			{Name: "nixpkgs#", Desc: "Nixpkgs package"},
			{Name: "nixpkgs#legacyPackages.", Desc: "legacy packages"},
			{Name: ".#", Desc: "current flake target"},
		}
		return filterPrefix(flakePrefixes, partial, "flake")
	}
}

func init() {
	// nix modern CLI
	spec.Register(&spec.Spec{
		Name:        "nix",
		Description: "purely functional package manager",
		Subcommands: []spec.Subcommand{
			{Name: "shell", Description: "run shell with packages available", Generator: nixInstallableGenerator()},
			{Name: "run", Description: "run a Nix application", Generator: nixInstallableGenerator()},
			{Name: "build", Description: "build derivation or fetch flake", Generator: nixInstallableGenerator()},
			{Name: "develop", Description: "run build environment shell", Generator: nixInstallableGenerator()},
			{Name: "profile", Description: "manage Nix profiles", Subcommands: []spec.Subcommand{
				{Name: "install", Description: "install packages into profile", Generator: nixInstallableGenerator()},
				{Name: "list", Description: "list packages in profile"},
				{Name: "remove", Description: "remove package from profile", Generator: nixInstalledGenerator()},
				{Name: "upgrade", Description: "upgrade packages in profile", Generator: nixInstalledGenerator()},
				{Name: "history", Description: "show history of profile"},
				{Name: "rollback", Description: "roll back to previous profile"},
			}},
			{Name: "flake", Description: "manage flakes", Subcommands: []spec.Subcommand{
				{Name: "check", Description: "check flake outputs"},
				{Name: "init", Description: "create flake in current directory"},
				{Name: "lock", Description: "create missing lock file entries"},
				{Name: "metadata", Description: "show flake metadata"},
				{Name: "new", Description: "create flake from template"},
				{Name: "show", Description: "show outputs of a flake"},
				{Name: "update", Description: "update flake lock file"},
			}},
			{Name: "search", Description: "search packages in flake"},
			{Name: "fmt", Description: "reformat files using formatter"},
			{Name: "repl", Description: "start interactive Nix REPL"},
			{Name: "eval", Description: "evaluate a Nix expression"},
			{Name: "log", Description: "show build log"},
			{Name: "store", Description: "manipulate Nix store"},
		},
		Options: []spec.Option{
			{Name: "--extra-experimental-features", Description: "enable experimental features"},
			{Name: "--refresh", Description: "refresh flake cache"},
			{Name: "--offline", Description: "offline mode"},
			{Name: "--help", Description: "show help"},
			{Name: "--version", Description: "show version"},
		},
	})

	// nix-env legacy CLI
	spec.Register(&spec.Spec{
		Name:        "nix-env",
		Description: "manipulate or query Nix user environments",
		Options: []spec.Option{
			{Name: "-i", Description: "install package"},
			{Name: "--install", Description: "install package"},
			{Name: "-e", Description: "uninstall package"},
			{Name: "--uninstall", Description: "uninstall package"},
			{Name: "-u", Description: "upgrade package"},
			{Name: "--upgrade", Description: "upgrade package"},
			{Name: "-q", Description: "query packages"},
			{Name: "--query", Description: "query packages"},
			{Name: "-a", Description: "query available"},
			{Name: "-s", Description: "query status"},
			{Name: "-A", Description: "select by attribute path"},
			{Name: "--list-generations", Description: "list profile generations"},
			{Name: "--delete-generations", Description: "delete profile generations"},
			{Name: "--switch-generation", Description: "switch to generation"},
			{Name: "--rollback", Description: "roll back to previous generation"},
		},
		Generator: nixInstalledGenerator(),
	})
}
