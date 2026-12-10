package root

import (
	"strings"
	"testing"

	"github.com/versenilvis/iris/integration"
	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/spec"
	"github.com/versenilvis/iris/spec/alias"
)

func TestMergeResults(t *testing.T) {

	t.Run("Dedup exact match", func(t *testing.T) {
		// Mock history items that might conflict with specs
		res := MergeResults("git", "spec")
		seen := make(map[string]bool)
		for _, r := range res {
			if seen[r.Cmd] {
				t.Errorf("Duplicate suggestion found: %q", r.Cmd)
			}
			seen[r.Cmd] = true
		}
	})

	t.Run("Limit 100", func(t *testing.T) {
		res := MergeResults("a", "history")
		if len(res) > 100 {
			t.Errorf("Expected max 100 suggestions, got %d", len(res))
		}
	})

	t.Run("AI Suggestion Promotion", func(t *testing.T) {
		aiSugg := &spec.Suggestion{
			Cmd:        "git commit -m \"fix(auth): login bug\"",
			Desc:       "AI suggestion",
			Source:     "ai",
			Confidence: 85,
		}
		SetCurrentAISuggestion(aiSugg)
		defer SetCurrentAISuggestion(nil)

		res := MergeResults("git c", "history")
		if len(res) == 0 {
			t.Fatalf("Expected suggestions, got 0")
		}
		if res[0].Cmd != aiSugg.Cmd {
			t.Errorf("Expected AI suggestion at index 0, got %q (confidence %d)", res[0].Cmd, res[0].Confidence)
		}
		if res[0].Source != "ai" {
			t.Errorf("Expected promoted source 'ai', got %q", res[0].Source)
		}
	})

	t.Run("Prefix Matched Spec Boosted In History Mode", func(t *testing.T) {
		res := MergeResults("git stat", "history")
		if len(res) == 0 {
			t.Fatalf("expected suggestions for 'git stat', got 0")
		}
		if res[0].Cmd != "git status" {
			t.Errorf("expected 'git status' spec prefix match at top, got %q", res[0].Cmd)
		}
	})

	t.Run("Low Coverage Spec Not Boosted Above History", func(t *testing.T) {
		integration.RecordSessionCommand("git commit -m initial")
		integration.RecordSessionCommand("git push origin main")
		res := MergeResults("git", "history")
		if len(res) == 0 {
			t.Fatalf("expected suggestions for 'git', got 0")
		}
		// history commands should be at the top when query has low coverage
		if strings.HasPrefix(res[0].Cmd, "git-") {
			t.Errorf("low-coverage system binary %q should not be boosted above history", res[0].Cmd)
		}
		if res[0].Source != "session" && res[0].Source != "history" && res[0].Source != "atuin" {
			t.Errorf("expected history command at top, got %q (source %s)", res[0].Cmd, res[0].Source)
		}
	})

	t.Run("History Mode Excludes Specs When SpecInHistory Disabled", func(t *testing.T) {
		origCfg := config.Get()
		t.Cleanup(func() { config.Init(origCfg) })
		cfgCopy := *origCfg
		cfgCopy.Core.SpecInHistory = false
		config.Init(&cfgCopy)

		integration.RecordSessionCommand("docker compose up -d --build")
		for _, query := range []string{"docker", "docker p", "git stat"} {
			res := MergeResults(query, "history")
			for _, r := range res {
				if r.Source == "spec" || r.Source == "" {
					t.Errorf("query %q: unexpected spec suggestion %q when spec-in-history is false", query, r.Cmd)
				}
			}
		}
	})

	t.Run("AI Suggestion Overrides Existing History Metadata", func(t *testing.T) {
		deduped := []spec.Suggestion{
			{
				Cmd:        "git checkout main",
				Desc:       "history",
				Icon:       "history",
				Source:     "history",
				Confidence: 70,
			},
		}
		seen := map[string]bool{"git checkout main": true}
		aiSugg := &spec.Suggestion{
			Cmd:        "git checkout main",
			Desc:       "ai suggestion",
			Icon:       "ai",
			Source:     "ai",
			Confidence: 85,
		}
		SetCurrentAISuggestion(aiSugg)
		defer SetCurrentAISuggestion(nil)

		injectAISuggestion(&deduped, seen, "git ch")
		if len(deduped) != 1 {
			t.Fatalf("expected 1 suggestion, got %d", len(deduped))
		}
		if deduped[0].Desc != "ai suggestion" || deduped[0].Icon != "ai" || deduped[0].Source != "ai" {
			t.Errorf("expected AI metadata to replace history metadata, got %+v", deduped[0])
		}
	})

	t.Run("Tool Alias Preserved When Matching Query", func(t *testing.T) {
		alias.Register(&mockGitProvider{})
		defer alias.Reset()
		res := MergeResults("git co", "default")
		foundCo := false
		for _, r := range res {
			if r.Cmd == "git co" {
				foundCo = true
				break
			}
		}
		if !foundCo {
			t.Errorf("expected 'git co' alias suggestion in results for query 'git co', got %v", res)
		}
	})

	t.Run("Shell Alias Preserved When Matching Query", func(t *testing.T) {
		spec.ResetLiveAliases()
		defer spec.ResetLiveAliases()
		spec.SetLiveAliases(map[string]string{
			"gc":  "git commit -v",
			"gc!": "git commit -v --amend",
			"gca": "git commit -v -a",
		})
		res := MergeResults("gc", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions for 'gc', got 0")
		}
		if res[0].Cmd != "gc" {
			t.Errorf("expected top suggestion to be 'gc', got %q", res[0].Cmd)
		}
	})
}

