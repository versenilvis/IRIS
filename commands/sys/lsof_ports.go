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

func staticPortTemplates() []spec.Suggestion {
	return []spec.Suggestion{
		{Cmd: ":PORT", Desc: "port number", Priority: 90},
		{Cmd: "TCP:", Desc: "TCP protocol", Priority: 85},
		{Cmd: "UDP:", Desc: "UDP protocol", Priority: 85},
		{Cmd: "4", Desc: "IPv4 only", Priority: 80},
		{Cmd: "6", Desc: "IPv6 only", Priority: 80},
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

	// fallback chain: ss -> lsof -> static template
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

	if len(ports) == 0 {
		ports = staticPortTemplates()
	}

	portCacheMu.Lock()
	cachedPortList = ports
	portCacheTime = time.Now()
	portCacheMu.Unlock()

	return ports
}

var commonDevPorts = []spec.Suggestion{
	{Cmd: ":8080", Desc: "dev / http-alt", Priority: 75},
	{Cmd: ":3000", Desc: "react / next / dev", Priority: 75},
	{Cmd: ":8000", Desc: "dev / uvicorn / http", Priority: 75},
	{Cmd: ":5000", Desc: "flask / dev", Priority: 75},
	{Cmd: ":5432", Desc: "postgresql", Priority: 75},
	{Cmd: ":8443", Desc: "https-alt", Priority: 75},
	{Cmd: ":80", Desc: "http", Priority: 75},
	{Cmd: ":443", Desc: "https", Priority: 75},
	{Cmd: ":6379", Desc: "redis", Priority: 75},
	{Cmd: ":27017", Desc: "mongodb", Priority: 75},
}

func LsofPortGenerator(tokens []string, prefix string, partial string) []spec.Suggestion {
	ports := fetchListeningPorts()
	seen := make(map[string]bool)
	var results []spec.Suggestion

	for _, p := range ports {
		seen[p.Cmd] = true
		if partial == "" || spec.HasPrefix(p.Cmd, partial) || spec.HasPrefix(strings.TrimPrefix(p.Cmd, ":"), partial) || strings.Contains(p.Cmd, partial) {
			results = append(results, p)
		}
	}

	for _, dev := range commonDevPorts {
		if !seen[dev.Cmd] && (partial == "" || spec.HasPrefix(dev.Cmd, partial) || spec.HasPrefix(strings.TrimPrefix(dev.Cmd, ":"), partial)) {
			results = append(results, dev)
		}
	}

	// also include protocol choices when partial matches
	for _, t := range staticPortTemplates() {
		if strings.HasPrefix(t.Cmd, ":") {
			continue
		}
		if partial == "" || spec.HasPrefix(t.Cmd, partial) {
			results = append(results, t)
		}
	}

	return results
}
