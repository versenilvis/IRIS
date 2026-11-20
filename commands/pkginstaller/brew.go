package pkginstaller

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/versenilvis/iris/spec"
)

type BrewCache struct {
	mu sync.RWMutex

	installedPkgs  []CompactPkg
	installedMtime time.Time

	repoPkgs     []CompactPkg
	repoFetched  time.Time
	isRefreshing atomic.Bool
}

var (
	globalBrewCache *BrewCache
	brewCacheOnce   sync.Once
)

func getBrewCache() *BrewCache {
	brewCacheOnce.Do(func() {
		globalBrewCache = &BrewCache{}
		globalBrewCache.refreshInstalled()
		globalBrewCache.initRepoCache()
	})
	return globalBrewCache
}

func getBrewCellarPaths() []string {
	if env := os.Getenv("HOMEBREW_CELLAR"); env != "" {
		return []string{env}
	}
	return []string{
		"/opt/homebrew/Cellar",
		"/usr/local/Cellar",
		"/home/linuxbrew/.linuxbrew/Cellar",
	}
}

func getBrewCaskroomPaths() []string {
	if env := os.Getenv("HOMEBREW_CASKROOM"); env != "" {
		return []string{env}
	}
	return []string{
		"/opt/homebrew/Caskroom",
		"/usr/local/Caskroom",
		"/home/linuxbrew/.linuxbrew/Caskroom",
	}
}

func (c *BrewCache) refreshInstalled() {
	var cellarPath string
	var cellarStat os.FileInfo

	for _, p := range getBrewCellarPaths() {
		if s, err := os.Stat(p); err == nil {
			cellarPath = p
			cellarStat = s
			break
		}
	}

	if cellarPath == "" || cellarStat == nil {
		return
	}

	c.mu.RLock()
	if !c.installedMtime.IsZero() && cellarStat.ModTime().Equal(c.installedMtime) {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()

	entries, err := os.ReadDir(cellarPath)
	if err != nil {
		return
	}

	pkgs := make([]CompactPkg, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			pkgs = append(pkgs, CompactPkg{Name: e.Name(), Desc: "formula"})
		}
	}

	for _, cp := range getBrewCaskroomPaths() {
		if cEntries, err := os.ReadDir(cp); err == nil {
			for _, ce := range cEntries {
				if ce.IsDir() && !strings.HasPrefix(ce.Name(), ".") {
					pkgs = append(pkgs, CompactPkg{Name: ce.Name(), Desc: "cask"})
				}
			}
			break
		}
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	c.mu.Lock()
	c.installedPkgs = pkgs
	c.installedMtime = cellarStat.ModTime()
	c.mu.Unlock()
}

func (c *BrewCache) GetInstalled(partial string) []spec.Suggestion {
	for _, p := range getBrewCellarPaths() {
		if s, err := os.Stat(p); err == nil {
			c.mu.RLock()
			needRefresh := s.ModTime().After(c.installedMtime)
			c.mu.RUnlock()
			if needRefresh {
				c.refreshInstalled()
			}
			break
		}
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return filterPrefix(c.installedPkgs, partial, "formula")
}

func (c *BrewCache) initRepoCache() {
	home, _ := os.UserHomeDir()
	if home != "" {
		irisCache := filepath.Join(home, ".cache/iris/brew_formulae.cache")
		if stat, err := os.Stat(irisCache); err == nil && time.Since(stat.ModTime()) < 24*time.Hour {
			c.loadFlatRepoCache(irisCache, stat.ModTime())
			return
		}
	}

	go c.triggerBackgroundRepoRefresh()
}

func (c *BrewCache) loadFlatRepoCache(path string, modTime time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	pkgs := make([]CompactPkg, 0, 12000)
	scanner := bufio.NewScanner(f)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		idx := strings.IndexByte(line, '\t')
		if idx > 0 {
			pkgs = append(pkgs, CompactPkg{Name: line[:idx], Desc: line[idx+1:]})
		} else if line != "" {
			pkgs = append(pkgs, CompactPkg{Name: line, Desc: "formula"})
		}
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	c.mu.Lock()
	c.repoPkgs = pkgs
	c.repoFetched = modTime
	c.mu.Unlock()
}

func (c *BrewCache) triggerBackgroundRepoRefresh() {
	if !c.isRefreshing.CompareAndSwap(false, true) {
		return
	}
	defer c.isRefreshing.Store(false)

	if _, err := exec.LookPath("brew"); err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	outFormulae, err := exec.CommandContext(ctx, "brew", "formulae").Output()
	if err != nil {
		return
	}

	pkgs := make([]CompactPkg, 0, 12000)
	for line := range strings.SplitSeq(string(outFormulae), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			pkgs = append(pkgs, CompactPkg{Name: line, Desc: "formula"})
		}
	}

	if outCasks, err := exec.CommandContext(ctx, "brew", "casks").Output(); err == nil {
		for line := range strings.SplitSeq(string(outCasks), "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				pkgs = append(pkgs, CompactPkg{Name: line, Desc: "cask"})
			}
		}
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	now := time.Now()
	home, _ := os.UserHomeDir()
	if home != "" {
		irisCacheDir := filepath.Join(home, ".cache/iris")
		_ = os.MkdirAll(irisCacheDir, 0o755)
		irisCacheFile := filepath.Join(irisCacheDir, "brew_formulae.cache")

		var outBuf bytes.Buffer
		for _, p := range pkgs {
			outBuf.WriteString(p.Name)
			outBuf.WriteByte('\t')
			outBuf.WriteString(p.Desc)
			outBuf.WriteByte('\n')
		}
		_ = os.WriteFile(irisCacheFile, outBuf.Bytes(), 0o644)
	}

	c.mu.Lock()
	c.repoPkgs = pkgs
	c.repoFetched = now
	c.mu.Unlock()
}

func (c *BrewCache) GetRepo(partial string) []spec.Suggestion {
	c.mu.RLock()
	isStale := time.Since(c.repoFetched) > 24*time.Hour
	c.mu.RUnlock()
	if isStale {
		go c.triggerBackgroundRepoRefresh()
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return filterPrefix(c.repoPkgs, partial, "formula")
}

func brewInstallGenerator() spec.GeneratorFunc {
	cache := getBrewCache()
	return func(tokens []string, prefix string, partial string) []spec.Suggestion {
		if strings.HasPrefix(partial, "-") {
			return nil
		}
		return cache.GetRepo(partial)
	}
}

func brewInstalledGenerator() spec.GeneratorFunc {
	cache := getBrewCache()
	fallback := installedPackageGenerator("brew")
	return func(tokens []string, prefix string, partial string) []spec.Suggestion {
		if strings.HasPrefix(partial, "-") {
			return nil
		}
		if res := cache.GetInstalled(partial); len(res) > 0 {
			return res
		}
		return fallback(tokens, prefix, partial)
	}
}
