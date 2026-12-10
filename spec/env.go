package spec

import (
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/versenilvis/iris/integration/shell"
)

const sessionVarsEnvKey = "IRIS_SESSION_VARS"

var (
	envMu            sync.RWMutex
	sessionVars      = make(map[string]int64)
	sessionSeq       int64
	historyVarCounts = make(map[string]int)
)

func isValidEnvIdent(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if i == 0 {
			if !isIdentStart(c) {
				return false
			}
		} else if !isIdentPart(c) {
			return false
		}
	}
	return true
}

func ResetSessionEnv() {
	envMu.Lock()
	defer envMu.Unlock()
	sessionVars = make(map[string]int64)
	sessionSeq = 0
	historyVarCounts = make(map[string]int)
}

func AddSessionVar(name string) {
	if !isValidEnvIdent(name) {
		return
	}
	envMu.Lock()
	defer envMu.Unlock()
	sessionSeq++
	sessionVars[name] = sessionSeq
}

func RemoveSessionVar(name string) {
	if !isValidEnvIdent(name) {
		return
	}
	envMu.Lock()
	defer envMu.Unlock()
	delete(sessionVars, name)
}

func ApplySessionEnvFromCommand(cmd string) {
	if strings.TrimSpace(cmd) == "" {
		return
	}
	stmts := SplitStatements(cmd)
	for _, stmt := range stmts {
		applyStatementEnvEffects(stmt, AddSessionVar, RemoveSessionVar)
	}
}

// ExtractInlineEnvEffects inspects completed statements strictly before the active statement
func ExtractInlineEnvEffects(input string) ([]string, map[string]bool) {
	stmts := SplitStatements(input)
	if len(stmts) <= 1 {
		return nil, nil
	}

	var addedOrder []string
	addedSet := make(map[string]bool)
	removed := make(map[string]bool)

	addFn := func(name string) {
		delete(removed, name)
		if !addedSet[name] {
			addedSet[name] = true
			addedOrder = append(addedOrder, name)
		}
	}
	removeFn := func(name string) {
		delete(addedSet, name)
		removed[name] = true
	}

	for _, stmt := range stmts[:len(stmts)-1] {
		applyStatementEnvEffects(stmt, addFn, removeFn)
	}
	return addedOrder, removed
}

func applyStatementEnvEffects(stmt Statement, addFn, removeFn func(string)) {
	if stmt.InPipeline {
		return
	}

	var toks []Token
	for _, t := range stmt.Tokens {
		if t.Value != "" || t.Raw != "" {
			toks = append(toks, t)
		}
	}
	for len(toks) > 0 {
		switch toks[0].Value {
		case "{", "do", "then", "else", "!":
			toks = toks[1:]
			continue
		}
		break
	}
	if len(toks) == 0 {
		return
	}

	// subshell group like (FOO=1) never leaks variables to the outer shell
	if strings.HasPrefix(toks[0].Raw, "(") || strings.HasPrefix(toks[0].Raw, "$(") {
		return
	}

	head := toks[0].Value
	if strings.HasPrefix(toks[0].Raw, "\"") || strings.HasPrefix(toks[0].Raw, "'") {
		head = ""
	}

	switch head {
	case "unset":
		for _, tok := range toks[1:] {
			if strings.HasPrefix(tok.Value, "-") {
				if tok.Value == "-f" {
					return
				}
				continue
			}
			if isValidEnvIdent(tok.Value) {
				removeFn(tok.Value)
			}
		}
		return

	case "export", "declare", "typeset", "local", "readonly":
		isFuncOrPrint := false
		for _, tok := range toks[1:] {
			if (strings.HasPrefix(tok.Value, "-") || strings.HasPrefix(tok.Value, "+")) && !strings.Contains(tok.Value, "=") {
				if strings.ContainsAny(tok.Value, "fFp") {
					isFuncOrPrint = true
				}
				continue
			}
			if isFuncOrPrint && !strings.Contains(tok.Value, "=") {
				continue
			}
			name := tok.Value
			if before, _, ok := strings.Cut(name, "="); ok {
				name = strings.TrimSuffix(before, "+")
			}
			if isValidEnvIdent(name) {
				addFn(name)
			}
		}
		return

	case "set":
		curShell := shell.GetCurrent()
		isFish := curShell != nil && curShell.GetName() == "fish"
		hasFishFlag := false
		eraseMode := false
		queryMode := false
		for _, tok := range toks[1:] {
			if tok.Value == "--" {
				break
			}
			if strings.HasPrefix(tok.Value, "-") {
				if tok.Value == "-e" || tok.Value == "--erase" {
					eraseMode = true
				}
				if tok.Value == "-q" || tok.Value == "--query" || tok.Value == "-S" || tok.Value == "--show" || tok.Value == "-n" || tok.Value == "--names" {
					queryMode = true
				}
				if strings.HasPrefix(tok.Value, "--") || strings.ContainsAny(tok.Value, "glU") {
					hasFishFlag = true
				}
			}
		}
		if (!isFish && !hasFishFlag) || queryMode {
			return
		}
		skipOptArgs := false
		for _, tok := range toks[1:] {
			if !skipOptArgs && tok.Value == "--" {
				skipOptArgs = true
				continue
			}
			if !skipOptArgs && strings.HasPrefix(tok.Value, "-") {
				continue
			}
			if isValidEnvIdent(tok.Value) {
				if eraseMode {
					removeFn(tok.Value)
				} else {
					addFn(tok.Value)
					return
				}
			}
		}
		return

	case "read":
		skipNext := false
		for _, tok := range toks[1:] {
			if skipNext {
				skipNext = false
				continue
			}
			if strings.HasPrefix(tok.Value, "-") {
				if tok.Value == "-p" || tok.Value == "-d" || tok.Value == "-n" || tok.Value == "-N" || tok.Value == "-t" || tok.Value == "-u" || tok.Value == "-i" || tok.Value == "-k" || tok.Value == "-a" || tok.Value == "-A" {
					skipNext = true
				}
				continue
			}
			name := tok.Value
			if before, _, ok := strings.Cut(name, "?"); ok {
				name = before
			}
			if isValidEnvIdent(name) {
				addFn(name)
			}
		}
		return

	case "for":
		if len(toks) >= 2 && (len(toks) == 2 || toks[2].Value == "in") && isValidEnvIdent(toks[1].Value) {
			addFn(toks[1].Value)
		}
		return
	}

	// bare assignments only apply when every token in the statement is NAME=VALUE
	var pendingNames []string
	for _, tok := range toks {
		if len(tok.Raw) == 0 || !isIdentStart(tok.Raw[0]) {
			return
		}
		before, _, ok := strings.Cut(tok.Value, "=")
		if !ok {
			return
		}
		name := strings.TrimSuffix(before, "+")
		if !isValidEnvIdent(name) {
			return
		}
		pendingNames = append(pendingNames, name)
	}
	for _, name := range pendingNames {
		addFn(name)
	}
}

