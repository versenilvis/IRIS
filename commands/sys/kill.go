package sys

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/versenilvis/iris/spec"
)

func processPIDGenerator(tokens []string, prefix string, partial string) []spec.Suggestion {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	// query running processes for pid completion
	cmd := exec.CommandContext(ctx, "ps", "-e", "-o", "pid=,comm=")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	var results []spec.Suggestion
	lines := strings.Split(string(out), "\n")
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			pid := fields[0]
			comm := fields[1]
			results = append(results, spec.Suggestion{
				Cmd:      pid,
				Desc:     comm,
				Icon:     "kill",
				Priority: 60,
			})
		}
	}
	return results
}

func init() {
	spec.Register(&spec.Spec{
		Name:        "kill",
		Description: "send signal to processes",
		Generator:   processPIDGenerator,
		Options: []spec.Option{
			{Name: "-9", Description: "SIGKILL (force kill)"},
			{Name: "-15", Description: "SIGTERM (graceful terminate)"},
			{Name: "-HUP", Description: "SIGHUP (hangup / reload)"},
			{Name: "-INT", Description: "SIGINT (interrupt)"},
			{Name: "-s", Description: "signal name or number", TakesArg: true, Choices: []string{"KILL", "TERM", "HUP", "INT", "QUIT", "STOP", "CONT"}},
			{Name: "-l", Description: "list signal names"},
		},
	})
}
