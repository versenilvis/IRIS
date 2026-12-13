package spec

import (
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/versenilvis/iris/integration/shell"
	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/internal/logger"
	"github.com/versenilvis/iris/spec/alias"
)

var (
	ShellAliases       = map[string]string{}
	ShellAbbrs         = map[string]string{}
	liveAliasesByShell = map[string]map[string]string{}
	liveAbbrsByShell   = map[string]map[string]string{}
	shellAliasesMu     sync.RWMutex
	hasLiveAliases     bool
	hasLiveAbbrs       bool
)

func SetLiveAliases(aliases map[string]string) {
	shellName := ""
	if cur := shell.GetCurrent(); cur != nil {
		shellName = cur.GetName()
	}
	SetLiveAliasesForShell(shellName, aliases)
}

func SetLiveAliasesForShell(shellName string, aliases map[string]string) {
	shellAliasesMu.Lock()
	ShellAliases = aliases
	hasLiveAliases = true
	if shellName != "" {
		liveAliasesByShell[shellName] = aliases
	}
	shellAliasesMu.Unlock()
}

func SetLiveAbbrs(abbrs map[string]string) {
	shellName := ""
	if cur := shell.GetCurrent(); cur != nil {
		shellName = cur.GetName()
	}
	SetLiveAbbrsForShell(shellName, abbrs)
}

func SetLiveAbbrsForShell(shellName string, abbrs map[string]string) {
	shellAliasesMu.Lock()
	ShellAbbrs = abbrs
	hasLiveAbbrs = true
	if shellName != "" {
		liveAbbrsByShell[shellName] = abbrs
	}
	shellAliasesMu.Unlock()
}

// ActivateShellAliases swaps cached live aliases and abbrs when switching shells
func ActivateShellAliases(shellName string) {
	shellAliasesMu.Lock()
	defer shellAliasesMu.Unlock()
	if cached, ok := liveAliasesByShell[shellName]; ok {
		ShellAliases = cached
		hasLiveAliases = true
	} else {
		ShellAliases = map[string]string{}
		hasLiveAliases = false
	}
	if cached, ok := liveAbbrsByShell[shellName]; ok {
		ShellAbbrs = cached
		hasLiveAbbrs = true
	} else {
		ShellAbbrs = map[string]string{}
		hasLiveAbbrs = false
	}
}

func ResetLiveAliases() {
	shellAliasesMu.Lock()
	hasLiveAliases = false
	hasLiveAbbrs = false
	ShellAliases = map[string]string{}
	ShellAbbrs = map[string]string{}
	liveAliasesByShell = map[string]map[string]string{}
	liveAbbrsByShell = map[string]map[string]string{}
	shellAliasesMu.Unlock()
}

func GetAlias(name string) (string, bool) {
	shellAliasesMu.RLock()
	defer shellAliasesMu.RUnlock()
	val, ok := ShellAliases[name]
	return val, ok
}

func GetAliasesCopy() map[string]string {
	shellAliasesMu.RLock()
	defer shellAliasesMu.RUnlock()
	cp := make(map[string]string, len(ShellAliases))
	maps.Copy(cp, ShellAliases)
	return cp
}

var nonFileCommands = map[string]bool{
	"curl": true, "wget": true, "ping": true, "traceroute": true, "host": true,
	"dig": true, "nslookup": true, "telnet": true, "nc": true, "netcat": true,
	"nmap": true, "ssh": true, "kill": true, "pkill": true, "killall": true,
	"top": true, "htop": true, "btop": true, "ps": true, "echo": true,
	"printf": true, "yes": true, "sleep": true, "clear": true, "reset": true,
	"man": true, "info": true, "which": true, "whereis": true, "whatis": true,
	"type": true, "uname": true, "uptime": true, "who": true, "whoami": true,
	"id": true, "w": true,
}

func findOption(name string, opts []Option) *Option {
	for i := range opts {
		if opts[i].Name == name {
			return &opts[i]
		}
	}
	return nil
}

func findOptionOrAttached(name string, opts []Option) (*Option, string, bool) {
	if before, val, ok := strings.Cut(name, "="); ok {
		if opt := findOption(before, opts); opt != nil {
			return opt, val, true
		}
	}
	if opt := findOption(name, opts); opt != nil {
		return opt, "", false
	}
	for i := range opts {
		if opts[i].AllowAttached && strings.HasPrefix(name, opts[i].Name) && len(name) > len(opts[i].Name) {
			attachedVal := name[len(opts[i].Name):]
			return &opts[i], attachedVal, true
		}
	}
	return nil, "", false
}