func ExportSessionVarsEnv() string {
	envMu.RLock()
	defer envMu.RUnlock()
	if len(sessionVars) == 0 {
		return ""
	}

	type kv struct {
		name string
		seq  int64
	}
	items := make([]kv, 0, len(sessionVars))
	for name, seq := range sessionVars {
		items = append(items, kv{name, seq})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].seq < items[j].seq
	})

	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.name
	}
	return strings.Join(names, ",")
}

func LoadSessionVarsFromEnv() {
	raw, ok := os.LookupEnv(sessionVarsEnvKey)
	if !ok {
		return
	}
	_ = os.Unsetenv(sessionVarsEnvKey)
	for name := range strings.SplitSeq(raw, ",") {
		name = strings.TrimSpace(name)
		if isValidEnvIdent(name) {
			AddSessionVar(name)
		}
	}
}

func extractUsedVarNames(cmd string) []string {
	var names []string
	inSingleQuote := false
	escaped := false
	n := len(cmd)

	for i := 0; i < n; i++ {
		c := cmd[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && !inSingleQuote {
			escaped = true
			continue
		}
		if c == '\'' {
			inSingleQuote = !inSingleQuote
			continue
		}
		if inSingleQuote || c != '$' || i+1 >= n {
			continue
		}
		start := i + 1
		if cmd[start] == '{' {
			start++
			if start >= n {
				continue
			}
		}
		if !isIdentStart(cmd[start]) {
			continue
		}
		end := start + 1
		for end < n && isIdentPart(cmd[end]) {
			end++
		}
		name := cmd[start:end]
		if isValidEnvIdent(name) {
			names = append(names, name)
		}
		i = end - 1
	}
	return names
}

func RecordUsedVarsFromCommand(cmd string) {
	names := extractUsedVarNames(cmd)
	if len(names) == 0 {
		return
	}
	envMu.Lock()
	defer envMu.Unlock()
	for _, name := range names {
		historyVarCounts[name]++
	}
}

func SeedHistoryVarCounts(cmds []string) {
	counts := make(map[string]int)
	for _, cmd := range cmds {
		for _, name := range extractUsedVarNames(cmd) {
			counts[name]++
		}
	}
	if len(counts) == 0 {
		return
	}
	envMu.Lock()
	defer envMu.Unlock()
	for name, cnt := range counts {
		if historyVarCounts[name] < cnt {
			historyVarCounts[name] = cnt
		}
	}
}

func getProcessEnvNames() []string {
	envList := os.Environ()
	seen := make(map[string]bool, len(envList))
	names := make([]string, 0, len(envList))
	for _, entry := range envList {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || name == sessionVarsEnvKey || !isValidEnvIdent(name) || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

func LookupPathEnv(name string) (string, bool) {
	if !isValidEnvIdent(name) {
		return "", false
	}
	val, ok := os.LookupEnv(name)
	if !ok || val == "" {
		return "", false
	}
	if strings.HasPrefix(val, "/") || strings.HasPrefix(val, "~") {
		return val, true
	}
	return "", false
}

func envVarPrefixGroup(name string) string {
	idx := strings.IndexByte(name, '_')
	if idx <= 0 {
		return ""
	}
	return name[:idx]
}

func envVarSuggestions(prefix string, varCtx VarContext, inQuote bool, extraAdded []string, extraRemoved map[string]bool) []Suggestion {
	processNames := getProcessEnvNames()
	prefixCounts := make(map[string]int)
	allSet := make(map[string]bool, len(processNames))
	for _, name := range processNames {
		allSet[name] = true
		if pg := envVarPrefixGroup(name); pg != "" {
			prefixCounts[pg]++
		}
	}

	envMu.RLock()
	sessionSnapshot := make(map[string]int64, len(sessionVars))
	var maxSessSeq int64
	for k, v := range sessionVars {
		sessionSnapshot[k] = v
		allSet[k] = true
		if v > maxSessSeq {
			maxSessSeq = v
		}
	}
	histSnapshot := make(map[string]int, len(historyVarCounts))
	for k, v := range historyVarCounts {
		histSnapshot[k] = v
	}
	envMu.RUnlock()

	for i, name := range extraAdded {
		if isValidEnvIdent(name) {
			allSet[name] = true
			sessionSnapshot[name] = maxSessSeq + int64(i) + 1
		}
	}
	for name := range extraRemoved {
		delete(allSet, name)
		delete(sessionSnapshot, name)
	}

	type candidate struct {
		name      string
		tier      int
		rankScore int64
		priority  int
	}

	classify := func(name string, caseExact bool) candidate {
		if seq, ok := sessionSnapshot[name]; ok {
			prio := 100
			if !caseExact {
				prio = 70
			}
			return candidate{name: name, tier: 1, rankScore: seq, priority: prio}
		}
		if cnt := histSnapshot[name]; cnt > 0 {
			prio := 80 + min(cnt, 9)
			if !caseExact {
				prio = 65
			}
			return candidate{name: name, tier: 2, rankScore: int64(cnt), priority: prio}
		}
		prio := 50
		tier := 3
		if strings.HasPrefix(name, "_") {
			prio = 20
			tier = 5
		} else if pg := envVarPrefixGroup(name); pg != "" && prefixCounts[pg] >= 3 {
			prio = 30
			tier = 4
		}
		if !caseExact {
			prio = min(prio, 40)
		}
		return candidate{name: name, tier: tier, priority: prio}
	}

	var exact []candidate
	var fallback []candidate
	for name := range allSet {
		if varCtx.Partial == "" || strings.HasPrefix(name, varCtx.Partial) {
			exact = append(exact, classify(name, true))
		} else if HasPrefix(name, varCtx.Partial) {
			fallback = append(fallback, classify(name, false))
		}
	}

	matched := exact
	if len(matched) == 0 {
		matched = fallback
	}
	if len(matched) == 0 {
		return nil
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].tier != matched[j].tier {
			return matched[i].tier < matched[j].tier
		}
		if matched[i].rankScore != matched[j].rankScore {
			return matched[i].rankScore > matched[j].rankScore
		}
		return matched[i].name < matched[j].name
	})

	// give distinct priority to top session vars so scoring.Score preserves recency order over alphabetical tie-breaking
	for i := range matched {
		if matched[i].tier == 1 && matched[i].priority >= 91 {
			matched[i].priority = max(100-i, 91)
		}
	}

	varPrefix := "$"
	if varCtx.Braced {
		varPrefix = "${"
	}
	noSpace := inQuote || varCtx.Braced

	results := make([]Suggestion, 0, len(matched))
	for _, c := range matched {
		desc := "env var"
		if c.tier == 1 {
			desc = "session var"
		}
		results = append(results, Suggestion{
			Cmd:      prefix + varPrefix + c.name,
			Desc:     desc,
			Icon:     "env",
			Priority: c.priority,
			NoSpace:  noSpace,
		})
	}
	return results
}
