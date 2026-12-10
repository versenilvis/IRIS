package spec

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/spec/alias"
)

func TestLookup(t *testing.T) {
	// Setup Registry
	Registry = make(map[string]*Spec)
	Register(&Spec{
		Name: "git",
		Subcommands: []Subcommand{
			{Name: "commit", Options: []Option{{Name: "--message"}}, MaxArgs: 1},
			{Name: "remote", Subcommands: []Subcommand{{Name: "add"}}},
		},
		Options: []Option{{Name: "--verbose"}},
	})

	// Setup Aliases
	ShellAliases = map[string]string{
		"gca": "git commit -a",
		"ta":  "tmux a -t",
	}

	tests := []struct {
		name        string
		input       string
		minResults  int
		mustContain string
	}{
		{"Top-level", "gi", 1, "git"},
		{"Subcommand", "git ", 1, "git commit"},
		{"Alias expansion", "gca", 1, "git commit -a"},
		{"Alias with space", "ta", 1, "tmux a -t"},
		{"Deep subcommand", "git remote ", 1, "git remote add"},
		{"Option dedup", "git --verbose -", 0, ""},
		{"Flag with value ignore", "git --output=json ", 2, "git --output=json commit"},
		{"Unknown root command", "unknowncmd ", 0, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := Lookup(tt.input)
			if len(results) < tt.minResults {
				t.Errorf("Lookup(%q) got %d results; want at least %d", tt.input, len(results), tt.minResults)
			}
			if tt.mustContain != "" {
				found := false
				for _, r := range results {
					if strings.Contains(r.Cmd, tt.mustContain) || strings.Contains(r.Desc, tt.mustContain) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("Lookup(%q) results did not contain %q", tt.input, tt.mustContain)
				}
			}
		})
	}
}

func TestLookup_NoFlagGateAndPriority(t *testing.T) {
	Registry["demo"] = &Spec{
		Name: "demo",
		Subcommands: []Subcommand{
			{Name: "sub1", Priority: 85},
		},
		Options: []Option{
			{Name: "--verbose", Priority: 70},
		},
	}

	results := Lookup("demo ")
	foundSub, foundOpt := false, false
	for _, r := range results {
		if strings.Contains(r.Cmd, "sub1") {
			foundSub = true
			if r.Priority != 85 {
				t.Errorf("expected subcommand Priority 85, got %d", r.Priority)
			}
		}
		if strings.Contains(r.Cmd, "--verbose") {
			foundOpt = true
			if r.Priority != 70 {
				t.Errorf("expected option Priority 70, got %d", r.Priority)
			}
		}
	}
	if !foundSub {
		t.Error("expected sub1 in lookup results")
	}
	if !foundOpt {
		t.Error("expected --verbose in lookup results even without typed dash")
	}

	partialResults := Lookup("demo ver")
	foundPartialOpt := false
	for _, r := range partialResults {
		if strings.Contains(r.Cmd, "--verbose") {
			foundPartialOpt = true
			break
		}
	}
	if !foundPartialOpt {
		t.Error("expected --verbose when partial query is 'ver' (trimmed dash match)")
	}
}

func TestLookupConcurrent(t *testing.T) {
	Registry = make(map[string]*Spec)
	Register(&Spec{
		Name: "git",
		Subcommands: []Subcommand{
			{Name: "commit", Options: []Option{{Name: "--message"}}, MaxArgs: 1},
		},
	})

	ShellAliases = map[string]string{
		"gca": "git commit -a",
	}

	var wg sync.WaitGroup
	const goroutines = 10
	const iterations = 50

	for range goroutines {
		wg.Go(func() {
			for range iterations {
				_ = Lookup("gca")
				_ = Lookup("git ")
			}
		})
	}
	wg.Wait()
}

func TestLookup_AliasFileGenerator(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name:      "nvim",
		Generator: FileGenerator(),
	})
	// alias "nv" -> "nvim", single token with trailing space
	ShellAliases = map[string]string{"nv": "nvim"}

	results := Lookup("nv ")
	if len(results) == 0 {
		t.Errorf("expected file suggestions for alias 'nv ' -> 'nvim', got none")
	}
	for _, r := range results {
		if !strings.HasPrefix(r.Cmd, "nvim ") {
			t.Errorf("expected suggestion to start with 'nvim ', got %q", r.Cmd)
		}
	}
}

func TestLookup_AliasExpansionFollowsConfig(t *testing.T) {
	ResetRegistry()
	ShellAliases = map[string]string{"cat": "/opt/homebrew/bin/bat"}
	t.Cleanup(func() {
		ShellAliases = map[string]string{}
		config.Init(config.DefaultConfig())
	})

	cfg := config.DefaultConfig()
	cfg.Core.ExpandAlias = false
	config.Init(cfg)

	results := Lookup("cat ")
	if len(results) == 0 {
		t.Fatal("expected file suggestions for 'cat '")
	}
	for _, r := range results {
		if !strings.HasPrefix(r.Cmd, "cat ") {
			t.Fatalf("expected suggestion to keep the typed alias 'cat', got %q", r.Cmd)
		}
	}
}