// Lookup finds matching suggestions for your input by looking at how many words you typed
// it changes aliases to real commands, finds subcommands inside others, and runs generators for more suggestions
// e.g. Lookup("git che") -> suggests "git checkout"
// e.g. Lookup("git checkout ") -> suggests branch names via generator
func Lookup(input string) []Suggestion {
	inlineAdded, inlineRemoved := ExtractInlineEnvEffects(input)
	return lookupInternal(input, false, inlineAdded, inlineRemoved)
}

func formatGeneratedArgument(value, raw string, quote byte) string {
	if len(raw) > 0 && quote != 0 && raw[0] == quote {
		if value == "" || value[0] != quote {
			return string(quote) + value
		}
	} else if strings.ContainsAny(value, " \t") && !strings.HasPrefix(value, `"`) {
		return `"` + value + `"`
	}
	return value
}

func lookupInternal(input string, inSubshell bool, inlineAdded []string, inlineRemoved map[string]bool) []Suggestion {
	curShell := shell.GetCurrent()
	shellAliasesMu.RLock()
	needsAliasScan := curShell != nil && !hasLiveAliases
	needsAbbrScan := curShell != nil && !hasLiveAbbrs
	shellAliasesMu.RUnlock()

	// fallback to static file scan before live shell IPC arrives
	if needsAliasScan || needsAbbrScan {
		var aliases map[string]string
		if needsAliasScan {
			aliases = curShell.ScanAliases()
		}
		var abbrs map[string]string
		if needsAbbrScan {
			if scanner, ok := curShell.(shell.AbbrScanner); ok {
				abbrs = scanner.ScanAbbrs()
			}
		}
		shellAliasesMu.Lock()
		if needsAliasScan && !hasLiveAliases {
			ShellAliases = aliases
		}
		if needsAbbrScan && !hasLiveAbbrs {
			ShellAbbrs = abbrs
		}
		shellAliasesMu.Unlock()
	}

	shellAliasesMu.RLock()
	aliases := ShellAliases
	abbrs := ShellAbbrs
	shellAliasesMu.RUnlock()

	if input == "" {
		return topLevelSuggestions("", aliases, abbrs)
	}

	pctx := ParseContext(input, -1)
	if pctx.InHeredoc {
		return nil
	}
	if pctx.InSubshell || pctx.SubshellDepth > 0 {
		inSubshell = true
	}
	if pctx.LeadingText != "" && pctx.RestSegment != input {
		inner := lookupInternal(pctx.RestSegment, inSubshell, inlineAdded, inlineRemoved)
		for i := range inner {
			inner[i].Cmd = pctx.LeadingText + inner[i].Cmd
			if pctx.InQuote {
				inner[i].NoSpace = true
			}
		}
		return inner
	}
	if pctx.Var.Active {
		beforeDollar := input[:pctx.Var.DollarPos]
		return envVarSuggestions(beforeDollar, pctx.Var, pctx.InQuote, inlineAdded, inlineRemoved)
	}

	parsedTokens := TokenizeWithSpans(input)
	tokens := make([]string, len(parsedTokens))
	for i, t := range parsedTokens {
		tokens[i] = t.Value
	}
	originalTokens := append([]string(nil), tokens...)
	originalPrefix := ""
	expandedPrefix := ""

	if len(tokens) == 1 && tokens[0] == "" {
		return topLevelSuggestions("", aliases, abbrs)
	}
	// NOTE: remember that wrapper already check if we type nothing, but I just want to make sure
	// in the future, maybe we will write unit test or using Lookup in another module
	// it will be safer because we maybe forget to check it in that module

	scanExternalCommands()

	// if you have an alias in your shell config like: alias nv="nvim"
	// expand it even when there's only one token (e.g. "nv ") so that the
	// target spec's Generator (FileGenerator etc.) can still fire.
	// only expand when there's a trailing space — i.e. the user has committed
	// to the alias name and is now typing arguments (tokens last elem == "")
	hasTrailingSpace := len(tokens) > 0 && tokens[len(tokens)-1] == ""
	if config.Get().Core.ExpandAlias && (hasTrailingSpace || len(tokens) > 1) {
		if target, ok := aliases[tokens[0]]; ok {
			aliasTokens := Tokenize(target)
			if len(aliasTokens) > 0 && aliasTokens[len(aliasTokens)-1] == "" {
				aliasTokens = aliasTokens[:len(aliasTokens)-1]
			}
			// The wrapper may already have expanded a self-referencing alias (e.g alias ls="ls
			// --color=auto"), so we don't want to suggest infinitely
			alreadyExpanded := len(tokens) >= len(aliasTokens) && slices.Equal(tokens[:len(aliasTokens)], aliasTokens)
			if !alreadyExpanded {
				tokens = append(aliasTokens, tokens[1:]...)
			}
		}
	}

	// Expand tool aliases
	isAliasExpanded := false
	aliasExpansionEnd := 0
	if len(tokens) > 2 {
		rootCmdName := tokens[0]
		if provider := alias.GetProvider(rootCmdName); provider != nil {
			cwd := GetCWD()
			toolAliases := provider.GetAliases(cwd)
			subCmd := tokens[1]
			for _, a := range toolAliases {
				if a.Name == subCmd {
					if strings.HasPrefix(a.Expansion, "!") {
						return nil
					}
					aliasTokens := Tokenize(a.Expansion)
					if len(aliasTokens) > 0 && aliasTokens[len(aliasTokens)-1] == "" {
						aliasTokens = aliasTokens[:len(aliasTokens)-1]
					}
					if len(aliasTokens) > 0 && aliasTokens[0] == rootCmdName {
						aliasTokens = aliasTokens[1:]
					}
					newTokens := make([]string, 0, len(tokens)-1+len(aliasTokens))
					newTokens = append(newTokens, tokens[0])
					newTokens = append(newTokens, aliasTokens...)
					newTokens = append(newTokens, tokens[2:]...)
					tokens = newTokens
					isAliasExpanded = true
					aliasExpansionEnd = len(aliasTokens)
					expandedPrefix = strings.Join(tokens[:1+aliasExpansionEnd], " ")
					if len(originalTokens) >= 2 {
						originalPrefix = strings.Join(originalTokens[:2], " ")
					}
					break
				}
			}
		}
	}

	if len(tokens) == 1 {
		query := tokens[0]
		results := topLevelSuggestions(query, aliases, abbrs)

		if spec, exists := Registry[query]; exists {
			hasTrailingSpace := query != "" && query[len(query)-1] == ' '

			if hasTrailingSpace {
				partial := ""
				prefix := query

				for _, sub := range spec.Subcommands {
					results = append(results, Suggestion{
						Cmd: strings.TrimSpace(query) + " " + sub.Name, Desc: sub.Description, Icon: query, Priority: sub.Priority,
					})
				}
				if spec.Generator != nil {
					genResults := spec.Generator(tokens, prefix, partial)
					for _, g := range genResults {
						results = append(results, Suggestion{
							Cmd:      strings.TrimSpace(query) + " " + g.Cmd,
							Desc:     g.Desc,
							Icon:     query,
							Priority: g.Priority,
							NoSpace:  g.NoSpace,
							IsFile:   g.IsFile,
						})
					}
				}
			}
		}
		return results
	}

	rootCmdName := tokens[0]
	spec, exists := Registry[rootCmdName]
	partial := tokens[len(tokens)-1]
	logger.Debugf("core lookup tokens: %v, registry exists: %v", tokens, exists)
	if !exists {
		args := tokens[1:]
		if len(args) > 0 && args[len(args)-1] == partial {
			args = args[:len(args)-1]
		}
		if cobSugg := QueryCobraComplete(rootCmdName, args, partial); len(cobSugg) > 0 {
			return cobSugg
		}
		if strings.HasPrefix(partial, "-") {
			return nil
		}
		if nonFileCommands[rootCmdName] {
			return nil
		}
		spec = &Spec{Generator: FileGenerator()}
	}

	aliasWasExpanded := isAliasExpanded || (len(originalTokens) > 0 && len(tokens) > 0 && tokens[0] != originalTokens[0])

	currentSubs, currentOpts, currentGen := spec.Subcommands, spec.Options, spec.Generator
	depth := 1
	rootToken := Token{Value: rootCmdName, Raw: rootCmdName}
	if !aliasWasExpanded && len(parsedTokens) > 0 {
		rootToken = parsedTokens[0]
	}
	subcommandTokens := []Token{rootToken}
	posArgCount := 0
	var activeOptForPartial *Option

	for depth < len(tokens)-1 {
		tok := tokens[depth]
		if tok == "" {
			depth++
			continue
		}

		if strings.HasPrefix(tok, "-") {
			if strings.Contains(tok, "=") {
				depth++
				continue
			}

			opt, _, isAttached := findOptionOrAttached(tok, currentOpts)
			if opt == nil {
				opt, _, isAttached = findOptionOrAttached(tok, spec.Options)
			}

			if isAttached {
				depth++
				continue
			}

			if opt != nil && opt.ConsumesArg() {
				if depth+1 == len(tokens)-1 {
					activeOptForPartial = opt
					depth++
					break
				}
				if opt.OptionalArg && depth+1 < len(tokens)-1 && strings.HasPrefix(tokens[depth+1], "-") {
					depth++
					continue
				}
				depth += 2
				continue
			}

			if opt == nil && depth+1 < len(tokens)-1 {
				nextTok := tokens[depth+1]
				isSub := false
				for _, sub := range currentSubs {
					if sub.Name == nextTok || slices.Contains(sub.Aliases, nextTok) {
						isSub = true
						break
					}
				}
				if !isSub && !strings.HasPrefix(nextTok, "-") {
					depth += 2
					continue
				}
			}

			depth++
			continue
		}

		found := false
		for _, sub := range currentSubs {
			match := sub.Name == tok
			if !match {
				if slices.Contains(sub.Aliases, tok) {
					match = true
				}
			}

			if match {
				currentSubs, currentOpts, currentGen = sub.Subcommands, sub.Options, sub.Generator
				if depth < len(parsedTokens) {
					subcommandTokens = append(subcommandTokens, parsedTokens[depth])
				}
				found = true
				break
			}
		}

		if found {
			depth++
			continue
		}
		// invalid subcommand word typed
		if len(currentSubs) > 0 && (!isAliasExpanded || depth > aliasExpansionEnd) {
			return nil
		}
		posArgCount++
		depth++
		break
	}

	results := []Suggestion{}

	currentLimit := spec.MaxArgs
	tempSubs := spec.Subcommands
	for i := 1; i < len(subcommandTokens); i++ {
		subName := subcommandTokens[i].Value
		for _, sub := range tempSubs {
			if sub.Name == subName {
				currentLimit = sub.MaxArgs
				tempSubs = sub.Subcommands
				break
			}
		}
	}

	for i := depth; i < len(tokens)-1; i++ {
		t := tokens[i]
		if t != "" && !strings.HasPrefix(t, "-") && !strings.Contains(t, "=") {
			posArgCount++
		}
	}

	allowMoreArgs := currentLimit <= 0 || posArgCount < currentLimit

	logger.Debugf("core query tokens: %v (partial: '%s')", tokens, partial)
	logger.Debugf("core depth: %d, posArgCount: %d, limit: %d, allowMore: %v", depth, posArgCount, currentLimit, allowMoreArgs)

	prefixBuilder := strings.Builder{}
	for i, tok := range subcommandTokens {
		if i > 0 {
			prefixBuilder.WriteByte(' ')
		}
		prefixBuilder.WriteString(tok.Raw)
	}
	prefix := prefixBuilder.String()

	linePrefixBuilder := strings.Builder{}
	for i := 0; i < len(tokens)-1; i++ {
		if i > 0 {
			linePrefixBuilder.WriteByte(' ')
		}
		if !aliasWasExpanded && i < len(parsedTokens) {
			linePrefixBuilder.WriteString(parsedTokens[i].Raw)
		} else {
			linePrefixBuilder.WriteString(tokens[i])
		}
	}
	linePrefix := linePrefixBuilder.String()
	rawPartial := parsedTokens[len(parsedTokens)-1].Raw

	attachedOpt, attachedVal, isAttached := findOptionOrAttached(partial, currentOpts)
	if attachedOpt == nil {
		attachedOpt, attachedVal, isAttached = findOptionOrAttached(partial, spec.Options)
	}
	if isAttached && attachedOpt != nil {
		sep := ""
		if strings.Contains(partial, "=") {
			sep = "="
		}
		if attachedOpt.Generator != nil {
			genResults := attachedOpt.Generator(tokens, prefix, attachedVal)
			for _, g := range genResults {
				results = append(results, Suggestion{
					Cmd:      linePrefix + " " + attachedOpt.Name + sep + formatGeneratedArgument(g.Cmd, strings.TrimPrefix(rawPartial, attachedOpt.Name+sep), pctx.QuoteChar),
					Desc:     g.Desc,
					Icon:     rootCmdName,
					Priority: g.Priority,
					NoSpace:  g.NoSpace,
					IsFile:   g.IsFile,
				})
			}
			return results
		}
		if len(attachedOpt.Choices) > 0 {
			for _, choice := range attachedOpt.Choices {
				if attachedVal == "" || HasPrefix(choice, attachedVal) {
					results = append(results, Suggestion{
						Cmd:      linePrefix + " " + attachedOpt.Name + sep + choice,
						Desc:     attachedOpt.Description,
						Icon:     rootCmdName,
						Priority: 90,
					})
				}
			}
			return results
		}
	}

	if activeOptForPartial != nil {
		if activeOptForPartial.Generator != nil {
			genResults := activeOptForPartial.Generator(tokens, prefix, partial)
			for _, g := range genResults {
				results = append(results, Suggestion{
					Cmd:      linePrefix + " " + formatGeneratedArgument(g.Cmd, rawPartial, pctx.QuoteChar),
					Desc:     g.Desc,
					Icon:     rootCmdName,
					Priority: g.Priority,
					NoSpace:  g.NoSpace,
					IsFile:   g.IsFile,
				})
			}
			if !activeOptForPartial.OptionalArg {
				return results
			}
		} else if len(activeOptForPartial.Choices) > 0 {
			for _, choice := range activeOptForPartial.Choices {
				if partial == "" || HasPrefix(choice, partial) {
					results = append(results, Suggestion{
						Cmd:      linePrefix + " " + choice,
						Desc:     activeOptForPartial.Description,
						Icon:     rootCmdName,
						Priority: 90,
					})
				}
			}
			if !activeOptForPartial.OptionalArg {
				return results
			}
		} else if !activeOptForPartial.OptionalArg {
			// option takes argument without choices or generator, suppress fallback file suggestions
			return nil
		}
	}

	if currentGen != nil && allowMoreArgs {
		genPartial := partial
		genLinePrefix := linePrefix

		if partial == "" && len(tokens) >= 3 {
			prevToken := tokens[len(tokens)-2]
			if strings.HasSuffix(prevToken, "/") || strings.HasSuffix(prevToken, "\\") {
				genPartial = prevToken
				lpBuilder := strings.Builder{}
				for i := 0; i < len(tokens)-2; i++ {
					if i > 0 {
						lpBuilder.WriteByte(' ')
					}
					lpBuilder.WriteString(tokens[i])
				}
				genLinePrefix = lpBuilder.String()
			}
		}

		genResults := currentGen(tokens, prefix, genPartial)

		for _, g := range genResults {
			if genPartial != "" && !HasPrefix(g.Cmd, genPartial) && !strings.Contains(g.Cmd, genPartial) {
				continue
			}

			suggested := formatGeneratedArgument(g.Cmd, rawPartial, pctx.QuoteChar)

			// if the suggestion is a full path that includes
			// words already in the command line (multi-word support), we replace
			// the entire argument part by using prefix only
			finalCmd := ""
			if len(tokens) > depth+1 && strings.HasPrefix(g.Cmd, tokens[depth]) {
				finalCmd = prefix + " " + suggested
			} else if genLinePrefix != "" {
				finalCmd = genLinePrefix + " " + suggested
			} else {
				finalCmd = suggested
			}

			newTokens := Tokenize(finalCmd)
			if len(newTokens) > 0 {
				lastToken := newTokens[len(newTokens)-1]
				isDuplicate := false
				for i := 0; i < len(tokens)-1; i++ {
					if tokens[i] == lastToken {
						isDuplicate = true
						break
					}
				}
				if isDuplicate {
					continue
				}
			}

			results = append(results, Suggestion{
				Cmd:      finalCmd,
				Desc:     g.Desc,
				Icon:     rootCmdName,
				Priority: g.Priority,
				NoSpace:  g.NoSpace || pctx.InQuote,
				IsFile:   g.IsFile,
			})
		}
	}

	if allowMoreArgs {
		for _, sub := range currentSubs {
			if partial == "" || HasPrefix(sub.Name, partial) {
				results = append(results, Suggestion{
					Cmd: linePrefix + " " + sub.Name, Desc: sub.Description, Icon: rootCmdName, Priority: sub.Priority,
				})
			}
		}

		if len(subcommandTokens) == 1 {
			if provider := alias.GetProvider(rootCmdName); provider != nil {
				cwd := GetCWD()
				for _, a := range provider.GetAliases(cwd) {
					if partial == "" || HasPrefix(a.Name, partial) {
						priority := 70
						switch a.Scope {
						case "local", "worktree", "command":
							priority = 85
						case "system":
							priority = 65
						}
						results = append(results, Suggestion{
							Cmd:      linePrefix + " " + a.Name,
							Desc:     "Alias for: " + a.Expansion,
							Icon:     rootCmdName,
							Priority: priority,
							Source:   "alias",
						})
					}
				}
			}
		}
	}

	usedOpts := make(map[string]bool)
	for i := 0; i < len(tokens)-1; i++ {
		t := tokens[i]
		if strings.HasPrefix(t, "-") {
			optName := t
			if before, _, ok := strings.Cut(t, "="); ok {
				optName = before
			}
			usedOpts[optName] = true
		}
	}
	if activeOptForPartial != nil {
		usedOpts[activeOptForPartial.Name] = true
	}
	for _, opt := range currentOpts {
		trimmedOpt := strings.TrimLeft(opt.Name, "-")
		if !usedOpts[opt.Name] && (partial == "" || HasPrefix(opt.Name, partial) || HasPrefix(trimmedOpt, partial)) {
			optPriority := opt.Priority
			if optPriority == 0 {
				if strings.HasPrefix(partial, "-") {
					optPriority = 80
				} else {
					optPriority = 10
				}
			}
			if inSubshell && opt.MachineOutput {
				optPriority += 60
			}
			results = append(results, Suggestion{
				Cmd: linePrefix + " " + opt.Name, Desc: opt.Description, Icon: rootCmdName, Priority: optPriority,
			})
			if opt.AllowAttached && partial == opt.Name {
				if opt.Generator != nil {
					genResults := opt.Generator(tokens, prefix, "")
					for _, g := range genResults {
						results = append(results, Suggestion{
							Cmd:      linePrefix + " " + opt.Name + formatGeneratedArgument(g.Cmd, "", 0),
							Desc:     g.Desc,
							Icon:     rootCmdName,
							Priority: optPriority,
							NoSpace:  g.NoSpace,
							IsFile:   g.IsFile,
						})
					}
				} else if len(opt.Choices) > 0 {
					for _, choice := range opt.Choices {
						results = append(results, Suggestion{
							Cmd:      linePrefix + " " + opt.Name + choice,
							Desc:     opt.Description,
							Icon:     rootCmdName,
							Priority: optPriority,
						})
					}
				}
			}
		}
	}

	if isAliasExpanded && expandedPrefix != "" && originalPrefix != "" {
		for i := range results {
			if after, ok := strings.CutPrefix(results[i].Cmd, expandedPrefix); ok {
				results[i].Cmd = originalPrefix + after
			}
		}
	}

	return results
}

