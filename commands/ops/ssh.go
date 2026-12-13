package ops

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/versenilvis/iris/spec"
)

func sshHostGenerator(tokens []string, _ string, _ string) []spec.Suggestion {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}

	paths := []string{
		filepath.Join(home, ".ssh", "config"),
		"/etc/ssh/ssh_config",
	}

	seen := make(map[string]bool)
	var results []spec.Suggestion

	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			continue
		}

		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			parts := strings.Fields(scanner.Text())
			if len(parts) < 2 || !strings.EqualFold(parts[0], "host") {
				continue
			}

			for _, host := range parts[1:] {
				// skip wildcards
				if strings.ContainsAny(host, "*?!") {
					continue
				}
				if seen[host] {
					continue
				}
				seen[host] = true
				results = append(results, spec.Suggestion{Cmd: host, Desc: "ssh host"})
			}
		}
		_ = scanner.Err()
		_ = f.Close()
	}

	return results
}

func init() {
	sshOptions := []spec.Option{
		{Name: "-p", Description: "port", TakesArg: true},
		{Name: "-i", Description: "identity file", TakesArg: true, Generator: spec.FileGenerator(".pem", ".key", ".pub", "")},
		{Name: "-l", Description: "login name on remote machine", TakesArg: true},
		{Name: "-L", Description: "local port forward", TakesArg: true},
		{Name: "-R", Description: "remote port forward", TakesArg: true},
		{Name: "-D", Description: "dynamic socks proxy", TakesArg: true},
		{Name: "-o", Description: "configuration file format option", TakesArg: true},
		{Name: "-F", Description: "per-user configuration file", TakesArg: true, Generator: spec.FileGenerator()},
		{Name: "-N", Description: "no remote command"},
		{Name: "-f", Description: "background"},
		{Name: "-v", Description: "verbose"},
		{Name: "-vv", Description: "more verbose"},
		{Name: "-vvv", Description: "maximum verbose"},
		{Name: "-A", Description: "agent forwarding"},
		{Name: "-X", Description: "x11 forwarding"},
		{Name: "-Y", Description: "trusted x11 forwarding"},
		{Name: "-C", Description: "compression"},
		{Name: "-t", Description: "force pseudo-terminal allocation"},
		{Name: "-T", Description: "disable pseudo-terminal allocation"},
	}

	spec.Register(&spec.Spec{
		Name:        "ssh",
		Description: "secure shell",
		Generator:   sshHostGenerator,
		Options:     sshOptions,
	})

	spec.Register(&spec.Spec{
		Name:        "scp",
		Description: "secure copy",
		Generator:   sshHostGenerator,
		Options: []spec.Option{
			{Name: "-r", Description: "recursive"},
			{Name: "-p", Description: "port"},
			{Name: "-i", Description: "identity file"},
			{Name: "-P", Description: "remote port"},
		},
	})

	spec.Register(&spec.Spec{
		Name:        "rsync",
		Description: "remote sync",
		Generator:   sshHostGenerator,
		Options: []spec.Option{
			{Name: "-av", Description: "archive + verbose"},
			{Name: "-z", Description: "compress"},
			{Name: "--delete", Description: "delete extraneous"},
			{Name: "--progress", Description: "show progress"},
			{Name: "-e", Description: "remote shell command"},
			{Name: "--exclude", Description: "exclude pattern"},
			{Name: "--dry-run", Description: "simulation only"},
		},
	})
}