func TestLookup_AliasExpansionDoesNotRepeat(t *testing.T) {
	originalRegistry, originalConfig := Registry, config.Get()
	t.Cleanup(func() {
		Registry = originalRegistry
		config.Init(originalConfig)
		ResetLiveAliases()
	})
	config.Init(config.DefaultConfig())
	ResetRegistry()
	SetLiveAliases(map[string]string{"ls": "ls --color=auto"})
	Register(&Spec{
		Name:    "ls",
		Options: []Option{{Name: "--help"}},
	})

	results := Lookup("ls --color=auto ")
	if len(results) != 1 || results[0].Cmd != "ls --color=auto --help" {
		t.Fatalf("expected completion without repeated alias flags, got %v", results)
	}
}

func TestLookup_NvimFileGenerator(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name:      "nvim",
		Generator: FileGenerator(),
	})
	results := Lookup("nvim ")
	if len(results) == 0 {
		t.Errorf("expected file suggestions for 'nvim ', got none")
	}
}

func TestLookup_OptionAndFilePriority(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name:      "nvim",
		Generator: FileGenerator(),
		Options: []Option{
			{Name: "-c", Description: "Execute cmd"},
			{Name: "--cmd", Description: "Execute cmd before config"},
		},
	})

	// When query is 'nvim ', files should be prioritized over flags
	resultsEmpty := Lookup("nvim ")
	if len(resultsEmpty) == 0 {
		t.Fatalf("expected results for 'nvim ', got 0")
	}
	// first result should be a file or dir (Priority 50), not option (Priority 10)
	if strings.HasPrefix(resultsEmpty[0].Cmd, "nvim -") {
		t.Errorf("expected file/dir as top result for 'nvim ', got %q", resultsEmpty[0].Cmd)
	}

	// When query is 'nvim -', flags should be prioritized (Priority 80)
	resultsDash := Lookup("nvim -")
	if len(resultsDash) == 0 {
		t.Fatalf("expected results for 'nvim -', got 0")
	}
	if !strings.HasPrefix(resultsDash[0].Cmd, "nvim -") {
		t.Errorf("expected option as top result for 'nvim -', got %q", resultsDash[0].Cmd)
	}
}

func TestLookup_NestedDirectoryTrailingSpace(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name:      "cat",
		Generator: FileGenerator(),
	})

	tmpDir := t.TempDir()
	subDir := filepath.Join(tmpDir, "subdir")
	_ = os.Mkdir(subDir, 0755)
	testFile := filepath.Join(subDir, "hello.txt")
	_ = os.WriteFile(testFile, []byte("hi"), 0644)

	query := "cat " + subDir + "/ "
	results := Lookup(query)
	if len(results) == 0 {
		t.Fatalf("expected results for %q, got 0", query)
	}
	found := false
	for _, r := range results {
		if strings.Contains(r.Cmd, "hello.txt") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected hello.txt in results, got %v", results)
	}
}

type mockGitProvider struct{}

func (m *mockGitProvider) ToolName() string { return "git" }
func (m *mockGitProvider) GetAliases(cwd string) []alias.AliasEntry {
	return []alias.AliasEntry{
		{
			Name:      "co",
			Expansion: "checkout",
			Scope:     "global",
		},
		{
			Name:      "recent",
			Expansion: "!git for-each-ref --sort=committerdate --format='%(committerdate:relative) %(refname:short)' refs/heads/ | tail -10",
			Scope:     "global",
		},
		{
			Name:      "local-alias",
			Expansion: "status",
			Scope:     "local",
		},
	}
}

