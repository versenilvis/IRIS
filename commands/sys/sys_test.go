package sys

import (
	"testing"

	_ "github.com/versenilvis/iris/commands/ops"
	"github.com/versenilvis/iris/spec"
)

func TestSysSpecsRegistered(t *testing.T) {
	for _, name := range []string{"curl", "ssh", "kill"} {
		s, ok := spec.Registry[name]
		if !ok || s == nil {
			t.Fatalf("spec for %q was not registered in spec.Registry", name)
		}
	}

	curlSpec := spec.Registry["curl"]
	var foundMethod, foundOutput bool
	for _, opt := range curlSpec.Options {
		if opt.Name == "-X" {
			foundMethod = true
			if !opt.TakesArg || len(opt.Choices) == 0 {
				t.Errorf("curl -X should have TakesArg=true and non-empty Choices, got %+v", opt)
			}
		}
		if opt.Name == "-o" {
			foundOutput = true
			if !opt.TakesArg || opt.Generator == nil {
				t.Errorf("curl -o should have TakesArg=true and FileGenerator, got %+v", opt)
			}
		}
	}
	if !foundMethod || !foundOutput {
		t.Errorf("expected curl to have -X and -o options")
	}

	sshSpec := spec.Registry["ssh"]
	var foundPort bool
	for _, opt := range sshSpec.Options {
		if opt.Name == "-p" && opt.TakesArg {
			foundPort = true
			break
		}
	}
	if !foundPort {
		t.Errorf("expected ssh to have -p option with TakesArg=true")
	}

	killSpec := spec.Registry["kill"]
	if killSpec.Generator == nil {
		t.Errorf("expected kill spec to have processPIDGenerator")
	}
	results := killSpec.Generator([]string{"kill"}, "kill", "")
	if len(results) == 0 {
		// running environment might have processes
		t.Logf("kill generator returned 0 results in sandbox")
	}
}
