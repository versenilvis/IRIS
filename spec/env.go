package spec

import (
	"os"
	"sort"
	"strings"
	"sync"
)

var (
	liveEnvMu    sync.RWMutex
	liveEnvNames []string
	livePathEnv  map[string]string
	hasLiveEnv   bool
)

func SetLiveEnv(names []string, paths map[string]string) {
	liveEnvMu.Lock()
	defer liveEnvMu.Unlock()
	liveEnvNames = append([]string(nil), names...)
	livePathEnv = make(map[string]string, len(paths))
	for k, v := range paths {
		livePathEnv[k] = v
	}
	hasLiveEnv = true
}

func ResetLiveEnv() {
	liveEnvMu.Lock()
	defer liveEnvMu.Unlock()
	liveEnvNames = nil
	livePathEnv = nil
	hasLiveEnv = false
}

func ParseLiveEnvPayload(payload string) {
	var names []string
	seen := make(map[string]bool)
	paths := make(map[string]string)

	for line := range strings.SplitSeq(payload, "\n") {
		if line == "" {
			continue
		}
		if name, val, ok := strings.Cut(line, "="); ok {
			if name == "" {
				continue
			}
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
			if strings.HasPrefix(val, "/") || strings.HasPrefix(val, "~") {
				paths[name] = val
			}
			continue
		}
		if !seen[line] {
			seen[line] = true
			names = append(names, line)
		}
	}
	SetLiveEnv(names, paths)
}

func GetEnvNames() []string {
	liveEnvMu.RLock()
	if hasLiveEnv {
		res := append([]string(nil), liveEnvNames...)
		liveEnvMu.RUnlock()
		return res
	}
	liveEnvMu.RUnlock()

	envList := os.Environ()
	seen := make(map[string]bool, len(envList))
	names := make([]string, 0, len(envList))
	for _, entry := range envList {
		name, _, ok := strings.Cut(entry, "=")
		if ok && name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func LookupPathEnv(name string) (string, bool) {
	liveEnvMu.RLock()
	if hasLiveEnv {
		val, ok := livePathEnv[name]
		liveEnvMu.RUnlock()
		return val, ok
	}
	liveEnvMu.RUnlock()

	val, ok := os.LookupEnv(name)
	if !ok || val == "" {
		return "", false
	}
	if strings.HasPrefix(val, "/") || strings.HasPrefix(val, "~") {
		return val, true
	}
	return "", false
}

func envVarSuggestions(prefix string, varCtx VarContext, inQuote bool) []Suggestion {
	names := GetEnvNames()
	if len(names) == 0 {
		return nil
	}

	var exact []string
	var fallback []string
	for _, name := range names {
		if varCtx.Partial == "" || strings.HasPrefix(name, varCtx.Partial) {
			exact = append(exact, name)
		} else if HasPrefix(name, varCtx.Partial) {
			fallback = append(fallback, name)
		}
	}

	// match exact case first; fall back to case-insensitive only when none match
	matched := exact
	priority := 95
	if len(matched) == 0 {
		matched = fallback
		priority = 70
	}
	if len(matched) == 0 {
		return nil
	}

	sort.Strings(matched)

	varPrefix := "$"
	if varCtx.Braced {
		varPrefix = "${"
	}
	noSpace := inQuote || varCtx.Braced

	results := make([]Suggestion, 0, len(matched))
	for _, name := range matched {
		results = append(results, Suggestion{
			Cmd:      prefix + varPrefix + name,
			Desc:     "env var",
			Icon:     "env",
			Priority: priority,
			NoSpace:  noSpace,
		})
	}
	return results
}
