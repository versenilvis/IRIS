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

type RpmCache struct {
	mu sync.RWMutex

	installedPkgs  []CompactPkg
	installedMtime time.Time

	repoPkgs     []CompactPkg
	repoMtime    time.Time
	isRefreshing atomic.Bool
}

var (
	globalRpmCache *RpmCache
	rpmCacheOnce   sync.Once
)

func getRpmCache() *RpmCache {
	rpmCacheOnce.Do(func() {
		globalRpmCache = &RpmCache{}
		globalRpmCache.refreshInstalled()
		globalRpmCache.initRepoCache()
	})
	return globalRpmCache
}

func getRpmDbPaths() []string {
	return []string{
		"/var/lib/rpm/rpmdb.sqlite",
		"/var/lib/rpm/Packages",
		"/usr/lib/sysimage/rpm/rpmdb.sqlite",
	}
}

func (c *RpmCache) refreshInstalled() {
	var dbPath string
	var dbStat os.FileInfo

	for _, p := range getRpmDbPaths() {
		if s, err := os.Stat(p); err == nil {
			dbPath = p
			dbStat = s
			break
		}
	}

	if dbPath == "" || dbStat == nil {
		return
	}

	c.mu.RLock()
	if !c.installedMtime.IsZero() && dbStat.ModTime().Equal(c.installedMtime) {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "rpm", "-qa", "--qf", "%{NAME}\n").Output()
	if err != nil {
		return
	}

	pkgs := make([]CompactPkg, 0, 2000)
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			pkgs = append(pkgs, CompactPkg{Name: line, Desc: "installed"})
		}
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	c.mu.Lock()
	c.installedPkgs = pkgs
	c.installedMtime = dbStat.ModTime()
	c.mu.Unlock()
}

func (c *RpmCache) GetInstalled(partial string) []spec.Suggestion {
	for _, p := range getRpmDbPaths() {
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
	return filterPrefix(c.installedPkgs, partial, "installed")
}

func (c *RpmCache) initRepoCache() {
	home, _ := os.UserHomeDir()
	if home != "" {
		irisCache := filepath.Join(home, ".cache/iris/dnf_repo.cache")
		if stat, err := os.Stat(irisCache); err == nil && time.Since(stat.ModTime()) < 24*time.Hour {
			c.loadFlatRepoCache(irisCache, stat.ModTime())
			return
		}
	}

	go c.triggerBackgroundRepoRefresh()
}

func (c *RpmCache) loadFlatRepoCache(path string, modTime time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	pkgs := make([]CompactPkg, 0, 30000)
	scanner := bufio.NewScanner(f)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			pkgs = append(pkgs, CompactPkg{Name: line, Desc: "rpm"})
		}
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	c.mu.Lock()
	c.repoPkgs = pkgs
	c.repoMtime = modTime
	c.mu.Unlock()
}

func (c *RpmCache) triggerBackgroundRepoRefresh() {
	if !c.isRefreshing.CompareAndSwap(false, true) {
		return
	}
	defer c.isRefreshing.Store(false)

	pmCmd := "dnf"
	if _, err := exec.LookPath("dnf"); err != nil {
		if _, err := exec.LookPath("yum"); err != nil {
			return
		}
		pmCmd = "yum"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, pmCmd, "repoquery", "-q", "--qf", "%{name}").Output()
	if err != nil {
		return
	}

	pkgs := make([]CompactPkg, 0, 30000)
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			pkgs = append(pkgs, CompactPkg{Name: line, Desc: "rpm"})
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
		irisCacheFile := filepath.Join(irisCacheDir, "dnf_repo.cache")

		var outBuf bytes.Buffer
		for _, p := range pkgs {
			outBuf.WriteString(p.Name)
			outBuf.WriteByte('\n')
		}
		_ = os.WriteFile(irisCacheFile, outBuf.Bytes(), 0o644)
	}

	c.mu.Lock()
	c.repoPkgs = pkgs
	c.repoMtime = now
	c.mu.Unlock()
}

func (c *RpmCache) GetRepo(partial string) []spec.Suggestion {
	c.mu.RLock()
	isStale := time.Since(c.repoMtime) > 24*time.Hour
	c.mu.RUnlock()
	if isStale {
		go c.triggerBackgroundRepoRefresh()
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return filterPrefix(c.repoPkgs, partial, "rpm")
}

func dnfInstallGenerator() spec.GeneratorFunc {
	cache := getRpmCache()
	return func(tokens []string, prefix string, partial string) []spec.Suggestion {
		if strings.HasPrefix(partial, "-") {
			return nil
		}
		return cache.GetRepo(partial)
	}
}

func dnfInstalledGenerator(pm string) spec.GeneratorFunc {
	cache := getRpmCache()
	fallback := installedPackageGenerator(pm)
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
