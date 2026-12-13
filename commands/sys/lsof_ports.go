package sys

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/versenilvis/iris/spec"
)

var (
	portCacheMu   sync.Mutex
	cachedPortList []spec.Suggestion
	portCacheTime  time.Time
)

func parseSSOutput(out []byte) []spec.Suggestion {
	var results []spec.Suggestion
	seen := make(map[string]bool)

	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}

		addrField := fields[3]
		idx := strings.LastIndex(addrField, ":")
		if idx == -1 || idx == len(addrField)-1 {
			continue
		}
		port := addrField[idx+1:]
		if port == "*" {
			continue
		}

		procName := "listening port"
		if start := strings.Index(line, "((\""); start != -1 {
			rest := line[start+3:]
			if end := strings.Index(rest, "\""); end != -1 {
				procName = rest[:end]
			}
		}

		cmd := ":" + port
		if !seen[cmd] {
			seen[cmd] = true
			results = append(results, spec.Suggestion{
				Cmd:      cmd,
				Desc:     procName,
				Priority: 90,
			})
		}
	}
	return results
}

func parseLsofOutput(out []byte) []spec.Suggestion {
	var results []spec.Suggestion
	seen := make(map[string]bool)
	currentProc := "listening port"

	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		switch line[0] {
		case 'c':
			if len(line) > 1 {
				currentProc = line[1:]
			}
		case 'n':
			addr := line[1:]
			idx := strings.LastIndex(addr, ":")
			if idx == -1 || idx == len(addr)-1 {
				continue
			}
			port := addr[idx+1:]
			if port == "*" {
				continue
			}
			cmd := ":" + port
			if !seen[cmd] {
				seen[cmd] = true
				results = append(results, spec.Suggestion{
					Cmd:      cmd,
					Desc:     currentProc,
					Priority: 90,
				})
			}
		}
	}
	return results
}

var commonDevPorts = []struct {
	port string
	desc string
}{
	{"8080", "http dev"},
	{"3000", "node / web dev"},
	{"8000", "http dev"},
	{"5173", "vite dev"},
	{"5000", "flask / dev"},
	{"8081", "dev server"},
	{"4200", "angular dev"},
	{"8888", "jupyter / dev"},
	{"9000", "dev / service"},
	{"5432", "postgresql"},
	{"3306", "mysql"},
	{"6379", "redis"},
	{"27017", "mongodb"},
	{"80", "http"},
	{"443", "https"},
}

func protocolOptions() []spec.Suggestion {
	return []spec.Suggestion{
		{Cmd: "TCP:", Desc: "TCP protocol", Priority: 80, NoSpace: true},
		{Cmd: "UDP:", Desc: "UDP protocol", Priority: 80, NoSpace: true},
		{Cmd: "4", Desc: "IPv4 only", Priority: 75},
		{Cmd: "6", Desc: "IPv6 only", Priority: 75},
	}
}

func fetchListeningPorts() []spec.Suggestion {
	portCacheMu.Lock()
	if cachedPortList != nil && time.Since(portCacheTime) < 3*time.Second {
		res := cachedPortList
		portCacheMu.Unlock()
		return res
	}
	portCacheMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	var ports []spec.Suggestion

	if ssPath, err := exec.LookPath("ss"); err == nil && ssPath != "" {
		cmd := exec.CommandContext(ctx, ssPath, "-ltnpH")
		if out, err := cmd.Output(); err == nil && len(out) > 0 {
			ports = parseSSOutput(out)
		}
	}

	if len(ports) == 0 {
		if lsofPath, err := exec.LookPath("lsof"); err == nil && lsofPath != "" {
			cmd := exec.CommandContext(ctx, lsofPath, "-nP", "-iTCP", "-sTCP:LISTEN", "-Fcn")
			if out, err := cmd.Output(); err == nil && len(out) > 0 {
				ports = parseLsofOutput(out)
			}
		}
	}

	portCacheMu.Lock()
	cachedPortList = ports
	portCacheTime = time.Now()
	portCacheMu.Unlock()

	return ports
}

func LsofPortGenerator(tokens []string, prefix string, partial string) []spec.Suggestion {
	livePorts := fetchListeningPorts()
	var results []spec.Suggestion
	seen := make(map[string]bool)

	for _, p := range livePorts {
		seen[p.Cmd] = true
		if partial == "" || spec.HasPrefix(p.Cmd, partial) || spec.HasPrefix(strings.TrimPrefix(p.Cmd, ":"), partial) || strings.Contains(p.Cmd, partial) {
			p.Priority = 95
			results = append(results, p)
		}
	}

	for _, cp := range commonDevPorts {
		cmd := ":" + cp.port
		if !seen[cmd] {
			if partial == "" || spec.HasPrefix(cmd, partial) || spec.HasPrefix(cp.port, partial) || strings.Contains(cmd, partial) {
				results = append(results, spec.Suggestion{
					Cmd:      cmd,
					Desc:     cp.desc,
					Priority: 85,
				})
			}
		}
	}

	if !strings.HasPrefix(partial, ":") {
		for _, t := range protocolOptions() {
			if partial == "" || spec.HasPrefix(t.Cmd, partial) {
				results = append(results, t)
			}
		}
	}

	return results
}