func TestLookup_GitRecentAlias(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name: "git",
		Subcommands: []Subcommand{
			{Name: "commit"},
			{Name: "checkout", Options: []Option{{Name: "-b"}}},
		},
	})
	alias.Register(&mockGitProvider{})
	t.Cleanup(alias.Reset)

	// Test Type 1: Standard subcommand alias 'git co' -> 'git checkout'
	resultsCo := Lookup("git co ")
	foundCo := false
	for _, r := range resultsCo {
		if strings.Contains(r.Cmd, "-b") {
			foundCo = true
			break
		}
	}
	if !foundCo {
		t.Errorf("expected '-b' option after expanding 'git co ', got %v", resultsCo)
	}

	// Test Type 2: Shell pipeline alias 'git rec' -> 'git recent'
	resultsRec := Lookup("git rec")
	foundRec := false
	for _, r := range resultsRec {
		if strings.Contains(r.Cmd, "git recent") {
			foundRec = true
			if r.Priority != 70 {
				t.Errorf("expected global alias priority 70, got %d", r.Priority)
			}
			break
		}
	}
	if !foundRec {
		t.Errorf("expected 'git recent' suggestion for 'git rec', got %v", resultsRec)
	}

	// Test Local Scope Priority (Priority = 85)
	resultsLocal := Lookup("git local")
	foundLocal := false
	for _, r := range resultsLocal {
		if strings.Contains(r.Cmd, "git local-alias") {
			foundLocal = true
			if r.Priority != 85 {
				t.Errorf("expected local alias priority 85, got %d", r.Priority)
			}
			break
		}
	}
	if !foundLocal {
		t.Errorf("expected 'git local-alias' suggestion, got %v", resultsLocal)
	}

	// Test Type 2 expansion with trailing space: 'git recent ' (shell pipeline alias starting with !) should be skipped and return nil
	resultsRecentSpace := Lookup("git recent ")
	if len(resultsRecentSpace) != 0 {
		t.Errorf("expected 0 suggestions for shell pipeline alias 'git recent ', got %v", resultsRecentSpace)
	}
}

func TestLookup_InvalidSubcommandAfterAliasExpansion(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name: "git",
		Subcommands: []Subcommand{
			{Name: "commit"},
			{Name: "status", Subcommands: []Subcommand{{Name: "porcelain"}}},
		},
	})
	alias.Register(&mockGitProvider{})

	// token beyond the alias expansion must be validated against the expanded subcommand
	results := Lookup("git local-alias badcmd ")
	if len(results) != 0 {
		t.Errorf("expected 0 suggestions for invalid subcommand after alias expansion, got %v", results)
	}

	// expansion itself is still allowed even when it is not a registered subcommand
	resultsOk := Lookup("git co ")
	if len(resultsOk) == 0 {
		t.Errorf("expected suggestions for expanded alias 'git co ', got none")
	}
}

func TestLookup_RealGitProvider(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name: "git",
	})
	alias.Reset()

	// Isolate from the developer's real git configuration by pointing HOME at a temp dir
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[alias]\nrecent = for-each-ref --sort=committerdate refs/heads\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cwd, _ := os.Getwd()
	provider := &alias.GitProvider{}
	aliases := provider.GetAliases(cwd)
	t.Logf("Real Git aliases: %v", aliases)
	foundAlias := false
	for _, a := range aliases {
		if a.Name == "recent" {
			foundAlias = true
			break
		}
	}
	if !foundAlias {
		t.Skipf("git unavailable or could not read isolated config, got aliases: %v", aliases)
	}
	alias.Register(provider)
	t.Cleanup(alias.Reset)

	results := Lookup("git rec")
	t.Logf("Lookup('git rec') results: %v", results)
	found := false
	for _, r := range results {
		if strings.Contains(r.Cmd, "recent") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'git recent' in results for real GitProvider, got %v", results)
	}
}

func TestLiveAliasesAndAbbrs(t *testing.T) {
	ResetLiveAliases()
	t.Cleanup(ResetLiveAliases)

	SetLiveAliases(map[string]string{
		"livealias": "git status",
	})
	SetLiveAbbrs(map[string]string{
		"liveabbr": "git checkout",
	})

	if val, ok := GetAlias("livealias"); !ok || val != "git status" {
		t.Errorf("GetAlias('livealias') = %q, %v; want 'git status', true", val, ok)
	}

	aliases := GetAliasesCopy()
	if aliases["livealias"] != "git status" {
		t.Errorf("GetAliasesCopy()['livealias'] = %q; want 'git status'", aliases["livealias"])
	}

	results := Lookup("livea")
	found := false
	for _, r := range results {
		if r.Cmd == "livealias" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'livealias' in suggestions for 'livea', got: %v", results)
	}

	abbrResults := Lookup("liveab")
	foundAbbr := false
	for _, r := range abbrResults {
		if r.Cmd == "liveabbr" {
			foundAbbr = true
			break
		}
	}
	if !foundAbbr {
		t.Errorf("expected 'liveabbr' in suggestions for 'liveab', got: %v", abbrResults)
	}

	ResetLiveAliases()
	if _, ok := GetAlias("livealias"); ok {
		t.Errorf("expected livealias to be removed after ResetLiveAliases")
	}
}

func TestLookup_PreservesQuotesInLinePrefix(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name: "abc",
		Options: []Option{
			{Name: "--x", TakesArg: true},
			{Name: "--jkl", Description: "target flag"},
		},
	})

	results := Lookup(`abc --x "1 câu gì đó" --j`)
	found := false
	for _, r := range results {
		if r.Cmd == `abc --x "1 câu gì đó" --jkl` {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf(`expected linePrefix to retain quotes, got suggestions: %v`, results)
	}
}

