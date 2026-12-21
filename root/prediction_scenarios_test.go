package root

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/versenilvis/iris/internal/scoring"
	"github.com/versenilvis/iris/internal/workspace"
)

type predictionFixture struct {
	store *scoring.FrecencyStore
	clock int64
}

func newPredictionFixture(t *testing.T) *predictionFixture {
	t.Helper()
	store, err := scoring.NewFrecencyStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &predictionFixture{store: store}
}

func (f *predictionFixture) run(t *testing.T, scope scoring.Execution, cmd string, code int) {
	t.Helper()
	f.clock += 10
	id, err := f.store.StartExecution(t.Context(), scoring.HistoryEntry{Cmd: cmd, RanAtNS: f.clock}, scope)
	if err != nil {
		t.Fatal(err)
	}
	if code >= 0 {
		if err = f.store.FinishExecution(t.Context(), id, time.Nanosecond, code); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *predictionFixture) expect(t *testing.T, scope scoring.Execution, prefix, want string) {
	t.Helper()
	var cache scoring.PredictionHistory
	steps, err := cache.Refresh(t.Context(), f.store, scope)
	if err != nil {
		t.Fatal(err)
	}
	snap := predictionSnapshot{cwd: scope.CWD, steps: steps, navigation: cache.NavigationCounts()}
	if got := snap.choose(prefix, "zsh"); got != want {
		t.Fatalf("after prefix %q got %q, want %q (steps %v)", prefix, got, want, steps)
	}
}

func TestPredictionWorkflows(t *testing.T) {
	for _, flow := range []struct{ task, success, failure string }{
		{"go test", "git commit", "go test -v"},
		{"git pull", "git status", "git rebase --abort"},
		{"docker compose up -d", "docker compose ps", "docker compose logs"},
		{"cargo check", "cargo run", "cargo fix"},
		{"pytest", "git push", "pytest -x"},
		{"kubectl apply -k staging", "kubectl get pods", "kubectl describe pod api"},
		{"terraform plan", "terraform apply", "terraform validate"},
		{"ssh lab", "rsync -av src lab:dst", "ping lab"},
		{"curl localhost:3000", "curl localhost:3000/health", "lsof -i :3000"},
		{"git push", "gh pr create", "git pull --rebase"},
		{"systemctl --user restart api", "systemctl --user status api", "journalctl --user -u api"},
		{"dotnet build", "dotnet test", "dotnet restore"},
	} {
		t.Run(flow.task, func(t *testing.T) {
			f := newPredictionFixture(t)
			scope := scoring.Execution{CWD: t.TempDir(), Project: "repo", Pane: "left"}
			for i, code := range []int{0, 0, 1, 2} {
				scope.Session = "train" + strconv.Itoa(i)
				f.run(t, scope, flow.task, code)
				next := flow.success
				if code != 0 {
					next = flow.failure
				}
				f.run(t, scope, next, 0)
			}
			for _, tc := range []struct {
				name         string
				code         int
				prefix, want string
			}{
				{"success", 0, "", flow.success},
				{"failure", 1, "", flow.failure},
				{"different-error", 127, "", flow.failure},
				{"interrupt", 130, "", ""},
				{"suspended", 128 + int(syscall.SIGTSTP), "", ""},
				{"pending", -1, "", ""},
				{"prefix", 0, flow.success[:2], flow.success},
				{"unrelated", 0, "xyz", ""},
				{"already-complete", 0, flow.success, ""},
				{"shared-pane", 1, "", flow.failure},
				{"other-window", 1, "", flow.task},
				{"busy-pane", 0, "", flow.success},
			} {
				t.Run(tc.name, func(t *testing.T) {
					current := scope
					current.Session = tc.name
					f.run(t, current, flow.task, tc.code)
					switch tc.name {
					case "shared-pane":
						current.Pane = "right"
					case "other-window":
						current.Session = "fresh"
					case "busy-pane":
						other := current
						other.Pane = "right"
						f.run(t, other, "watch uptime", -1)
					}
					f.expect(t, current, tc.prefix, tc.want)
				})
			}
		})
	}
}

func TestPredictionAfterJump(t *testing.T) {
	for _, pair := range []struct{ jump, launch string }{
		{"z am", "pi"}, {"cd work", "nvim ."}, {"pushd src", "git status"}, {"zi", "lazygit"},
		{"cd ..", "ls -la"}, {"j logs", "tail -f app.log"}, {"popd", "tmux attach"}, {"work", "echo $PROJECT"},
	} {
		t.Run(pair.jump, func(t *testing.T) {
			f := newPredictionFixture(t)
			for _, tc := range []struct {
				name  string
				codes []int
				want  string
			}{
				{"cold", nil, ""},
				{"once", []int{0}, ""},
				{"repeated", []int{0, 0}, pair.launch},
				{"interactive", []int{-1, -1}, pair.launch},
				{"resume", []int{128 + int(syscall.SIGTSTP), -1}, pair.launch},
				{"interrupt", []int{130, 0}, ""},
				{"failed-app", []int{1, 2}, pair.launch},
				{"failed-jump", []int{0, 0}, ""},
				{"different-destination", []int{0, 0}, ""},
				{"same-project", []int{0, 0}, pair.launch},
			} {
				t.Run(tc.name, func(t *testing.T) {
					target := scoring.Execution{CWD: t.TempDir(), Project: tc.name, Pane: "left"}
					origin := target
					origin.CWD = filepath.Dir(target.CWD)
					if tc.name != "same-project" {
						origin.Project = "home"
					}
					jumpCode := 0
					if tc.name == "failed-jump" {
						jumpCode = 1
					}
					for i, code := range tc.codes {
						origin.Session = tc.name + strconv.Itoa(i)
						f.run(t, origin, pair.jump, jumpCode)
						run := target
						run.Session = origin.Session
						if tc.name == "different-destination" {
							run.CWD += "/other"
						}
						f.run(t, run, pair.launch, code)
					}
					origin.Session = tc.name + "-now"
					f.run(t, origin, pair.jump, 0)
					target.Session = origin.Session
					f.expect(t, target, "", tc.want)
				})
			}
		})
	}
}

func TestPredictionHistoryFallback(t *testing.T) {
	for _, pair := range []struct{ prefix, local, other string }{
		{"git ", "git status", "git switch main"},
		{"docker ", "docker compose up", "docker ps"},
		{"go ", "go build", "go fmt"},
		{"rg ", "rg 'two words'", "rg TODO"},
		{"echo ", "echo $HOME", "echo 'chào bạn'"},
		{"kubectl ", "kubectl get pods", "kubectl get svc"},
		{"ssh ", "ssh dev", "ssh prod"},
		{"ls ", "ls -la", "ls -hal"},
		{"cargo ", "cargo fmt", "cargo clippy"},
		{"curl ", "curl localhost:8080", "curl localhost:3000"},
		{"tmux ", "tmux list-panes", "tmux list-windows"},
		{"env ", "env MODE=dev app", "env MODE=test app"},
	} {
		t.Run(pair.local, func(t *testing.T) {
			f := newPredictionFixture(t)
			repo := t.TempDir()
			for _, dir := range []string{".git", "web", "api"} {
				if err := os.Mkdir(filepath.Join(repo, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			web, api := filepath.Join(repo, "web"), filepath.Join(repo, "api")
			foreign := t.TempDir()
			for _, row := range []struct {
				cwd, cmd string
				n        int
			}{
				{web, pair.local, 3}, {api, pair.other, 2}, {t.TempDir(), pair.other, 4}, {t.TempDir(), pair.other, 1},
			} {
				for range row.n {
					if err := f.store.Record(t.Context(), row.cmd, row.cwd, 0); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, tc := range []struct{ name, cwd, prefix, want string }{
				{"local", web, "", pair.local},
				{"project-root", repo, "", pair.local},
				{"sibling-prefix", api, pair.prefix, pair.other},
				{"explicit-alternative", web, pair.other[:len(pair.other)-1], pair.other},
				{"case-fold", web, strings.ToUpper(pair.prefix), pair.local},
				{"complete", web, pair.local, ""},
				{"unrelated", web, "unrelated", ""},
				{"foreign-empty", foreign, "", ""},
				{"three-scopes", foreign, pair.prefix, pair.other},
				{"one-scope", foreign, pair.local[:len(pair.local)-1], ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					pid := workspace.ProjectID(workspace.DetectRoot(tc.cwd))
					snap := predictionSnapshot{cwd: tc.cwd, history: f.store.QueryHistoryCandidates(t.Context(), "", tc.cwd, pid)}
					if got := snap.choose(tc.prefix, "zsh"); got != tc.want {
						t.Fatalf("prefix %q: got %q, want %q", tc.prefix, got, tc.want)
					}
				})
			}
		})
	}
}

// The held-out command follows the local or most recent habit. A user can
// choose either, so report ambiguous cases separately from hard regressions.
func TestPredictionCompetingHabits(t *testing.T) {
	for _, kind := range []string{"sequence", "startup", "frequency", "changed-habit"} {
		t.Run(kind, func(t *testing.T) {
			f := newPredictionFixture(t)
			var hits, misses, silent int
			for _, local := range []int{2, 3, 5, 8} {
				for _, rival := range []int{1, 2, 3, 4, 6, 10} {
					repo := t.TempDir()
					for _, dir := range []string{".git", "web", "api"} {
						if err := os.Mkdir(filepath.Join(repo, dir), 0700); err != nil {
							t.Fatal(err)
						}
					}
					scope := scoring.Execution{CWD: filepath.Join(repo, "web"), Project: workspace.ProjectID(repo), Session: "current", Pane: "left"}
					for i := range rival + local {
						run := scope
						run.Session = repo + strconv.Itoa(i)
						cmd := "git status"
						if i < rival {
							cmd = "git pull"
							if kind != "changed-habit" {
								run.CWD = filepath.Join(repo, "api")
							}
						}
						if kind == "frequency" {
							if err := f.store.Record(t.Context(), cmd, run.CWD, 0); err != nil {
								t.Fatal(err)
							}
							continue
						}
						if kind == "sequence" {
							f.run(t, run, "git fetch", 0)
						}
						f.run(t, run, cmd, 0)
					}
					if kind == "sequence" {
						f.run(t, scope, "git fetch", 0)
					}
					var h scoring.PredictionHistory
					steps, err := h.Refresh(t.Context(), f.store, scope)
					if err != nil {
						t.Fatal(err)
					}
					snap := predictionSnapshot{cwd: scope.CWD, steps: steps, history: f.store.QueryHistoryCandidates(t.Context(), "", scope.CWD, scope.Project)}
					got := snap.choose("", "zsh")
					if local > rival && got != "git status" {
						t.Errorf("clear local lead %d over %d: got %q", local, rival, got)
					}
					switch got {
					case "git status":
						hits++
					case "git pull":
						misses++
					case "":
						silent++
					default:
						t.Fatalf("unexpected command %q", got)
					}
				}
			}
			t.Logf("matched local/recent habit %d, chose rival %d, silent %d", hits, misses, silent)
		})
	}
}