func TestPrevRecordedCommandState(t *testing.T) {
	origRegistry := spec.Registry
	t.Cleanup(func() {
		spec.Registry = origRegistry
	})

	spec.ResetRegistry()
	spec.Register(&spec.Spec{
		Name: "git",
		Subcommands: []spec.Subcommand{
			{Name: "checkout"},
		},
	})

	setPrevRecordedInfo("git checkout feature-abc", "/repo/dir", 1)
	skel, cwd := getPrevRecordedInfo()
	if skel != "git checkout" || cwd != "/repo/dir" {
		t.Errorf("expected skel='git checkout' and cwd='/repo/dir', got skel=%q, cwd=%q", skel, cwd)
	}
	if gotSkel := getPrevSkeleton(); gotSkel != "git checkout" {
		t.Errorf("expected getPrevSkeleton()='git checkout', got %q", gotSkel)
	}
	if cmd, cDir, code := getPrevRecordedCommandAndExitCode(); cmd != "git checkout feature-abc" || cDir != "/repo/dir" || code != 1 {
		t.Errorf("expected cmd='git checkout feature-abc', cwd='/repo/dir', code=1, got cmd=%q, cwd=%q, code=%d", cmd, cDir, code)
	}

	setPrevRecordedInfo("", "", 0)
	if gotSkel := getPrevSkeleton(); gotSkel != "" {
		t.Errorf("expected empty getPrevSkeleton() after reset, got %q", gotSkel)
	}
	if _, _, code := getPrevRecordedCommandAndExitCode(); code != 0 {
		t.Errorf("expected exit code 0 after reset, got %d", code)
	}
}

func TestMergeResults_AIFixPromotionOnEmptyQuery(t *testing.T) {
	aiSugg := &spec.Suggestion{
		Cmd:        "docker ps",
		Desc:       "ai fix",
		Icon:       "ai",
		Source:     "ai",
		Confidence: 85,
	}
	SetCurrentAISuggestion(aiSugg)
	defer SetCurrentAISuggestion(nil)

	resHist := MergeResults("", "history")
	if len(resHist) == 0 {
		t.Fatalf("expected suggestions, got 0")
	}
	if resHist[0].Cmd != "docker ps" || resHist[0].Source != "ai" {
		t.Errorf("expected top suggestion 'docker ps' with source 'ai' in history mode, got %+v", resHist[0])
	}

	resSpec := MergeResults("", "spec")
	if len(resSpec) == 0 {
		t.Fatalf("expected suggestions, got 0")
	}
	if resSpec[0].Cmd != "docker ps" || resSpec[0].Source != "ai" {
		t.Errorf("expected top suggestion 'docker ps' with source 'ai' in spec mode, got %+v", resSpec[0])
	}
}

func TestMergeResults_AIFixFilteredOnUnrelatedQuery(t *testing.T) {
	aiSugg := &spec.Suggestion{
		Cmd:        "hyprctl monitors",
		Desc:       "ai fix",
		Icon:       "ai",
		Source:     "ai",
		Confidence: 100,
	}
	SetCurrentAISuggestion(aiSugg)
	defer SetCurrentAISuggestion(nil)

	res := MergeResults("l", "history")
	for _, r := range res {
		if r.Cmd == "hyprctl monitors" {
			t.Errorf("unrelated query 'l' should not receive 'hyprctl monitors' ai suggestion")
		}
	}
}

func TestMergeResults_AIFixIncludedForMatchingRoot(t *testing.T) {
	aiSugg := &spec.Suggestion{
		Cmd:        "git push origin main",
		Desc:       "ai fix",
		Icon:       "ai",
		Source:     "ai",
		Confidence: 100,
	}
	SetCurrentAISuggestion(aiSugg)
	defer SetCurrentAISuggestion(nil)

	res := MergeResults("git psh", "history")
	if len(res) == 0 {
		t.Fatalf("expected suggestions, got 0")
	}
	if res[0].Cmd != "git push origin main" || res[0].Source != "ai" {
		t.Errorf("expected 'git push origin main' as top suggestion, got %+v", res[0])
	}
}