func TestLookup_OptionTakesArgTraversal(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name: "git",
		Options: []Option{
			{Name: "-C", TakesArg: true},
		},
		Subcommands: []Subcommand{
			{
				Name: "commit",
				Options: []Option{
					{Name: "-m", TakesArg: true},
					{Name: "--verbose"},
				},
				MaxArgs: 1,
			},
		},
	})

	resultsSub := Lookup("git -C /tmp comm")
	foundCommit := false
	for _, r := range resultsSub {
		if strings.Contains(r.Cmd, "commit") {
			foundCommit = true
			break
		}
	}
	if !foundCommit {
		t.Errorf("expected 'commit' subcommand after 'git -C /tmp ', got %v", resultsSub)
	}

	resultsOpt := Lookup(`git commit -m "commit message" --v`)
	foundVerbose := false
	for _, r := range resultsOpt {
		if strings.Contains(r.Cmd, "--verbose") {
			foundVerbose = true
			break
		}
	}
	if !foundVerbose {
		t.Errorf("expected '--verbose' option after message flag, got %v", resultsOpt)
	}
}

func TestLookup_QuotesGeneratedOptionPaths(t *testing.T) {
	ResetRegistry()
	SetCWD(t.TempDir())
	t.Cleanup(func() { SetCWD("") })
	if err := os.Mkdir(filepath.Join(GetCWD(), "my repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	Register(&Spec{Name: "git", Options: []Option{
		{Name: "-C", Generator: FileGenerator("/")},
		{Name: "--git-dir", Generator: FileGenerator("/")},
	}})

	for input, want := range map[string]string{
		`git -C my`:         `git -C "my repo/"`,
		`git -C "my`:        `git -C "my repo/`,
		`git --git-dir=my`:  `git --git-dir="my repo/"`,
		`git --git-dir='my`: `git --git-dir='my repo/`,
	} {
		results := Lookup(input)
		if len(results) != 1 || results[0].Cmd != want || !results[0].NoSpace {
			t.Errorf("Lookup(%q) = %+v, want %q without trailing space", input, results, want)
		}
	}
}

func TestLookup_OptionChoicesAndSuppression(t *testing.T) {
	ResetRegistry()
	Register(&Spec{
		Name: "mycurl",
		Options: []Option{
			{Name: "-X", TakesArg: true, Choices: []string{"GET", "POST", "PUT", "DELETE"}},
			{Name: "-m", TakesArg: true},
		},
	})

	resultsChoices := Lookup("mycurl -X P")
	foundPost := false
	for _, r := range resultsChoices {
		if r.Cmd == "mycurl -X POST" {
			foundPost = true
			break
		}
	}
	if !foundPost {
		t.Errorf("expected 'mycurl -X POST' choice, got %v", resultsChoices)
	}

	resultsSuppressed := Lookup("mycurl -m ")
	if len(resultsSuppressed) != 0 {
		t.Errorf("expected no fallback file suggestions for free-form flag -m, got %v", resultsSuppressed)
	}
}

func TestLookup_NonFileCommands(t *testing.T) {
	ResetRegistry()
	for _, cmd := range []string{"curl", "ping", "kill"} {
		results := Lookup(cmd + " ")
		if len(results) != 0 {
			t.Errorf("expected command %q to not default to file generator, got %v", cmd, results)
		}
	}
}

func TestLookup_PipeAndChain(t *testing.T) {
	Registry = make(map[string]*Spec)
	Register(&Spec{
		Name: "git",
		Subcommands: []Subcommand{
			{Name: "commit"},
			{Name: "checkout"},
		},
	})
	Register(&Spec{
		Name:    "grep",
		Options: []Option{{Name: "--color"}, {Name: "-i"}},
	})

	tests := []struct {
		input       string
		mustContain string
	}{
		{"cat file | grep ", "--color"},
		{"echo hi && git ", "git commit"},
		{"kill -9 $(", ""},
		{"sudo git ", "sudo git commit"},
		{"FOO=bar git ", "FOO=bar git commit"},
		{"sudo -u root git ", "sudo -u root git commit"},
		{"env -i FOO=bar git ", "env -i FOO=bar git commit"},
		{"cat <<EOF", ""},
		{"kill -9 `git ", "kill -9 `git commit"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			results := Lookup(tt.input)
			if tt.input == "cat <<EOF" {
				if len(results) != 0 {
					t.Errorf("Lookup(%q) expected 0 results in heredoc; got: %v", tt.input, results)
				}
				return
			}
			if tt.mustContain != "" {
				found := false
				for _, r := range results {
					if strings.Contains(r.Cmd, tt.mustContain) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("Lookup(%q) missing %q; got: %v", tt.input, tt.mustContain, results)
				}
			}
		})
	}
}

