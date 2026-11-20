package sys

import (
	"github.com/versenilvis/iris/spec"
)

func init() {
	spec.Register(&spec.Spec{
		Name:        "ssh",
		Description: "OpenSSH remote login client",
		Options: []spec.Option{
			{Name: "-p", Description: "port to connect to on the remote host", TakesArg: true},
			{Name: "-i", Description: "identity file for public key authentication", TakesArg: true, Generator: spec.FileGenerator(".pem", ".key", ".pub", "")},
			{Name: "-l", Description: "login name on the remote machine", TakesArg: true},
			{Name: "-v", Description: "verbose mode"},
			{Name: "-vv", Description: "more verbose mode"},
			{Name: "-vvv", Description: "maximum verbose mode"},
			{Name: "-N", Description: "do not execute a remote command"},
			{Name: "-f", Description: "requests ssh to go to background just before command execution"},
			{Name: "-L", Description: "local port forwarding", TakesArg: true},
			{Name: "-R", Description: "remote port forwarding", TakesArg: true},
			{Name: "-D", Description: "dynamic application-level port forwarding", TakesArg: true},
			{Name: "-o", Description: "give options in configuration file format", TakesArg: true},
			{Name: "-F", Description: "alternative per-user configuration file", TakesArg: true, Generator: spec.FileGenerator()},
			{Name: "-C", Description: "requests compression of all data"},
			{Name: "-X", Description: "enables X11 forwarding"},
			{Name: "-Y", Description: "enables trusted X11 forwarding"},
			{Name: "-t", Description: "force pseudo-terminal allocation"},
			{Name: "-T", Description: "disable pseudo-terminal allocation"},
		},
	})
}
