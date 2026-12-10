package pkginstaller

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/spec"
)

type pkgContext int

const (
	ctxNone pkgContext = iota
	ctxInstalled
	ctxRepo
	ctxLocalFile
	ctxRepoName
)

type CompactPkg struct {
	Name string
	Desc string
}

type PacmanCache struct {
	mu sync.RWMutex

	installedPkgs  []CompactPkg
	installedMtime time.Time

	repoPkgs     []CompactPkg
	syncMtime    time.Time
	isRefreshing atomic.Bool
}

var (
	globalPacmanCache *PacmanCache
	pacmanCacheOnce   sync.Once
)

func getPacmanCache() *PacmanCache {
	pacmanCacheOnce.Do(func() {
		c := &PacmanCache{}
		c.refreshInstalled()
		c.initRepoCache()
		globalPacmanCache = c
	})
	return globalPacmanCache
}

func (c *PacmanCache) refreshInstalled() {
	stat, err := os.Stat("/var/lib/pacman/local")
	if err != nil {
		return
	}

	c.mu.RLock()
	if !c.installedMtime.IsZero() && stat.ModTime().Equal(c.installedMtime) {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()

	entries, err := os.ReadDir("/var/lib/pacman/local")
	if err != nil {
		return
	}

	pkgs := make([]CompactPkg, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		// package dir is formatted as <pkgname>-<pkgver>-<pkgrel>
		lastDash := strings.LastIndex(name, "-")
		if lastDash > 0 {
			prevDash := strings.LastIndex(name[:lastDash], "-")
			if prevDash > 0 {
				name = name[:prevDash]
			}
		}
		pkgs = append(pkgs, CompactPkg{
			Name: name,
			Desc: "installed",
		})
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	c.mu.Lock()
	c.installedPkgs = pkgs
	c.installedMtime = stat.ModTime()
	c.mu.Unlock()
}

func (c *PacmanCache) GetInstalled(partial string) []spec.Suggestion {
	if stat, err := os.Stat("/var/lib/pacman/local"); err == nil {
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

func (c *PacmanCache) initRepoCache() {
	if dir, err := os.UserCacheDir(); err == nil {
		yayCache := filepath.Join(dir, "yay", "completion.cache")
		if stat, err := os.Stat(yayCache); err == nil && time.Since(stat.ModTime()) < 7*24*time.Hour {
			c.loadFlatCache(yayCache, stat.ModTime())
			return
		}
	}
	if dir, err := config.CachePath(); err == nil {
		irisCache := filepath.Join(dir, "pacman_sync.cache")
		if stat, err := os.Stat(irisCache); err == nil {
			syncStat, sErr := os.Stat("/var/lib/pacman/sync")
			if sErr == nil && !syncStat.ModTime().After(stat.ModTime()) {
				c.loadFlatCache(irisCache, stat.ModTime())
				return
			}
		}
	}

	go c.triggerBackgroundSyncRefresh()
}

func (c *PacmanCache) loadFlatCache(path string, modTime time.Time) {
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
		line := scanner.Text()
		idx := strings.IndexByte(line, '\t')
		if idx > 0 {
			pkgs = append(pkgs, CompactPkg{Name: line[:idx], Desc: line[idx+1:]})
		} else if line != "" {
			pkgs = append(pkgs, CompactPkg{Name: line, Desc: "repo"})
		}
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	c.mu.Lock()
	c.repoPkgs = pkgs
	c.syncMtime = modTime
	c.mu.Unlock()
}

func parseDesc(data []byte) (string, string) {
	var name, desc string
	lines := bytes.Split(data, []byte("\n"))
	for i := 0; i < len(lines); i++ {
		line := bytes.TrimSpace(lines[i])
		if bytes.Equal(line, []byte("%NAME%")) && i+1 < len(lines) {
			name = string(bytes.TrimSpace(lines[i+1]))
			i++
		} else if bytes.Equal(line, []byte("%DESC%")) && i+1 < len(lines) {
			desc = string(bytes.TrimSpace(lines[i+1]))
			i++
		}
		if name != "" && desc != "" {
			break
		}
	}
	return name, desc
}

func (c *PacmanCache) triggerBackgroundSyncRefresh() {
	if !c.isRefreshing.CompareAndSwap(false, true) {
		return
	}
	defer c.isRefreshing.Store(false)

	syncStat, err := os.Stat("/var/lib/pacman/sync")
	if err != nil {
		return
	}

	files, err := filepath.Glob("/var/lib/pacman/sync/*.db")
	if err != nil || len(files) == 0 {
		return
	}

	pkgs := make([]CompactPkg, 0, 30000)
	seen := make(map[string]bool)

	for _, dbPath := range files {
		f, err := os.Open(dbPath)
		if err != nil {
			continue
		}
		gz, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			continue
		}
		tr := tar.NewReader(gz)
		var buf bytes.Buffer
		for {
			hdr, err := tr.Next()
			if err != nil {
				break
			}
			if !strings.HasSuffix(hdr.Name, "/desc") {
				continue
			}
			buf.Reset()
			_, _ = io.Copy(&buf, tr)
			name, desc := parseDesc(buf.Bytes())
			if name != "" && !seen[name] {
				seen[name] = true
				pkgs = append(pkgs, CompactPkg{Name: name, Desc: desc})
			}
		}
		_ = gz.Close()
		_ = f.Close()
	}

	slices.SortFunc(pkgs, func(a, b CompactPkg) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	if irisCacheDir, err := config.CachePath(); err == nil {
		_ = os.MkdirAll(irisCacheDir, 0o755)
		irisCacheFile := filepath.Join(irisCacheDir, "pacman_sync.cache")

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
	c.syncMtime = syncStat.ModTime()
	c.mu.Unlock()
}

func (c *PacmanCache) GetRepo(partial string) []spec.Suggestion {
	if syncStat, err := os.Stat("/var/lib/pacman/sync"); err == nil {
		c.mu.RLock()
		needRefresh := syncStat.ModTime().After(c.syncMtime)
		c.mu.RUnlock()
		if needRefresh {
			go c.triggerBackgroundSyncRefresh()
		}
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return filterPrefix(c.repoPkgs, partial, "repo")
}

func detectPacmanContext(tokens []string) pkgContext {
	pm := ""
	if len(tokens) > 0 {
		pm = tokens[0]
	}

	hasRepo := false
	hasInstalled := false
	hasFile := false
	hasRepoName := false

	for i := 1; i < len(tokens); i++ {
		t := tokens[i]
		if !strings.HasPrefix(t, "-") {
			continue
		}
		switch {
		case t == "-Sl":
			hasRepoName = true
		case t == "-S" || strings.HasPrefix(t, "-S") || t == "--sync":
			hasRepo = true
		case t == "-R" || strings.HasPrefix(t, "-R") || t == "--remove":
			hasInstalled = true
		case t == "-Q" || strings.HasPrefix(t, "-Q") || t == "--query":
			hasInstalled = true
		case t == "-U" || strings.HasPrefix(t, "-U") || t == "--upgrade":
			hasFile = true
		case t == "-D" || strings.HasPrefix(t, "-D") || t == "--database":
			hasInstalled = true
		case t == "-F" || strings.HasPrefix(t, "-F") || t == "--files":
			hasRepo = true
		}
	}

	switch {
	case hasFile:
		return ctxLocalFile
	case hasRepoName:
		return ctxRepoName
	case hasInstalled:
		return ctxInstalled
	case hasRepo:
		return ctxRepo
	default:
		// yay and paru search and install from repos/aur by default on bare arguments
		if pm == "yay" || pm == "paru" {
			return ctxRepo
		}
		return ctxNone
	}
}

func staticRepoNames() []spec.Suggestion {
	return []spec.Suggestion{
		{Cmd: "core", Desc: "core repository", Source: "spec"},
		{Cmd: "extra", Desc: "extra repository", Source: "spec"},
		{Cmd: "multilib", Desc: "multilib repository", Source: "spec"},
	}
}

func filterPrefix(pkgs []CompactPkg, partial, defaultDesc string) []spec.Suggestion {
	if len(pkgs) == 0 {
		return nil
	}
	if partial == "" {
		limit := min(50, len(pkgs))
		res := make([]spec.Suggestion, limit)
		for i := range limit {
			desc := pkgs[i].Desc
			if desc == "" {
				desc = defaultDesc
			}
			res[i] = spec.Suggestion{
				Cmd:    pkgs[i].Name,
				Desc:   desc,
				Source: "spec",
			}
		}
		return res
	}

	lowerPartial := strings.ToLower(partial)
	idx, _ := slices.BinarySearchFunc(pkgs, lowerPartial, func(p CompactPkg, target string) int {
		return strings.Compare(strings.ToLower(p.Name), target)
	})

	var results []spec.Suggestion
	for i := idx; i < len(pkgs); i++ {
		if strings.HasPrefix(strings.ToLower(pkgs[i].Name), lowerPartial) {
			desc := pkgs[i].Desc
			if desc == "" {
				desc = defaultDesc
			}
			results = append(results, spec.Suggestion{
				Cmd:    pkgs[i].Name,
				Desc:   desc,
				Source: "spec",
			})
			if len(results) >= 50 {
				break
			}
		} else {
			break
		}
	}
	return results
}

func installedPackageGenerator(pm string) spec.GeneratorFunc {
	return func(tokens []string, _ string, _ string) []spec.Suggestion {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		var cmd *exec.Cmd
		switch pm {
		case "pacman", "yay", "paru":
			cmd = exec.CommandContext(ctx, pm, "-Qq")
		case "apt", "apt-get":
			cmd = exec.CommandContext(ctx, "dpkg-query", "-W", "-f=${Package}\n")
		case "dnf", "yum":
			cmd = exec.CommandContext(ctx, "rpm", "-qa", "--qf", "%{NAME}\n")
		case "brew":
			cmd = exec.CommandContext(ctx, "brew", "list")
		case "mas":
			cmd = exec.CommandContext(ctx, "mas", "list")
		default:
			return nil
		}

		out, err := cmd.Output()
		if err != nil {
			return nil
		}

		var results []spec.Suggestion
		for line := range strings.SplitSeq(string(out), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if pm == "mas" {
				fields := strings.Fields(line)
				if len(fields) < 3 {
					continue
				}
				results = append(results, spec.Suggestion{
					Cmd:  fields[0],
					Desc: strings.Join(fields[1:len(fields)-1], " "),
				})
				continue
			}
			results = append(results, spec.Suggestion{Cmd: line, Desc: "installed"})
		}
		return results
	}
}

func smartPacmanGenerator(pm string) spec.GeneratorFunc {
	fallback := installedPackageGenerator(pm)

	return func(tokens []string, prefix string, partial string) []spec.Suggestion {
		if strings.HasPrefix(partial, "-") {
			return nil
		}

		ctx := detectPacmanContext(tokens)
		switch ctx {
		case ctxInstalled:
			if res := getPacmanCache().GetInstalled(partial); len(res) > 0 {
				return res
			}
			return fallback(tokens, prefix, partial)
		case ctxRepo:
			return getPacmanCache().GetRepo(partial)
		case ctxLocalFile:
			return spec.FileGenerator(".pkg.tar", ".pkg.tar.zst", ".pkg.tar.xz", ".pkg.tar.gz")(tokens, prefix, partial)
		case ctxRepoName:
			return filterPrefix([]CompactPkg{
				{Name: "core", Desc: "core repository"},
				{Name: "extra", Desc: "extra repository"},
				{Name: "multilib", Desc: "multilib repository"},
			}, partial, "")
		default:
			return nil
		}
	}
}

func init() {
	// pacman
	spec.Register(&spec.Spec{
		Name:        "pacman",
		Description: "Arch package manager",
		Options: []spec.Option{
			{Name: "-S", Description: "install package"},
			{Name: "-Syu", Description: "full system upgrade"},
			{Name: "-Sy", Description: "sync database"},
			{Name: "-Su", Description: "upgrade installed"},
			{Name: "-Ss", Description: "search in repos"},
			{Name: "-Si", Description: "show package info"},
			{Name: "-R", Description: "remove package"},
			{Name: "-Rs", Description: "remove + unused deps"},
			{Name: "-Rns", Description: "remove + deps + configs"},
			{Name: "-Q", Description: "query installed"},
			{Name: "-Qq", Description: "query names only"},
			{Name: "-Qs", Description: "search installed"},
			{Name: "-Qi", Description: "installed package info"},
			{Name: "-Qo", Description: "which package owns file"},
			{Name: "-Ql", Description: "list package files"},
			{Name: "-U", Description: "install local package"},
			{Name: "-D", Description: "set install reason"},
			{Name: "--noconfirm", Description: "skip confirmations"},
			{Name: "--needed", Description: "skip up-to-date"},
			{Name: "--asdeps", Description: "mark as dependency"},
			{Name: "--asexplicit", Description: "mark as explicit"},
		},
		Generator: smartPacmanGenerator("pacman"),
	})

	// yay
	spec.Register(&spec.Spec{
		Name:        "yay",
		Description: "AUR helper (pacman wrapper)",
		Options: []spec.Option{
			{Name: "-S", Description: "install package (AUR + repos)"},
			{Name: "-Syu", Description: "full system upgrade + AUR"},
			{Name: "-Ss", Description: "search AUR + repos"},
			{Name: "-Si", Description: "show package info"},
			{Name: "-R", Description: "remove package"},
			{Name: "-Rs", Description: "remove + unused deps"},
			{Name: "-Rns", Description: "remove + deps + configs"},
			{Name: "-Q", Description: "query installed"},
			{Name: "-Qs", Description: "search installed"},
			{Name: "-Qi", Description: "installed package info"},
			{Name: "-Yc", Description: "remove unneeded deps"},
			{Name: "-Y", Description: "yay-specific options"},
			{Name: "--aur", Description: "only AUR results"},
			{Name: "--repo", Description: "only repo results"},
			{Name: "--devel", Description: "update devel packages"},
			{Name: "--noconfirm", Description: "skip confirmations"},
			{Name: "--needed", Description: "skip up-to-date"},
		},
		Generator: smartPacmanGenerator("yay"),
	})

	// paru
	spec.Register(&spec.Spec{
		Name:        "paru",
		Description: "AUR helper (feature-rich)",
		Options: []spec.Option{
			{Name: "-S", Description: "install package"},
			{Name: "-Syu", Description: "full upgrade"},
			{Name: "-Ss", Description: "search"},
			{Name: "-R", Description: "remove"},
			{Name: "-Rs", Description: "remove + deps"},
			{Name: "-Q", Description: "query installed"},
			{Name: "--fm", Description: "file manager for PKGBUILDs"},
			{Name: "--noconfirm", Description: "skip confirmations"},
			{Name: "--aur", Description: "AUR only"},
			{Name: "--repo", Description: "repo only"},
		},
		Generator: smartPacmanGenerator("paru"),
	})

	// apt
	spec.Register(&spec.Spec{
		Name:        "apt",
		Description: "Debian/Ubuntu package manager",
		Subcommands: []spec.Subcommand{
			{Name: "install", Description: "install packages", Generator: aptInstallGenerator()},
			{Name: "remove", Description: "remove packages", Generator: aptInstalledGenerator()},
			{Name: "purge", Description: "remove + config files", Generator: aptInstalledGenerator()},
			{Name: "autoremove", Description: "remove unused deps"},
			{Name: "update", Description: "refresh package lists"},
			{Name: "upgrade", Description: "upgrade installed"},
			{Name: "full-upgrade", Description: "upgrade with auto remove"},
			{Name: "dist-upgrade", Description: "smart upgrade"},
			{Name: "search", Description: "search packages"},
			{Name: "show", Description: "show package info"},
			{Name: "list", Description: "list packages", Options: []spec.Option{
				{Name: "--installed", Description: "installed only"},
				{Name: "--upgradable", Description: "upgradable only"},
			}},
			{Name: "download", Description: "download package (no install)"},
			{Name: "clean", Description: "clear local repo"},
			{Name: "autoclean", Description: "clear old cached packages"},
			{Name: "depends", Description: "show dependencies"},
			{Name: "rdepends", Description: "show reverse dependencies"},
		},
		Options: []spec.Option{
			{Name: "-y", Description: "yes to all"},
			{Name: "--no-install-recommends", Description: "skip recommends"},
			{Name: "--dry-run", Description: "simulate"},
			{Name: "-q", Description: "quiet"},
			{Name: "--fix-broken", Description: "fix broken deps"},
		},
	})

	// apt-get
	spec.Register(&spec.Spec{
		Name:        "apt-get",
		Description: "Debian/Ubuntu package manager (low-level)",
		Subcommands: []spec.Subcommand{
			{Name: "install", Description: "install packages", Generator: aptInstallGenerator()},
			{Name: "remove", Description: "remove packages", Generator: aptInstalledGenerator()},
			{Name: "purge", Description: "remove + configs", Generator: aptInstalledGenerator()},
			{Name: "autoremove", Description: "remove unused deps"},
			{Name: "update", Description: "refresh package lists"},
			{Name: "upgrade", Description: "upgrade installed"},
			{Name: "dist-upgrade", Description: "smart upgrade"},
			{Name: "clean", Description: "clean cache"},
			{Name: "autoclean", Description: "clean old packages"},
			{Name: "download", Description: "download only"},
			{Name: "source", Description: "get source package"},
		},
		Options: []spec.Option{
			{Name: "-y", Description: "yes to all"},
			{Name: "--no-install-recommends", Description: "skip recommends"},
			{Name: "-q", Description: "quiet"},
			{Name: "-s", Description: "simulate"},
			{Name: "--fix-missing", Description: "fix missing"},
		},
	})

	// dnf (Fedora/RHEL)
	spec.Register(&spec.Spec{
		Name:        "dnf",
		Description: "Fedora/RHEL package manager",
		Subcommands: []spec.Subcommand{
			{Name: "install", Description: "install packages", Generator: dnfInstallGenerator()},
			{Name: "remove", Description: "remove packages", Generator: dnfInstalledGenerator("dnf")},
			{Name: "update", Description: "update packages"},
			{Name: "upgrade", Description: "upgrade system"},
			{Name: "search", Description: "search packages"},
			{Name: "info", Description: "show package info"},
			{Name: "list", Description: "list packages"},
			{Name: "autoremove", Description: "remove unneeded"},
			{Name: "clean", Description: "clean cache", Subcommands: []spec.Subcommand{
				{Name: "all", Description: "clean all"},
				{Name: "packages", Description: "clean packages"},
				{Name: "metadata", Description: "clean metadata"},
			}},
			{Name: "repolist", Description: "list repos"},
			{Name: "history", Description: "transaction history"},
			{Name: "group", Description: "manage package groups"},
		},
		Options: []spec.Option{
			{Name: "-y", Description: "yes to all"},
			{Name: "-q", Description: "quiet"},
			{Name: "--best", Description: "install best"},
			{Name: "--allowerasing", Description: "allow package replacement"},
			{Name: "--no-best", Description: "allow older versions"},
		},
	})

	// yum (RHEL/CentOS legacy)
	spec.Register(&spec.Spec{
		Name:        "yum",
		Description: "RHEL/CentOS package manager (legacy)",
		Subcommands: []spec.Subcommand{
			{Name: "install", Description: "install packages", Generator: dnfInstallGenerator()},
			{Name: "remove", Description: "remove packages", Generator: dnfInstalledGenerator("yum")},
			{Name: "update", Description: "update packages"},
			{Name: "search", Description: "search packages"},
			{Name: "info", Description: "show package info"},
			{Name: "list", Description: "list packages"},
			{Name: "clean", Description: "clean cache"},
			{Name: "repolist", Description: "list repos"},
		},
		Options: []spec.Option{
			{Name: "-y", Description: "yes to all"},
			{Name: "-q", Description: "quiet"},
		},
	})

	// brew (macOS / Linux Homebrew)
	spec.Register(&spec.Spec{
		Name:        "brew",
		Description: "Homebrew package manager",
		Subcommands: []spec.Subcommand{
			{Name: "install", Description: "install formula/cask", Generator: brewInstallGenerator()},
			{Name: "uninstall", Description: "remove formula", Generator: brewInstalledGenerator()},
			{Name: "reinstall", Description: "reinstall formula", Generator: brewInstalledGenerator()},
			{Name: "update", Description: "update Homebrew"},
			{Name: "upgrade", Description: "upgrade packages"},
			{Name: "search", Description: "search formulas"},
			{Name: "info", Description: "show package info"},
			{Name: "list", Description: "list installed"},
			{Name: "outdated", Description: "list outdated"},
			{Name: "doctor", Description: "check system"},
			{Name: "cleanup", Description: "remove old versions"},
			{Name: "tap", Description: "add tap repo"},
			{Name: "untap", Description: "remove tap"},
			{Name: "services", Description: "manage services", Subcommands: []spec.Subcommand{
				{Name: "start", Description: "start service"},
				{Name: "stop", Description: "stop service"},
				{Name: "restart", Description: "restart service"},
				{Name: "list", Description: "list services"},
			}},
			{Name: "cask", Description: "manage GUI apps", Subcommands: []spec.Subcommand{
				{Name: "install", Description: "install cask", Generator: brewInstallGenerator()},
				{Name: "uninstall", Description: "remove cask", Generator: brewInstalledGenerator()},
				{Name: "list", Description: "list casks"},
			}},
			{Name: "pin", Description: "pin formula version", Generator: brewInstalledGenerator()},
			{Name: "unpin", Description: "unpin formula", Generator: brewInstalledGenerator()},
			{Name: "link", Description: "create symlinks", Generator: brewInstalledGenerator()},
			{Name: "unlink", Description: "remove symlinks", Generator: brewInstalledGenerator()},
		},
		Options: []spec.Option{
			{Name: "--cask", Description: "target GUI app"},
			{Name: "--formula", Description: "target formula"},
			{Name: "--force", Description: "force operation"},
			{Name: "--verbose", Description: "verbose"},
			{Name: "--dry-run", Description: "simulate"},
		},
	})

	// mas
	spec.Register(&spec.Spec{
		Name:        "mas",
		Description: "Third-party command-line interface for the Mac App Store",
		Subcommands: []spec.Subcommand{
			{Name: "config", Description: "Output mas config & related system info"},
			{Name: "get", Aliases: []string{"purchase"}, Description: "Get & install free apps from the App Store"},
			{Name: "home", Description: "Open App Store app pages in the default web browser", Generator: installedPackageGenerator("mas")},
			{Name: "install", Description: "Install previously gotten apps from the App Store"},
			{Name: "list", Description: "List apps installed from the App Store", Generator: installedPackageGenerator("mas")},
			{Name: "lookup", Aliases: []string{"info"}, Description: "Output app info from the App Store", Generator: installedPackageGenerator("mas")},
			{Name: "lucky", Description: "Install the first app returned from searching the App Store"},
			{Name: "open", Description: "Open app page in 'App Store.app'", Generator: installedPackageGenerator("mas")},
			{Name: "outdated", Description: "List pending app updates from the App Store"},
			{Name: "reset", Description: "Reset App Store processes & clear cached App Store downloads"},
			{Name: "search", Description: "Search for apps in the App Store"},
			{Name: "seller", Aliases: []string{"vendor"}, Description: "Open apps' seller pages in the default web browser", Generator: installedPackageGenerator("mas")},
			{Name: "signout", Description: "Sign out of the App Store"},
			{Name: "uninstall", Description: "Uninstall apps installed from the App Store", Generator: installedPackageGenerator("mas")},
			{Name: "update", Aliases: []string{"upgrade"}, Description: "Update outdated apps installed from the App Store"},
			{Name: "version", Description: "Output version number"},
			{Name: "help", Description: "Show subcommand help information"},
		},
	})

	// snap
	spec.Register(&spec.Spec{
		Name:        "snap",
		Description: "snap package manager",
		Subcommands: []spec.Subcommand{
			{Name: "install", Description: "install snap"},
			{Name: "remove", Description: "remove snap"},
			{Name: "refresh", Description: "update snaps"},
			{Name: "list", Description: "list installed"},
			{Name: "find", Description: "search snaps"},
			{Name: "info", Description: "show snap info"},
			{Name: "run", Description: "run snap app"},
			{Name: "connect", Description: "connect snap plug"},
			{Name: "disconnect", Description: "disconnect snap plug"},
			{Name: "revert", Description: "revert to previous"},
			{Name: "enable", Description: "enable snap"},
			{Name: "disable", Description: "disable snap"},
		},
		Options: []spec.Option{
			{Name: "--classic", Description: "classic confinement"},
			{Name: "--beta", Description: "beta channel"},
			{Name: "--edge", Description: "edge channel"},
			{Name: "--channel", Description: "specific channel"},
		},
	})

	// flatpak
	spec.Register(&spec.Spec{
		Name:        "flatpak",
		Description: "flatpak package manager",
		Subcommands: []spec.Subcommand{
			{Name: "install", Description: "install application"},
			{Name: "uninstall", Description: "remove application"},
			{Name: "update", Description: "update applications"},
			{Name: "list", Description: "list installed"},
			{Name: "search", Description: "search applications"},
			{Name: "info", Description: "show app info"},
			{Name: "run", Description: "run application"},
			{Name: "remote-add", Description: "add remote"},
			{Name: "remote-delete", Description: "delete remote"},
			{Name: "remote-list", Description: "list remotes"},
			{Name: "repair", Description: "repair installation"},
		},
		Options: []spec.Option{
			{Name: "--user", Description: "user installation"},
			{Name: "--system", Description: "system installation"},
			{Name: "-y", Description: "non-interactive"},
		},
	})
}