func TestLookup_OptionalAndAttachedOption(t *testing.T) {
	Register(&Spec{
		Name: "testtool",
		Options: []Option{
			{
				Name:          "-i",
				OptionalArg:   true,
				AllowAttached: true,
				Choices:       []string{":PORT", "TCP:PORT"},
			},
			{Name: "-t", Description: "terse"},
			{Name: "-p", Description: "pid"},
		},
	})

	t.Run("attached option -i:", func(t *testing.T) {
		res := Lookup("testtool -i:")
		if len(res) == 0 {
			t.Fatalf("expected suggestions for testtool -i:")
		}
		for _, r := range res {
			if !strings.HasPrefix(r.Cmd, "testtool -i:") && !strings.HasPrefix(r.Cmd, "testtool -iTCP:") {
				t.Errorf("unexpected attached suggestion: %s", r.Cmd)
			}
		}
	})

	t.Run("optional arg with space has values on top and flags below", func(t *testing.T) {
		res := Lookup("testtool -i ")
		if len(res) < 3 {
			t.Fatalf("expected both values and flags for testtool -i , got %d", len(res))
		}
		// values first
		if !strings.Contains(res[0].Cmd, ":PORT") {
			t.Errorf("expected first suggestion to be value :PORT, got %s", res[0].Cmd)
		}
		// flags present below
		hasFlag := false
		for _, r := range res {
			if strings.HasSuffix(r.Cmd, "-t") || strings.HasSuffix(r.Cmd, "-p") {
				hasFlag = true
				break
			}
		}
		if !hasFlag {
			t.Errorf("expected flags like -t or -p to be present below values")
		}
	})

	t.Run("flag prefix after space filters only flags", func(t *testing.T) {
		res := Lookup("testtool -i -t")
		if len(res) != 1 || !strings.HasSuffix(res[0].Cmd, "-t") {
			t.Errorf("expected only -t flag suggestion, got %v", res)
		}
	})
}

func TestLookup_SubshellMachineOutputBoost(t *testing.T) {
	Register(&Spec{
		Name: "lsof",
		Options: []Option{
			{Name: "-t", Priority: 85, MachineOutput: true},
			{Name: "-i", Priority: 90},
			{Name: "-p", Priority: 80},
		},
	})
	Register(&Spec{
		Name: "docker",
		Subcommands: []Subcommand{
			{
				Name: "ps",
				Options: []Option{
					{Name: "-a", Priority: 70},
					{Name: "-q", Priority: 70, MachineOutput: true},
				},
			},
		},
	})

	// top-level priorities
	topLsof := Lookup("lsof -")
	var topPriorityT int
	for _, s := range topLsof {
		if strings.HasSuffix(s.Cmd, "-t") {
			topPriorityT = s.Priority
			break
		}
	}

	topDocker := Lookup("docker ps -")
	var topPriorityQ int
	for _, s := range topDocker {
		if strings.HasSuffix(s.Cmd, "-q") {
			topPriorityQ = s.Priority
			break
		}
	}

	// 3 different outer commands in subshell
	subCommands := []struct {
		name       string
		query      string
		targetFlag string
		basePrio   int
	}{
		{"kill subshell", "kill -9 $(lsof -", "-t", topPriorityT},
		{"rm subshell", "rm $(lsof -", "-t", topPriorityT},
		{"docker rm subshell", "docker rm $(docker ps -", "-q", topPriorityQ},
	}

	for _, sc := range subCommands {
		t.Run(sc.name, func(t *testing.T) {
			res := Lookup(sc.query)
			if len(res) == 0 {
				t.Fatalf("expected suggestions for %q", sc.query)
			}
			found := false
			for _, s := range res {
				if strings.HasSuffix(s.Cmd, sc.targetFlag) {
					found = true
					if s.Priority <= sc.basePrio {
						t.Errorf("%q flag %q priority = %d, want > %d", sc.query, sc.targetFlag, s.Priority, sc.basePrio)
					}
					break
				}
			}
			if !found {
				t.Errorf("%q missing target flag %q", sc.query, sc.targetFlag)
			}
		})
	}

	// prefix filter isolation: $(lsof -p must not suggest -t
	t.Run("prefix isolation preserves filter over boost", func(t *testing.T) {
		res := Lookup("kill -9 $(lsof -p")
		for _, s := range res {
			if strings.HasSuffix(s.Cmd, "-t") {
				t.Errorf("prefix -p leaked boosted flag -t: %v", s.Cmd)
			}
		}
	})

	// deduplication: already typed flag is not suggested again
	t.Run("already typed flag is not suggested again", func(t *testing.T) {
		res := Lookup("kill -9 $(lsof -t -")
		for _, s := range res {
			if strings.HasSuffix(s.Cmd, "-t") {
				t.Errorf("already typed -t suggested again: %v", s.Cmd)
			}
		}
	})
}

