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

type AptCache struct {
	mu sync.RWMutex

	installedPkgs  []CompactPkg
	installedMtime time.Time

	repoPkgs     []CompactPkg
	repoMtime    time.Time
	isRefreshing atomic.Bool
}

var (
	globalAptCache *AptCache
	aptCacheOnce   sync.Once
)

func getAptCache() *AptCache {
	aptCacheOnce.Do(func() {
		globalAptCache = &AptCache{}
		globalAptCache.refreshInstalled()
		globalAptCache.initRepoCache()
	})
	return globalAptCache
}

func (c *AptCache) refreshInstalled() {
	stat, err := os.Stat("/var/lib/dpkg/status")
	if err != nil {
		return
	}

	c.mu.RLock()
	if !c.installedMtime.IsZero() && stat.ModTime().Equal(c.installedMtime) {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()

	data, err := os.ReadFile("/var/lib/dpkg/status")
	if err != nil {
		return
	}

	pkgs := parseDpkgStatus(data)

	c.mu.Lock()
	c.installedPkgs = pkgs
	c.installedMtime = stat.ModTime()
	c.mu.Unlock()
}

func parseDpkgStatus(data []byte) []CompactPkg {
	var pkgs []CompactPkg
	seen := make(map[string]bool)
	var currentPkg string
	isInstalled := false

	lines := bytes.Split(data, []byte("\n"))
	for _, line := range lines {
		if bytes.HasPrefix(line, []byte("Package: ")) {
			if currentPkg != "" && isInstalled && !seen[currentPkg] {
				seen[currentPkg] = true
				pkgs = append(pkgs, CompactPkg{Name: currentPkg, Desc: "installed"})
			}
			currentPkg = string(bytes.TrimSpace(line[len("Package: "):]))
			isInstalled = false
		} else if bytes.HasPrefix(line, []byte("Status: ")) {
			if bytes.Contains(line, []byte("installed")) && !bytes.Contains(line, []byte("not-installed")) {
				isInstalled = true
			}
		}
	}
	if currentPkg != "" && isInstalled && !seen[currentPkg] {
		seen[currentPkg] = true
		pkgs = append(pkgs, CompactPkg{Name: currentPkg, Desc: "installed"})
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return pkgs
}

func (c *AptCache) GetInstalled(partial string) []spec.Suggestion {
	if stat, err := os.Stat("/var/lib/dpkg/status"); err == nil {
		c.mu.RLock()
		needRefresh := stat.ModTime().After(c.installedMtime)
		c.mu.RUnlock()
		if needRefresh {
			c.refreshInstalled()
		}
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return filterPrefix(c.installedPkgs, partial, "installed")
}

func (c *AptCache) initRepoCache() {
	home, _ := os.UserHomeDir()
	if home != "" {
		irisCache := filepath.Join(home, ".cache/iris/apt_repo.cache")
		if stat, err := os.Stat(irisCache); err == nil {
			listsStat, lErr := os.Stat("/var/lib/apt/lists")
			if lErr == nil && !listsStat.ModTime().After(stat.ModTime()) {
				c.loadFlatRepoCache(irisCache, stat.ModTime())
				return
			}
		}
	}

	go c.triggerBackgroundRepoRefresh()
}

func (c *AptCache) loadFlatRepoCache(path string, modTime time.Time) {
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
			pkgs = append(pkgs, CompactPkg{Name: line, Desc: "apt"})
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

func (c *AptCache) triggerBackgroundRepoRefresh() {
	if !c.isRefreshing.CompareAndSwap(false, true) {
		return
	}
	defer c.isRefreshing.Store(false)

	listsStat, err := os.Stat("/var/lib/apt/lists")
	if err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "apt-cache", "pkgnames").Output()
	if err != nil {
		return
	}

	pkgs := make([]CompactPkg, 0, 40000)
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			pkgs = append(pkgs, CompactPkg{Name: line, Desc: "apt"})
		}
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	home, _ := os.UserHomeDir()
	if home != "" {
		irisCacheDir := filepath.Join(home, ".cache/iris")
		_ = os.MkdirAll(irisCacheDir, 0o755)
		irisCacheFile := filepath.Join(irisCacheDir, "apt_repo.cache")

		var outBuf bytes.Buffer
		for _, p := range pkgs {
			outBuf.WriteString(p.Name)
			outBuf.WriteByte('\n')
		}
		_ = os.WriteFile(irisCacheFile, outBuf.Bytes(), 0o644)
	}

	c.mu.Lock()
	c.repoPkgs = pkgs
	c.repoMtime = listsStat.ModTime()
	c.mu.Unlock()
}

func (c *AptCache) GetRepo(partial string) []spec.Suggestion {
	if listsStat, err := os.Stat("/var/lib/apt/lists"); err == nil {
		c.mu.RLock()
		needRefresh := listsStat.ModTime().After(c.repoMtime)
		c.mu.RUnlock()
		if needRefresh {
			go c.triggerBackgroundRepoRefresh()
		}
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return filterPrefix(c.repoPkgs, partial, "apt")
}

func aptInstallGenerator() spec.GeneratorFunc {
	cache := getAptCache()
	return func(tokens []string, prefix string, partial string) []spec.Suggestion {
		if strings.HasPrefix(partial, "-") {
			return nil
		}
		return cache.GetRepo(partial)
	}
}

func aptInstalledGenerator() spec.GeneratorFunc {
	cache := getAptCache()
	fallback := installedPackageGenerator("apt")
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
