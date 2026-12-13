package tests

import (
	"os"
	"path/filepath"
	"testing"

	_ "github.com/versenilvis/iris/commands/runner"
	"github.com/versenilvis/iris/spec"
)

// Verify that the just command generator parses recipes and returns nil on read errors
func TestJustGenerator(t *testing.T) {
	tmp := t.TempDir()
	content := []byte("# build project\nbuild:\n\techo build\n")
	_ = os.WriteFile(filepath.Join(tmp, "justfile"), content, 0644)

	oldWd, _ := os.Getwd()
	_ = os.Chdir(tmp)
	defer func() { _ = os.Chdir(oldWd) }()

	s := spec.Registry["just"]
	if s == nil || s.Generator == nil {
		t.Fatalf("expected just spec with generator to be registered in Registry")
	}

	res := s.Generator([]string{"just", ""}, "just ", "")
	if len(res) != 1 || res[0].Cmd != "build" || res[0].Desc != "build project" {
		t.Fatalf("expected recipe build with comment, got %v", res)
	}

	// Verify missing file returns nil
	_ = os.Remove(filepath.Join(tmp, "justfile"))
	resMissing := s.Generator([]string{"just", ""}, "just ", "")
	if resMissing != nil {
		t.Fatalf("expected nil when justfile cannot be read, got %v", resMissing)
	}
}

func TestJustGeneratorImportsParamsAliasesAndCycles(t *testing.T) {
	tmp := t.TempDir()
	subDir := filepath.Join(tmp, "justfiles")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}

	rootJust := `set dotenv-load

import 'justfiles/build.just'
import? "justfiles/missing.just"
import 'justfiles/test.just'
`
	buildJust := `# build binary
[group('build')]
build:
	@go build -o iris ./cmd/iris

# release with version
build-release version:
	@echo {{version}}

# debug with default
@debug-update version="v1.99.0":
	#!/bin/sh
	echo "http://localhost:19999"
	foo:

[private]
secret:
	@echo hidden

_internal:
	@echo hidden
`
	testJust := `import '../justfile'

lint-toolchain := env('IRIS_LINT_TOOLCHAIN', 'go1.26.5')

# run analyzer
alias ana := analyze
[group('test')]
analyze:
	@go run scripts/test_analyzer.go
`

	if err := os.WriteFile(filepath.Join(tmp, "justfile"), []byte(rootJust), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "build.just"), []byte(buildJust), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "test.just"), []byte(testJust), 0644); err != nil {
		t.Fatal(err)
	}

	oldWd, _ := os.Getwd()
	_ = os.Chdir(tmp)
	defer func() { _ = os.Chdir(oldWd) }()

	s := spec.Registry["just"]
	res := s.Generator([]string{"just", ""}, "just ", "")

	got := make(map[string]string, len(res))
	for _, r := range res {
		got[r.Cmd] = r.Desc
	}

	expected := map[string]string{
		"build":         "build binary",
		"build-release": "release with version",
		"debug-update":  "debug with default",
		"ana":           "run analyzer",
		"analyze":       "just recipe",
	}

	for cmd, wantDesc := range expected {
		desc, ok := got[cmd]
		if !ok {
			t.Errorf("missing expected recipe %q in %v", cmd, res)
			continue
		}
		if desc != wantDesc {
			t.Errorf("recipe %q desc = %q, want %q", cmd, desc, wantDesc)
		}
	}

	for _, forbidden := range []string{"lint-toolchain", "secret", "_internal", "foo", "http"} {
		if _, ok := got[forbidden]; ok {
			t.Errorf("unexpected item %q parsed as recipe", forbidden)
		}
	}
}