func TestLookup_InlineEnvVarExpansion(t *testing.T) {
	ResetRegistry()
	ResetSessionEnv()
	t.Cleanup(ResetSessionEnv)
	t.Setenv("IRIS_TEST_TOKEN", "supersecret")
	t.Setenv("iris_lower_var", "lowerval")

	t.Run("inline env inside double quote keeps prefix and sets NoSpace", func(t *testing.T) {
		res := Lookup(`echo "Token: $IRIS_TEST_T`)
		if len(res) == 0 {
			t.Fatalf("expected suggestion for inline env var")
		}
		if res[0].Cmd != `echo "Token: $IRIS_TEST_TOKEN` {
			t.Errorf("Cmd = %q, want %q", res[0].Cmd, `echo "Token: $IRIS_TEST_TOKEN`)
		}
		if !res[0].NoSpace {
			t.Errorf("expected NoSpace=true inside quotes")
		}
		if strings.Contains(res[0].Desc, "supersecret") {
			t.Errorf("Desc must not leak secret value, got %q", res[0].Desc)
		}
	})

	t.Run("braced env var keeps prefix and sets NoSpace", func(t *testing.T) {
		res := Lookup(`echo "val=${IRIS_TEST_T`)
		if len(res) == 0 || res[0].Cmd != `echo "val=${IRIS_TEST_TOKEN` || !res[0].NoSpace {
			t.Fatalf("unexpected braced result: %+v", res)
		}
	})

	t.Run("case-sensitive match preferred over case-insensitive fallback", func(t *testing.T) {
		t.Setenv("DEMO_CASE", "upper")
		t.Setenv("demo_case", "lower")

		resUpper := Lookup(`echo $DEMO_C`)
		if len(resUpper) != 1 || resUpper[0].Cmd != "echo $DEMO_CASE" {
			t.Errorf("expected exact case DEMO_CASE only, got: %+v", resUpper)
		}

		resFallback := Lookup(`echo $DeMo_c`)
		if len(resFallback) < 2 {
			t.Errorf("expected case-insensitive fallback matches, got: %+v", resFallback)
		}
		foundUpper := false
		for _, r := range resFallback {
			if r.Cmd == "echo $DEMO_CASE" {
				foundUpper = true
			}
		}
		if !foundUpper {
			t.Errorf("fallback should insert real uppercase var name, got: %+v", resFallback)
		}
	})

	t.Run("single quote and escaped dollar suppress suggestions", func(t *testing.T) {
		if res := Lookup(`echo 'Token: $IRIS_TEST_T`); len(res) != 0 {
			t.Errorf("expected no suggestions inside single quote, got: %+v", res)
		}
		if res := Lookup(`echo \$IRIS_TEST_T`); len(res) != 0 {
			t.Errorf("expected no suggestions for escaped dollar, got: %+v", res)
		}
	})

	t.Run("dollar with empty partial lists env vars", func(t *testing.T) {
		res := Lookup(`echo $`)
		if len(res) < 2 {
			t.Errorf("expected multiple env vars for bare $, got %d", len(res))
		}
	})

	t.Run("subshell env var preserves outer prefix", func(t *testing.T) {
		res := Lookup(`echo "$(ls $IRIS_TEST_T`)
		if len(res) == 0 || res[0].Cmd != `echo "$(ls $IRIS_TEST_TOKEN` || !res[0].NoSpace {
			t.Errorf("unexpected subshell env var result: %+v", res)
		}
	})

	t.Run("path-like env var expansion and silent non-path", func(t *testing.T) {
		tmp := t.TempDir()
		subDir := filepath.Join(tmp, "Documents")
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatal(err)
		}
		docFile := filepath.Join(tmp, "notes.txt")
		if err := os.WriteFile(docFile, []byte("hi"), 0o644); err != nil {
			t.Fatal(err)
		}

		t.Setenv("MY_HOME", tmp)
		AddSessionVar("SHELL_ONLY_VAR")

		// non-path var with slash fails silently without literal directory fallback
		if resSilent := Lookup(`ls $SHELL_ONLY_VAR/`); len(resSilent) != 0 {
			t.Errorf("expected empty result for non-path var slash, got: %+v", resSilent)
		}

		// path-like var lists real files/dirs while preserving $MY_HOME/
		resPath := Lookup(`ls $MY_HOME/Doc`)
		if len(resPath) != 1 || resPath[0].Cmd != `ls $MY_HOME/Documents/` || !resPath[0].NoSpace {
			t.Errorf("expected $MY_HOME/Documents/ with NoSpace, got: %+v", resPath)
		}

		// quoted path-like var preserves opening quote and NoSpace
		resQuotedPath := Lookup(`ls "$MY_HOME/not`)
		if len(resQuotedPath) != 1 || resQuotedPath[0].Cmd != `ls "$MY_HOME/notes.txt` || !resQuotedPath[0].NoSpace {
			t.Errorf(`expected ls "$MY_HOME/notes.txt with NoSpace, got: %+v`, resQuotedPath)
		}

		// braced path-like var preserves ${MY_HOME}/
		resBracedPath := Lookup(`ls ${MY_HOME}/Doc`)
		if len(resBracedPath) != 1 || resBracedPath[0].Cmd != `ls ${MY_HOME}/Documents/` {
			t.Errorf("expected ${MY_HOME}/Documents/, got: %+v", resBracedPath)
		}
	})
}

