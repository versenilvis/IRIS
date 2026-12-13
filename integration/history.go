package integration

import (
	"bufio"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/versenilvis/fuzzy"
	"github.com/versenilvis/iris/integration/shell"
	"github.com/versenilvis/iris/internal/config"
	_ "modernc.org/sqlite"
)

var (
	sessionHistory   []string
	sessionHistoryMu sync.Mutex

	historyCache   []string
	idMapCache     map[string]int
	sourceMapCache map[string]string
	searcherCache  *fuzzy.Searcher
	mu             sync.Mutex
	lastModTime    int64
	lastHistFile   string

	atuinCmds     []string
	atuinLastMod  int64
	lastAtuinMode int = -1
)

func RecordSessionCommand(cmd string) {
	if strings.TrimSpace(cmd) == "" {
		return
	}
	cmd = normalizeHistoryCommand(cmd)
	mu.Lock()
	defer mu.Unlock()

	sessionHistoryMu.Lock()
	defer sessionHistoryMu.Unlock()

	if len(sessionHistory) > 0 && sessionHistory[len(sessionHistory)-1] == cmd {
		return
	}
	sessionHistory = append(sessionHistory, cmd)
	historyCache = nil // invalidate to merge session history on next search
}

type HistResult struct {
	ID         int
	Cmd        string
	FuzzyScore int
	Source     string
	Tier       int
}

func init() {
	idMapCache = make(map[string]int)
	sourceMapCache = make(map[string]string)
}

func normalizeHistoryCommand(s string) string {
	// Preserve spaces on the last command line, including escaped trailing spaces.
	end := len(strings.TrimRight(s, " \t\r\n"))
	if i := strings.IndexAny(s[end:], "\r\n"); i >= 0 {
		s = s[:end+i]
	}

	if utf8.ValidString(s) {
		return s
	}
	var result strings.Builder
	for _, r := range s {
		if r == utf8.RuneError {
			result.WriteRune('�')
		} else {
			result.WriteRune(r)
		}
	}
	return result.String()
}

