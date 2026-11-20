package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versenilvis/iris/internal/scoring"
	"github.com/versenilvis/iris/root"
	"github.com/versenilvis/iris/spec"
	_ "github.com/versenilvis/iris/commands"
)

func TestIntegration_ZoxideMultiWord(t *testing.T) {
	// Create mock directory with spaces
	tmp := t.TempDir()
	targetDir := filepath.Join(tmp, "My Awesome Project")
	_ = os.MkdirAll(targetDir, 0755)

	// Mock shell environment
	oldWd, _ := os.Getwd()
	_ = os.Chdir(tmp)
	defer func() { _ = os.Chdir(oldWd) }()

	// Mock zoxide binary
	mockBinDir := t.TempDir()
	mockZoxide := filepath.Join(mockBinDir, "zoxide")
	// Create mock zoxide binary
	script := "#!/bin/sh\necho \"" + targetDir + "\""
	_ = os.WriteFile(mockZoxide, []byte(script), 0755)
	t.Setenv("PATH", mockBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	t.Run("z matches multi-word folder without quotes", func(t *testing.T) {
		// Simulating user typing "z My Awe"
		input := "z My Awe"
		results := spec.Lookup(input)
		
		found := false
		for _, r := range results {
			// Expected result should be "z My Awesome Project/"
			if strings.Contains(r.Cmd, "My Awesome Project") {
				found = true
				// Check for word duplication bug: "z My My Awesome..."
				if strings.Contains(r.Cmd, "My My") {
					t.Errorf("Word duplication detected in suggestion: %s", r.Cmd)
				}
			}
		}
		if !found {
			t.Errorf("Could not find 'My Awesome Project' in suggestions for %q", input)
		}
	})
}

// TestNoDuplicateSpecNames guards the whole registry. Specs register from
// init() across many packages, so a name defined twice is resolved by package
// init order and nothing reports it. `find` was defined in two packages, and
// the definition that lost happened to be the one carrying the file generator.
func TestIntegration_SubshellLsofFlow(t *testing.T) {
	defer scoring.CloseGlobalFrecencyStore()

	t.Run("step 1: kill -9 $(lsof -", func(t *testing.T) {
		res := root.MergeResults("kill -9 $(lsof -", "spec")
		t.Logf("res count: %d", len(res))
		for i := 0; i < len(res) && i < 5; i++ {
			t.Logf("res[%d]: Cmd=%q Priority=%d", i, res[i].Cmd, res[i].Priority)
		}
		if len(res) == 0 {
			t.Fatalf("expected results for kill -9 $(lsof -")
		}
		if !strings.HasSuffix(res[0].Cmd, "-t") {
			t.Errorf("expected -t on top for subshell, got: %s", res[0].Cmd)
		}
	})

	t.Run("step 3: kill -9 $(lsof -t -i ", func(t *testing.T) {
		res := root.MergeResults("kill -9 $(lsof -t -i ", "spec")
		t.Logf("res count: %d", len(res))
		for i := 0; i < len(res) && i < 5; i++ {
			t.Logf("res[%d]: Cmd=%q Priority=%d Desc=%q", i, res[i].Cmd, res[i].Priority, res[i].Desc)
		}
	})

	t.Run("step 4: lsof -i", func(t *testing.T) {
		res := root.MergeResults("lsof -i", "spec")
		t.Logf("res count: %d", len(res))
		for i := 0; i < len(res) && i < 5; i++ {
			t.Logf("res[%d]: Cmd=%q Priority=%d Desc=%q", i, res[i].Cmd, res[i].Priority, res[i].Desc)
		}
	})

	t.Run("step 5: lsof -i:", func(t *testing.T) {
		res := root.MergeResults("lsof -i:", "spec")
		if len(res) == 0 {
			t.Fatalf("expected real listening ports for lsof -i:")
		}
		for i := 0; i < len(res) && i < 5; i++ {
			t.Logf("res[%d]: Cmd=%q Priority=%d Desc=%q", i, res[i].Cmd, res[i].Priority, res[i].Desc)
		}
	})

	t.Run("step 6: filter live port with prefix", func(t *testing.T) {
		ports := root.MergeResults("lsof -i:", "spec")
		if len(ports) == 0 {
			t.Skip("no live listening ports to test filter")
		}
		targetCmd := ports[0].Cmd
		idx := strings.Index(targetCmd, "-i:")
		if idx == -1 {
			t.Skip("unexpected format")
		}
		portPart := targetCmd[idx+3:]
		prefixQuery := "kill -9 $(lsof -t -i:" + portPart[:1]
		res := root.MergeResults(prefixQuery, "spec")
		if len(res) == 0 {
			t.Fatalf("expected results filtering by live port prefix %q", prefixQuery)
		}
	})
}

// TestNoDuplicateSpecNames guards the whole registry. Specs register from
// init() across many packages, so a name defined twice is resolved by package
// init order and nothing reports it. `find` was defined in two packages, and
// the definition that lost happened to be the one carrying the file generator.
func TestNoDuplicateSpecNames(t *testing.T) {
	if dups := spec.DuplicateNames(); len(dups) > 0 {
		t.Errorf("spec names registered more than once: %v\n"+
			"which definition survives depends on package init order; merge them into one", dups)
	}
}