func TestSessionVarsAndSecurity(t *testing.T) {
	ResetRegistry()
	ResetSessionEnv()
	t.Cleanup(ResetSessionEnv)

	t.Run("TOKEN=abc then echo $TO puts TOKEN #1", func(t *testing.T) {
		ResetSessionEnv()
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("TMUX", "/tmp/tmux")
		t.Setenv("TMUX_FZF_LAUNCH_KEY", "F")
		t.Setenv("TMUX_FZF_PREVIEW", "1")

		ApplySessionEnvFromCommand("TOKEN=abc")
		res := Lookup(`echo "TOKEN: $TO`)
		if len(res) == 0 || res[0].Cmd != `echo "TOKEN: $TOKEN` {
			t.Fatalf("expected TOKEN #1, got: %+v", res)
		}
	})

	t.Run("3-line curl+jq command from screenshot extracts TOKEN and ignores JSON", func(t *testing.T) {
		ResetSessionEnv()
		line1 := `TOKEN=$(curl -s -X POST http://localhost:8080/v1/auth/login \`
		line2 := `-H "Content-Type: application/json" \`
		line3 := `-d '{"email":"alice_lab@test.com","password":"Password123!"}' | jq -r '.data.access_token')`

		if !NeedsLineContinuation(line1) {
			t.Fatalf("line1 should need continuation")
		}
		if !NeedsLineContinuation(line1 + "\n" + line2) {
			t.Fatalf("line1+line2 should need continuation")
		}
		fullCmd := line1 + "\n" + line2 + "\n" + line3
		if NeedsLineContinuation(fullCmd) {
			t.Fatalf("full 3-line command should be complete")
		}

		ApplySessionEnvFromCommand(fullCmd)
		res := Lookup(`echo "TOKEN: $TO`)
		if len(res) == 0 || res[0].Cmd != `echo "TOKEN: $TOKEN` {
			t.Fatalf("expected TOKEN from 3-line command, got: %+v", res)
		}
		if resEmail := Lookup(`echo $em`); len(resEmail) > 0 {
			for _, r := range resEmail {
				if r.Cmd == "echo $email" {
					t.Errorf("JSON field email must not be treated as var")
				}
			}
		}
	})

	t.Run("command env prefix does not leak", func(t *testing.T) {
		ResetSessionEnv()
		ApplySessionEnvFromCommand("IRIS_SCOPE_TEST=bar echo hi")
		for _, r := range Lookup("echo $IRIS_SCOPE") {
			if r.Cmd == "echo $IRIS_SCOPE_TEST" {
				t.Error("command env prefix must not persist IRIS_SCOPE_TEST")
			}
		}
	})

	t.Run("subshell and pipeline variables do not leak", func(t *testing.T) {
		ResetSessionEnv()
		ApplySessionEnvFromCommand("(IRIS_SCOPE_TEST=1)")
		ApplySessionEnvFromCommand("echo x | read IRIS_SCOPE_TEST")
		ApplySessionEnvFromCommand(`curl -d "IRIS_SCOPE_TEST=1"`)
		ApplySessionEnvFromCommand(`set -euo pipefail`)
		for _, r := range Lookup("echo $IRIS_SCOPE") {
			if r.Cmd == "echo $IRIS_SCOPE_TEST" {
				t.Errorf("subshell/pipeline/quote must not add FOO")
			}
		}
		for _, r := range Lookup("echo $pipe") {
			if r.Cmd == "echo $pipefail" {
				t.Errorf("POSIX set -euo pipefail must not add pipefail")
			}
		}
	})

	t.Run("declaration builtins and unset work accurately", func(t *testing.T) {
		ResetSessionEnv()
		ApplySessionEnvFromCommand("export EXP_VAR=1 && declare -x DEC_VAR=2; read RD_VAR; for LOOP_VAR in a b; do echo $LOOP_VAR; done")
		for _, want := range []string{"EXP_VAR", "DEC_VAR", "RD_VAR", "LOOP_VAR"} {
			res := Lookup("echo $" + want[:3])
			found := false
			for _, r := range res {
				if r.Cmd == "echo $"+want {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("missing expected session var %s in %+v", want, res)
			}
		}

		ApplySessionEnvFromCommand("unset EXP_VAR")
		for _, r := range Lookup("echo $EXP_V") {
			if r.Cmd == "echo $EXP_VAR" {
				t.Errorf("unset EXP_VAR should remove EXP_VAR from sessionVars")
			}
		}
	})

	t.Run("same-line assignment vs env prefix", func(t *testing.T) {
		ResetSessionEnv()
		resChain := Lookup("SAME_TOK=abc && echo $SAME_T")
		if len(resChain) == 0 || resChain[0].Cmd != "SAME_TOK=abc && echo $SAME_TOK" {
			t.Errorf("expected same-line chained assignment SAME_TOK, got: %+v", resChain)
		}

		resPrefix := Lookup("PRE_TOK=abc echo $PRE_T")
		for _, r := range resPrefix {
			if strings.HasSuffix(r.Cmd, "$PRE_TOK") {
				t.Errorf("inline env prefix before echo must not suggest $PRE_TOK: %+v", resPrefix)
			}
		}
	})

	t.Run("reload persistence validates and preserves order", func(t *testing.T) {
		ResetSessionEnv()
		ApplySessionEnvFromCommand("FIRST_TOK=1; SECOND_TOK=2")
		exported := ExportSessionVarsEnv()
		if exported != "FIRST_TOK,SECOND_TOK" {
			t.Fatalf("exported = %q, want FIRST_TOK,SECOND_TOK", exported)
		}

		ResetSessionEnv()
		t.Setenv(sessionVarsEnvKey, "SECOND_TOK,1BAD,$(pwn),FIRST_TOK")
		LoadSessionVarsFromEnv()
		if _, exists := os.LookupEnv(sessionVarsEnvKey); exists {
			t.Errorf("%s should be unset after load", sessionVarsEnvKey)
		}
		got := ExportSessionVarsEnv()
		if got != "SECOND_TOK,FIRST_TOK" {
			t.Errorf("reloaded = %q, want SECOND_TOK,FIRST_TOK", got)
		}
	})

	t.Run("regex rejects invalid var names including export 1BAD=x and poisoned env", func(t *testing.T) {
		ResetSessionEnv()
		ApplySessionEnvFromCommand("export 1BAD=x GOOD_VAR=y")
		if exported := ExportSessionVarsEnv(); exported != "GOOD_VAR" {
			t.Errorf("exported = %q, want GOOD_VAR only", exported)
		}
		if isValidEnvIdent("$(whoami)") || isValidEnvIdent("FOO BAR") || isValidEnvIdent("1BAD") {
			t.Errorf("isValidEnvIdent accepted unsafe name")
		}
	})

	t.Run("ranking puts session var > history var > normal env > repeated prefix > underscore", func(t *testing.T) {
		ResetSessionEnv()
		t.Setenv("Z_NORM", "1")
		t.Setenv("Z_HIST", "1")
		t.Setenv("Z_PLUG_A", "1")
		t.Setenv("Z_PLUG_B", "1")
		t.Setenv("Z_PLUG_C", "1")
		t.Setenv("_Z_PRIV", "1")

		SeedHistoryVarCounts([]string{"echo $Z_HIST", "ls $Z_HIST"})
		ApplySessionEnvFromCommand("Z_SESS=1")

		res := Lookup("echo $")
		pos := make(map[string]int)
		for i, r := range res {
			pos[strings.TrimPrefix(r.Cmd, "echo $")] = i
		}
		if pos["Z_SESS"] >= pos["Z_HIST"] || pos["Z_HIST"] >= pos["Z_NORM"] || pos["Z_NORM"] >= pos["Z_PLUG_A"] || pos["Z_PLUG_A"] >= pos["_Z_PRIV"] {
			t.Errorf("unexpected ranking order: Z_SESS=%d Z_HIST=%d Z_NORM=%d Z_PLUG_A=%d _Z_PRIV=%d",
				pos["Z_SESS"], pos["Z_HIST"], pos["Z_NORM"], pos["Z_PLUG_A"], pos["_Z_PRIV"])
		}
	})
}

func TestActivateShellAliasesPreservesPerShellState(t *testing.T) {
	ResetLiveAliases()
	defer ResetLiveAliases()

	SetLiveAliasesForShell("zsh", map[string]string{"gs": "git status"})
	SetLiveAbbrsForShell("fish", map[string]string{"gco": "git checkout"})
	SetLiveAliasesForShell("bash", map[string]string{"ll": "ls -la"})

	ActivateShellAliases("bash")
	if val, ok := GetAlias("ll"); !ok || val != "ls -la" {
		t.Fatalf("expected bash alias ll, got %q (%v)", val, ok)
	}
	if _, ok := GetAlias("gs"); ok {
		t.Fatal("did not expect zsh alias gs in bash")
	}

	ActivateShellAliases("zsh")
	if val, ok := GetAlias("gs"); !ok || val != "git status" {
		t.Fatalf("expected restored zsh alias gs, got %q (%v)", val, ok)
	}
}