func loadAtuinCmds() ([]string, error) {
	dbPath, err := config.AtuinDBPath()
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rows, err := db.QueryContext(context.Background(), `SELECT command FROM history WHERE deleted_at IS NULL ORDER BY timestamp DESC LIMIT 10000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool)
	var cmds []string
	for rows.Next() {
		var cmd string
		if err := rows.Scan(&cmd); err != nil {
			continue
		}
		cmd = normalizeHistoryCommand(cmd)
		if cmd != "" && !seen[cmd] {
			seen[cmd] = true
			cmds = append(cmds, cmd)
		}
	}
	// reverse array to be oldest-first
	for i, j := 0, len(cmds)-1; i < j; i, j = i+1, j-1 {
		cmds[i], cmds[j] = cmds[j], cmds[i]
	}
	return cmds, rows.Err()
}

var fishHistoryEscapes = strings.NewReplacer(`\\`, `\`, `\n`, "\n")

func zshHistoryEntry(scanner *bufio.Scanner, line string) string {
	if strings.HasPrefix(line, ": ") {
		if _, command, ok := strings.Cut(line, ";"); ok {
			line = command
		}
	}
	if !strings.HasSuffix(line, "\\") {
		return line
	}
	// Zsh adds one backslash for each embedded newline, even after a literal backslash.
	var entry strings.Builder
	for strings.HasSuffix(line, "\\") && scanner.Scan() {
		entry.WriteString(line[:len(line)-1])
		entry.WriteByte('\n')
		line = scanner.Text()
	}
	entry.WriteString(line)
	return entry.String()
}

func SearchHistory(query string, aliases map[string]string) ([]HistResult, error) {
	mu.Lock()
	defer mu.Unlock()

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	shellName := "bash"
	if cur := shell.GetCurrent(); cur != nil {
		shellName = cur.GetName()
	}

	var histFile string
	if envHist := os.Getenv("HISTFILE"); envHist != "" {
		histFile = envHist
	} else {
		switch shellName {
		case "zsh":
			histFile = filepath.Join(shell.GetZshConfigDir(), ".zsh_history")
		case "fish":
			histFile = filepath.Join(shell.GetFishDataDir(), "fish_history")
		default:
			histFile = filepath.Join(home, ".bash_history")
		}
	}

	if histFile != lastHistFile {
		historyCache = nil
		idMapCache = make(map[string]int)
		lastModTime = 0
		lastHistFile = histFile
	}

	atuinMode := config.Get().Core.Atuin
	if lastAtuinMode != -1 && atuinMode != lastAtuinMode {
		historyCache = nil
	}
	lastAtuinMode = atuinMode

	if atuinMode > 0 {
		dbPath, _ := config.AtuinDBPath()
		if info, err := os.Stat(dbPath); err == nil {
			mod := info.ModTime().UnixNano()
			if mod != atuinLastMod {
				atuinLastMod = mod
				atuinCmds = nil
				historyCache = nil
			}
		}
		if atuinCmds == nil {
			atuinCmds, _ = loadAtuinCmds()
		}
	}

	if info, err := os.Stat(histFile); err == nil {
		if info.ModTime().UnixNano() > lastModTime {
			historyCache = nil // force reload
			idMapCache = make(map[string]int)
			lastModTime = info.ModTime().UnixNano()
		}
	}

	// lazy load history if cache is empty
	if len(historyCache) == 0 {
		file, err := os.Open(histFile)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if file != nil {
			defer func() { _ = file.Close() }()
		}

		var allCmds []string
		if atuinMode == 1 && len(atuinCmds) > 0 {
			// atuin only — prepend newest-first so the merge loop below works
			allCmds = atuinCmds
		} else {
			if file != nil {
				scanner := bufio.NewScanner(file)
				scanner.Buffer(nil, 4*1024*1024)
				for scanner.Scan() {
					line := scanner.Text()
					cmd := line

					if shellName == "zsh" {
						cmd = zshHistoryEntry(scanner, line)
					} else if shellName == "bash" {
						if strings.HasPrefix(line, "#") && len(line) > 1 {
							isTimestamp := true
							for _, c := range line[1:] {
								if c < '0' || c > '9' {
									isTimestamp = false
									break
								}
							}
							if isTimestamp {
								continue
							}
						}
					} else if shellName == "fish" {
						if after, ok := strings.CutPrefix(line, "- cmd: "); ok {
							cmd = fishHistoryEscapes.Replace(after)
						} else {
							continue
						}
					}

					if strings.TrimSpace(cmd) != "" {
						cmd = normalizeHistoryCommand(cmd)
						allCmds = append(allCmds, cmd)
					}
				}
				if scanner.Err() != nil {
					_ = scanner.Err()
				}
			}
			// mode 2: append atuin (newer, higher priority) after shell file
			if atuinMode == 2 && len(atuinCmds) > 0 {
				allCmds = append(allCmds, atuinCmds...)
			}
		}

		// build historyCache backwards so newest commands come first
		seen := make(map[string]bool)
		atuinSeen := make(map[string]bool)
		for _, c := range atuinCmds {
			atuinSeen[c] = true
		}

		historyCache = nil
		idMapCache = make(map[string]int)
		sourceMapCache = make(map[string]string)

		currentID := len(sessionHistory) + len(allCmds)

		sessionHistoryMu.Lock()
		for _, cmd := range slices.Backward(sessionHistory) {

			if !seen[cmd] {
				historyCache = append(historyCache, cmd)
				seen[cmd] = true
				idMapCache[cmd] = currentID
				if atuinSeen[cmd] {
					sourceMapCache[cmd] = "atuin"
				} else {
					sourceMapCache[cmd] = "session"
				}
				currentID--
			}
		}
		sessionHistoryMu.Unlock()

		for _, cmd := range slices.Backward(allCmds) {

			if !seen[cmd] {
				historyCache = append(historyCache, cmd)
				seen[cmd] = true
				idMapCache[cmd] = currentID
				if atuinSeen[cmd] {
					sourceMapCache[cmd] = "atuin"
				} else {
					sourceMapCache[cmd] = "history"
				}
				currentID--
			}
		}

		searcherCache = fuzzy.NewPlainSearcher(historyCache)
	}

	if query == "" {
		var results []HistResult
		limit := min(len(historyCache), 100)

		for i := range limit {
			cmd := historyCache[i]
			results = append(results, HistResult{
				ID:     idMapCache[cmd],
				Cmd:    cmd,
				Source: sourceMapCache[cmd],
			})
		}
		return results, nil
	}

	var alternativeQueries []string
	for name, target := range aliases {
		if target != "" {
			qLow := strings.ToLower(query)
			tLow := strings.ToLower(target)
			nLow := strings.ToLower(name)

			if qLow == tLow {
				alternativeQueries = append(alternativeQueries, name)
			} else if strings.HasPrefix(qLow, tLow+" ") {
				suffix := query[len(target):]
				alternativeQueries = append(alternativeQueries, name+suffix)
			}

			if qLow == nLow {
				alternativeQueries = append(alternativeQueries, target)
			} else if strings.HasPrefix(qLow, nLow+" ") {
				suffix := query[len(name):]
				alternativeQueries = append(alternativeQueries, target+suffix)
			}
		}
	}

	var results []HistResult
	seenCmds := make(map[string]bool)

	addMatches := func(q string) {
		qLow := strings.ToLower(q)

		// extract pure substring matches (all words present) based strictly on recency order (historyCache is newest-first)
		// this ensures that long commands with exact substrings are never truncated by the fuzzy searcher's limit
		strictMatches := 0
		words := strings.Fields(qLow)
		if len(words) == 0 {
			words = []string{qLow}
		}

		for _, cmd := range historyCache {
			if seenCmds[cmd] {
				continue
			}

			cmdLow := strings.ToLower(cmd)
			matchAll := true
			for _, w := range words {
				if !strings.Contains(cmdLow, w) {
					matchAll = false
					break
				}
			}

			if !matchAll {
				continue
			}

			seenCmds[cmd] = true
			results = append(results, HistResult{
				ID:         idMapCache[cmd],
				Cmd:        cmd,
				FuzzyScore: 10000,
				Source:     sourceMapCache[cmd],
			})
			strictMatches++
			if strictMatches >= 200 {
				break
			}
		}

		matches := searcherCache.SearchWithScores(q, &fuzzy.SearchOptions{Limit: 1000})
		for _, m := range matches {
			if seenCmds[m.Str] {
				continue
			}

			// filter out extremely weak fuzzy matches (e.g. random garbage typing that
			// loosely matches across a very long command)
			if len(q) > 0 && m.Score/len(q) < 150 {
				continue
			}

			seenCmds[m.Str] = true
			results = append(results, HistResult{
				ID:         idMapCache[m.Str],
				Cmd:        m.Str,
				FuzzyScore: m.Score,
				Source:     sourceMapCache[m.Str],
			})
		}
	}

	addAliasMatches := func(altQ string) {
		altQLow := strings.ToLower(strings.TrimSpace(altQ))
		if altQLow == "" {
			return
		}
		for _, cmd := range historyCache {
			if seenCmds[cmd] {
				continue
			}
			cmdLow := strings.ToLower(cmd)
			if cmdLow == altQLow || strings.HasPrefix(cmdLow, altQLow+" ") || (strings.Contains(altQLow, " ") && strings.HasPrefix(cmdLow, altQLow)) {
				seenCmds[cmd] = true
				results = append(results, HistResult{
					ID:         idMapCache[cmd],
					Cmd:        cmd,
					FuzzyScore: 10000,
					Source:     sourceMapCache[cmd],
				})
			}
		}
	}

	addMatches(query)
	for _, altQ := range alternativeQueries {
		addAliasMatches(altQ)
	}

	for i := range results {
		results[i].Tier = getHistoryTier(results[i].Cmd, query, alternativeQueries)
	}

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Tier != results[j].Tier {
			return results[i].Tier < results[j].Tier
		}

		if results[i].Tier == 7 && results[i].FuzzyScore != results[j].FuzzyScore {
			return results[i].FuzzyScore > results[j].FuzzyScore
		}

		return results[i].ID > results[j].ID
	})

	return results, nil
}

func getHistoryTier(cmd, query string, alternativeQueries []string) int {
	cmdLow := strings.ToLower(strings.TrimSpace(cmd))
	qLow := strings.ToLower(strings.TrimSpace(query))
	if qLow == "" {
		return 1
	}

	// tier 1: exact match
	if cmdLow == qLow {
		return 1
	}

	// tier 2: command prefix match
	if strings.HasPrefix(cmdLow, qLow+" ") || (strings.Contains(qLow, " ") && strings.HasPrefix(cmdLow, qLow)) {
		return 2
	}

	bestTier := 7

	// tier 3: command line starts with query token (e.g. typing "gi" when command is "git")
	if strings.HasPrefix(cmdLow, qLow) {
		bestTier = 3
	}

	// check alias matches: alias command starts with altQ
	for _, altQ := range alternativeQueries {
		altLow := strings.ToLower(strings.TrimSpace(altQ))
		if altLow == "" {
			continue
		}
		if cmdLow == altLow {
			if 2 < bestTier {
				bestTier = 2
			}
		} else if strings.HasPrefix(cmdLow, altLow+" ") || (strings.Contains(altLow, " ") && strings.HasPrefix(cmdLow, altLow)) {
			if 3 < bestTier {
				bestTier = 3
			}
		}
	}

	if bestTier <= 3 {
		return bestTier
	}

	// tier 4: exact word boundary match inside command (e.g. "sudo git status", "z git")
	if strings.Contains(cmdLow, " "+qLow+" ") || strings.HasSuffix(cmdLow, " "+qLow) {
		return 4
	}

	// tier 5: token prefix match inside command (e.g. "go get github.com/...", "sudo gitkraken")
	if strings.Contains(cmdLow, " "+qLow) {
		return 5
	}

	// tier 6: arbitrary substring match inside words
	words := strings.Fields(qLow)
	allWordsPresent := true
	for _, w := range words {
		if !strings.Contains(cmdLow, w) {
			allWordsPresent = false
			break
		}
	}
	if allWordsPresent {
		return 6
	}

	// tier 7: fuzzy match
	return 7
}
