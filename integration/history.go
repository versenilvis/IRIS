package integration

import (
	"bufio"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/versenilvis/fuzzy"
	"github.com/versenilvis/iris/integration/shell"
	"github.com/versenilvis/iris/internal/config"
	_ "modernc.org/sqlite"
)

type historyEntry struct {
	cmd      string
	lastUsed int64
}

var (
	sessionHistory   []historyEntry
	sessionHistoryMu sync.Mutex

	historyCache   []string
	historyResults map[string]HistResult
	searcherCache  *fuzzy.Searcher
	mu             sync.Mutex
	lastModTime    int64
	lastHistFile   string

	atuinCmds     []historyEntry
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

	entry := historyEntry{cmd: cmd, lastUsed: time.Now().Unix()}
	if n := len(sessionHistory); n > 0 && sessionHistory[n-1].cmd == cmd {
		sessionHistory[n-1] = entry
	} else {
		sessionHistory = append(sessionHistory, entry)
	}
	historyCache = nil // invalidate to merge session history on next search
}

type HistResult struct {
	ID           int
	Cmd          string
	FuzzyScore   int
	Source       string
	Tier         int
	LastUsedUnix int64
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

func loadAtuinCmds() ([]historyEntry, error) {
	dbPath, err := config.AtuinDBPath()
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rows, err := db.QueryContext(context.Background(), `SELECT command, timestamp FROM history WHERE deleted_at IS NULL ORDER BY timestamp DESC LIMIT 10000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool)
	var cmds []historyEntry
	for rows.Next() {
		var cmd string
		var timestamp int64
		if err := rows.Scan(&cmd, &timestamp); err != nil {
			continue
		}
		cmd = normalizeHistoryCommand(cmd)
		if cmd != "" && !seen[cmd] {
			seen[cmd] = true
			cmds = append(cmds, historyEntry{cmd, timestamp / int64(time.Second)})
		}
	}
	slices.Reverse(cmds)
	return cmds, rows.Err()
}

var fishHistoryEscapes = strings.NewReplacer(`\\`, `\`, `\n`, "\n")

func readShellHistory(scanner *bufio.Scanner, name string) []historyEntry {
	var entries []historyEntry
	var timestamp int64
	for scanner.Scan() {
		line := scanner.Text()
		cmd := line
		switch name {
		case "zsh":
			if header, ok := strings.CutPrefix(line, ": "); ok {
				meta, body, found := strings.Cut(header, ";")
				seconds, _, extended := strings.Cut(meta, ":")
				if found && extended {
					timestamp, _ = strconv.ParseInt(seconds, 10, 64)
					cmd = body
				}
			}
			cmd = zshHistoryEntry(scanner, cmd)
		case "bash":
			if seconds, ok := strings.CutPrefix(line, "#"); ok {
				if value, err := strconv.ParseInt(seconds, 10, 64); err == nil {
					timestamp = value
					continue
				}
			}
		case "fish":
			if body, ok := strings.CutPrefix(line, "- cmd: "); ok {
				cmd = fishHistoryEscapes.Replace(body)
			} else {
				if seconds, ok := strings.CutPrefix(line, "  when: "); ok && len(entries) > 0 {
					entries[len(entries)-1].lastUsed, _ = strconv.ParseInt(seconds, 10, 64)
				}
				continue
			}
		}
		if strings.TrimSpace(cmd) != "" {
			entries = append(entries, historyEntry{normalizeHistoryCommand(cmd), timestamp})
		}
		timestamp = 0
	}
	return entries
}

func zshHistoryEntry(scanner *bufio.Scanner, line string) string {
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

// Some shells store only command text. Fill missing times once per cache rebuild
// without adding commands from other directories or changing the shell's order.
func fillHistoryTimes(results map[string]HistResult) {
	path, err := config.HistoryDBPath()
	if err != nil {
		return
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	rows, err := db.QueryContext(ctx, "SELECT cmd, MAX(unixepoch(last_used)) FROM history_entries GROUP BY cmd")
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var cmd string
		var lastUsed int64
		if err := rows.Scan(&cmd, &lastUsed); err != nil {
			continue
		}
		if item, ok := results[cmd]; ok && item.LastUsedUnix == 0 {
			item.LastUsedUnix = lastUsed
			results[cmd] = item
		}
	}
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

		var allCmds []historyEntry
		if file != nil && (atuinMode != 1 || len(atuinCmds) == 0) {
			scanner := bufio.NewScanner(file)
			scanner.Buffer(nil, 4*1024*1024)
			allCmds = readShellHistory(scanner, shellName)
			if err := scanner.Err(); err != nil {
				return nil, err
			}
		}

		historyCache = nil
		historyResults = make(map[string]HistResult)
		currentID := len(sessionHistory) + len(allCmds)
		if atuinMode > 0 {
			currentID += len(atuinCmds)
		}
		addEntries := func(entries []historyEntry, source string) {
			for _, entry := range slices.Backward(entries) {
				if prev, ok := historyResults[entry.cmd]; ok {
					prev.LastUsedUnix = max(prev.LastUsedUnix, entry.lastUsed)
					if source == "atuin" {
						prev.Source = "atuin"
					}
					historyResults[entry.cmd] = prev
					continue
				}
				historyCache = append(historyCache, entry.cmd)
				historyResults[entry.cmd] = HistResult{ID: currentID, Cmd: entry.cmd, Source: source, LastUsedUnix: entry.lastUsed}
				currentID--
			}
		}
		sessionHistoryMu.Lock()
		addEntries(sessionHistory, "session")
		sessionHistoryMu.Unlock()
		if atuinMode > 0 {
			addEntries(atuinCmds, "atuin")
		}
		addEntries(allCmds, "history")
		for _, result := range historyResults {
			if result.LastUsedUnix == 0 {
				fillHistoryTimes(historyResults)
				break
			}
		}

		searcherCache = fuzzy.NewPlainSearcher(historyCache)
	}

	if query == "" {
		var results []HistResult
		limit := min(len(historyCache), 100)

		for i := range limit {
			cmd := historyCache[i]
			results = append(results, historyResults[cmd])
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
			result := historyResults[cmd]
			result.FuzzyScore = 10000
			results = append(results, result)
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
			result := historyResults[m.Str]
			result.FuzzyScore = m.Score
			results = append(results, result)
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
				result := historyResults[cmd]
				result.FuzzyScore = 10000
				results = append(results, result)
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
