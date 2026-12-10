package tests

import (
	"strings"
	"testing"

	_ "github.com/versenilvis/iris/commands"
	"github.com/versenilvis/iris/internal/scoring"
	"github.com/versenilvis/iris/root"
	"github.com/versenilvis/iris/spec"
)

func TestUserCases(t *testing.T) {
	defer scoring.CloseGlobalFrecencyStore()

	t.Run("1. docker rm $(docker images - -> -q top #1", func(t *testing.T) {
		res := root.MergeResults("docker rm $(docker images -", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions")
		}
		if !strings.HasSuffix(res[0].Cmd, "-q") {
			t.Errorf("expected -q top #1, got: %s", res[0].Cmd)
		}
	})

	t.Run("2. git add $(git diff - -> --name-only top #1", func(t *testing.T) {
		res := root.MergeResults("git add $(git diff -", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions")
		}
		if !strings.HasSuffix(res[0].Cmd, "--name-only") {
			t.Errorf("expected --name-only top #1, got: %s", res[0].Cmd)
		}
	})

	t.Run("3. vim $(grep - -> -l top #1", func(t *testing.T) {
		res := root.MergeResults("vim $(grep -", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions")
		}
		if !strings.HasSuffix(res[0].Cmd, "-l") {
			t.Errorf("expected -l top #1, got: %s", res[0].Cmd)
		}
	})

	t.Run("4. kill $(ps - -> -o top #1", func(t *testing.T) {
		res := root.MergeResults("kill $(ps -", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions")
		}
		if !strings.HasSuffix(res[0].Cmd, "-o") {
			t.Errorf("expected -o top #1, got: %s", res[0].Cmd)
		}
	})

	t.Run("5. ls - top-level -> -1 not top #1", func(t *testing.T) {
		res := root.MergeResults("ls -", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions")
		}
		if strings.HasSuffix(res[0].Cmd, "-1") {
			t.Errorf("expected -1 not to be boosted on top-level ls -, got: %s", res[0].Cmd)
		}
	})

	t.Run("6. docker stop $(docker ps - -> -q top #1", func(t *testing.T) {
		res := root.MergeResults("docker stop $(docker ps -", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions")
		}
		if !strings.HasSuffix(res[0].Cmd, "-q") {
			t.Errorf("expected -q top #1, got: %s", res[0].Cmd)
		}
	})

	t.Run("7. kubectl delete pod $(kubectl get pods - -> no boost", func(t *testing.T) {
		res := spec.Lookup("kubectl delete pod $(kubectl get pods -")
		// kubectl get pods has no -o tagged
		for _, r := range res {
			if strings.HasSuffix(r.Cmd, "-o") && r.Priority > 80 {
				t.Errorf("expected -o not boosted for kubectl, got priority %d", r.Priority)
			}
		}
	})

	t.Run("8. brew uninstall $(brew list - -> no boost", func(t *testing.T) {
		res := spec.Lookup("brew uninstall $(brew list -")
		for _, r := range res {
			if strings.HasSuffix(r.Cmd, "-1") && r.Priority > 80 {
				t.Errorf("expected -1 not boosted for brew list, got priority %d", r.Priority)
			}
		}
	})

	t.Run("9. kill $(pgrep - -> no boost", func(t *testing.T) {
		res := root.MergeResults("kill $(pgrep -", "spec")
		for _, r := range res {
			if r.Priority > 90 {
				t.Errorf("expected pgrep flags not to be boosted in subshell, got priority %d for %s", r.Priority, r.Cmd)
			}
		}
	})

	t.Run("10. sed -i -> suggests -i and -i.bak without crash", func(t *testing.T) {
		res := spec.Lookup("sed -i")
		foundI := false
		foundBak := false
		for _, r := range res {
			if strings.HasSuffix(r.Cmd, "sed -i") {
				foundI = true
			}
			if strings.HasSuffix(r.Cmd, "-i.bak") {
				foundBak = true
			}
		}
		if !foundI {
			t.Errorf("expected sed -i in suggestions, got: %v", res)
		}
		if !foundBak {
			t.Errorf("expected sed -i.bak in suggestions, got: %v", res)
		}
	})

	t.Run("11. grep --color= -> auto / always / never", func(t *testing.T) {
		res := spec.Lookup("grep --color=")
		if len(res) < 3 {
			t.Fatalf("expected at least 3 choices for grep --color=, got: %v", res)
		}
		choices := make(map[string]bool)
		for _, r := range res {
			choices[r.Cmd] = true
		}
		if !choices["grep --color=auto"] || !choices["grep --color=always"] || !choices["grep --color=never"] {
			t.Errorf("missing color choices in: %v", res)
		}
	})

	t.Run("12. ls --color= -> auto / always / never", func(t *testing.T) {
		res := spec.Lookup("ls --color=")
		if len(res) < 3 {
			t.Fatalf("expected at least 3 choices for ls --color=, got: %v", res)
		}
		choices := make(map[string]bool)
		for _, r := range res {
			choices[r.Cmd] = true
		}
		if !choices["ls --color=auto"] || !choices["ls --color=always"] || !choices["ls --color=never"] {
			t.Errorf("missing color choices in: %v", res)
		}
	})

	t.Run("13. echo \"$(lsof - -> flag lsof, -t top #1", func(t *testing.T) {
		res := root.MergeResults(`echo "$(lsof -`, "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions for echo \"$(lsof -")
		}
		if !strings.HasSuffix(res[0].Cmd, "-t") {
			t.Errorf("expected -t top #1 for echo \"$(lsof -, got: %s", res[0].Cmd)
		}
	})

	t.Run("14. for p in $(lsof - -> flag lsof, -t top #1", func(t *testing.T) {
		res := root.MergeResults("for p in $(lsof -", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions for for p in $(lsof -")
		}
		if !strings.HasSuffix(res[0].Cmd, "-t") {
			t.Errorf("expected -t top #1 for for p in $(lsof -, got: %s", res[0].Cmd)
		}
	})

	t.Run("15. sudo kill -9 $(lsof -t -i: -> list port, -t not suggested again", func(t *testing.T) {
		res := spec.Lookup("sudo kill -9 $(lsof -t -i:")
		if len(res) == 0 {
			t.Fatalf("expected port suggestions for sudo kill -9 $(lsof -t -i:")
		}
		for _, r := range res {
			if strings.HasSuffix(r.Cmd, "-t") {
				t.Errorf("-t should not be suggested again when already typed: %s", r.Cmd)
			}
		}
	})

	t.Run("15b. kill -9 $(lsof -t -i:8 -> suggests 8080 and dev ports, never empty", func(t *testing.T) {
		res := spec.Lookup("kill -9 $(lsof -t -i:8")
		if len(res) == 0 {
			t.Fatalf("expected port suggestions for kill -9 $(lsof -t -i:8, got none")
		}
		found8080 := false
		for _, r := range res {
			if strings.HasSuffix(r.Cmd, ":8080") {
				found8080 = true
				break
			}
		}
		if !found8080 {
			t.Errorf("expected :8080 among suggestions for -i:8, got: %v", res)
		}
	})

	t.Run("16. FOO=1 kill $(lsof - -> flag lsof, -t top #1", func(t *testing.T) {
		res := root.MergeResults("FOO=1 kill $(lsof -", "spec")
		if len(res) == 0 {
			t.Fatalf("expected suggestions for FOO=1 kill $(lsof -")
		}
		if !strings.HasSuffix(res[0].Cmd, "-t") {
			t.Errorf("expected -t top #1 for FOO=1 kill $(lsof -, got: %s", res[0].Cmd)
		}
	})

	t.Run("17. kill $(lsof -t -i:$(  -> suggest command name, not ports or lsof flags", func(t *testing.T) {
		res := spec.Lookup("kill $(lsof -t -i:$(")
		if len(res) == 0 {
			t.Fatalf("expected top level command suggestions")
		}
		for _, r := range res {
			inner := strings.TrimPrefix(r.Cmd, "kill $(lsof -t -i:$(")
			if strings.HasPrefix(inner, ":") || strings.HasPrefix(inner, "-") {
				t.Errorf("should not suggest ports or lsof flags inside new nested subshell: %s", r.Cmd)
			}
		}
	})
}