func topLevelSuggestions(query string, aliases, abbrs map[string]string) []Suggestion {
	scanExternalCommands()
	results, seen := []Suggestion{}, make(map[string]bool)

	for name, target := range aliases {
		if !seen[name] && (query == "" || HasPrefix(name, query)) {
			results = append(results, Suggestion{
				Cmd: name, Desc: target, Icon: "alias", Source: "alias",
			})
			seen[name] = true
		}
	}

	for name, expansion := range abbrs {
		if !seen[name] && (query == "" || HasPrefix(name, query)) {
			results = append(results, Suggestion{
				Cmd: name, Desc: expansion, Icon: "abbr", Source: "abbr",
			})
			seen[name] = true
		}
	}

	for name, spec := range Registry {
		if seen[name] {
			continue
		}
		match := false
		if query == "" || HasPrefix(name, query) {
			match = true
		} else {
			for _, a := range spec.Aliases {
				if HasPrefix(a, query) {
					match = true
					break
				}
			}
		}
		if match {
			icon := spec.Icon
			if icon == "" {
				icon = name
			}
			results = append(results, Suggestion{Cmd: name, Desc: spec.Description, Icon: icon})
			seen[name] = true
		}
	}

	for name := range pathCmds {
		if !seen[name] && (query == "" || HasPrefix(name, query)) {
			results = append(results, Suggestion{
				Cmd: name, Desc: "system command", Icon: "system",
			})
		}
	}

	return results
}
