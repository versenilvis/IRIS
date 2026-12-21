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
	"github.com/versenilvis/iris/internal/logger"
	"github.com/versenilvis/iris/internal/scoring"
	_ "modernc.org/sqlite"
)

const menuLimit = 100

var (
	historyPartial   bool
	warming          chan struct{}
	historyStore     *scoring.FrecencyStore
	historyCursor    int64
	shellPosition    shellCursor
	nextVersionCheck time.Time
	importPending    bool
	sessionHistory   []scoring.HistoryEntry
	sessionHistoryMu sync.Mutex

	historyCache *historyIndex
	mu           sync.Mutex
	lastModTime  int64
	lastHistFile string

	atuinCmds     []scoring.HistoryEntry
	atuinLastMod  int64
	lastAtuinMode int = -1
)

func SetHistoryStore(store *scoring.FrecencyStore) {
	mu.Lock()
	defer mu.Unlock()
	historyStore = store
	warming = nil
	historyCache = nil
	historyPartial = false
	historyCursor = 0
	shellPosition = shellCursor{}
	nextVersionCheck = time.Time{}
	importPending = true
}

func RecordSessionCommand(cmd string) {
	StartCommand(cmd, nil)
}

type PendingCommand struct {
	store *scoring.FrecencyStore
	start time.Time
	ready chan struct{}
	id    int64
}

func (p *PendingCommand) Finish(code int, after func()) {
	if p == nil {
		return
	}
	elapsed := time.Since(p.start)
	go func() {
		<-p.ready
		if after != nil {
			defer after()
		}
		if p.id == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := p.store.FinishExecution(ctx, p.id, elapsed, code); err != nil {
			logger.Warnf("Cannot finish history event: %v", err)
		}
	}()
}

func StartCommand(cmd string, run func() scoring.Execution) *PendingCommand {
	if strings.TrimSpace(cmd) == "" {
		return nil
	}
	cmd = normalizeHistoryCommand(cmd)
	mu.Lock()
	defer mu.Unlock()

	start := time.Now()
	entry := scoring.HistoryEntry{Cmd: cmd, RanAtNS: start.UnixNano()}
	var pending *PendingCommand
	if historyStore != nil {
		pending = &PendingCommand{store: historyStore, start: start, ready: make(chan struct{})}
		pending.persist(entry, run)
	}
	if historyStore != nil && historyCache != nil && lastAtuinMode == 0 {
		historyCache.place(cmd, entry.RanAtNS, "session", historyPartial)
	} else {
		historyCache = nil
	}

	sessionHistoryMu.Lock()
	defer sessionHistoryMu.Unlock()

	if len(sessionHistory) > 0 && sessionHistory[len(sessionHistory)-1].Cmd == cmd {
		sessionHistory[len(sessionHistory)-1] = entry
		return pending
	}
	sessionHistory = append(sessionHistory, entry)
	return pending
}

func (p *PendingCommand) persist(entry scoring.HistoryEntry, run func() scoring.Execution) {
	// SQLite can stay in its busy handler after a context deadline. Let a
	// contended write finish without holding Enter behind another terminal.

	go func() {
		defer close(p.ready)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var err error
		if run != nil {
			p.id, err = p.store.StartExecution(ctx, entry, run())
		} else {
			err = p.store.RecordHistory(ctx, entry.Cmd)
		}
		if err != nil {
			logger.Warnf("Cannot persist history: %v", err)
		}
	}()
	select {
	case <-p.ready:
	case <-time.After(10 * time.Millisecond):
	}
}

type HistResult struct {
	LastUsedUnix int64
	ID           int
	Cmd          string
	FuzzyScore   int
	Source       string
	Tier         int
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

func loadAtuinCmds() ([]scoring.HistoryEntry, error) {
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
	var cmds []scoring.HistoryEntry
	for rows.Next() {
		var entry scoring.HistoryEntry
		if err := rows.Scan(&entry.Cmd, &entry.RanAtNS); err != nil {
			continue
		}
		entry.Cmd = normalizeHistoryCommand(entry.Cmd)
		if entry.Cmd != "" && !seen[entry.Cmd] {
			seen[entry.Cmd] = true
			cmds = append(cmds, entry)
		}
	}
	// reverse array to be oldest-first
	for i, j := 0, len(cmds)-1; i < j; i, j = i+1, j-1 {
		cmds[i], cmds[j] = cmds[j], cmds[i]
	}
	return cmds, rows.Err()
}

var fishHistoryEscapes = strings.NewReplacer(`\\`, `\`, `\n`, "\n")

func readShellHistory(scanner *bufio.Scanner, name string) []scoring.HistoryEntry {
	var entries []scoring.HistoryEntry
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
					when, _ := strconv.ParseInt(seconds, 10, 64)
					entries[len(entries)-1].RanAtNS = when * int64(time.Second)
				}
				continue
			}
		}
		if strings.TrimSpace(cmd) != "" {
			entries = append(entries, scoring.HistoryEntry{Cmd: normalizeHistoryCommand(cmd), RanAtNS: timestamp * int64(time.Second)})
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
	for strings.HasSuffix(line, "\\") {
		if !scanner.Scan() {
			return ""
		}
		entry.WriteString(line[:len(line)-1])
		entry.WriteByte('\n')
		line = scanner.Text()
	}
	entry.WriteString(line)
	return entry.String()
}

func shellHistory(path, name string) ([]scoring.HistoryEntry, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(nil, 4*1024*1024)
	entries := readShellHistory(scanner, name)
	return entries, scanner.Err()
}

func loadHistory(ctx context.Context, path, name string, recent bool) ([]scoring.HistoryEntry, error) {
	historyPartial = false
	if historyStore == nil {
		entries, err := shellHistory(path, name)
		slices.Reverse(entries)
		return entries, err
	}
	var fallback []scoring.HistoryEntry
	if importPending {
		entries, err := importShell(ctx, path, name)
		if err != nil {
			logger.Warnf("Cannot import shell history: %v", err)
			slices.Reverse(entries)
			fallback = entries
		}
	}
	limit := -1
	if recent && len(fallback) == 0 && len(sessionHistory) == 0 {
		limit = menuLimit
	}
	// Read the cursor first so a concurrent insert can never be skipped.
	var err error
	historyCursor, err = historyStore.HistoryCursor(ctx)
	if err == nil {
		var stored []scoring.HistoryEntry
		stored, err = historyStore.RecentHistory(ctx, limit)
		if err == nil {
			historyPartial = len(stored) == limit
			return append(stored, fallback...), nil
		}
	}
	logger.Warnf("Cannot load IRIS history: %v", err)
	entries, readErr := shellHistory(path, name)
	slices.Reverse(entries)
	return entries, readErr
}

func importShell(ctx context.Context, path, name string) ([]scoring.HistoryEntry, error) {
	if shellPosition.info == nil && historyCache == nil {
		shellPosition.ShellOffset = historyStore.ShellOffset(ctx, path, name)
	}
	entries, next, err := shellDelta(path, name, shellPosition)
	if err != nil {
		return nil, err
	}
	if historyCache != nil {
		entries = slices.DeleteFunc(entries, func(e scoring.HistoryEntry) bool { return historyCache.meta[e.Cmd].source == "session" })
	}
	var checkpoint *scoring.ShellOffset
	changed := next.Size != shellPosition.Size || next.Modified != shellPosition.Modified || next.FileID != shellPosition.FileID
	if next.info != nil && changed && (len(entries) > 0 || shellPosition.info == nil) {
		checkpoint = &next.ShellOffset
	}
	if err = historyStore.ImportShellHistory(ctx, entries, path, name, checkpoint); err != nil {
		return entries, err
	}
	shellPosition = next
	importPending = false
	return nil, nil
}

type historyMeta struct {
	source  string
	ranAtNS int64
}

type historyIndex struct {
	commands []string
	meta     map[string]historyMeta
	ids      map[string]int
	searcher *fuzzy.Searcher
}

func (idx *historyIndex) result(cmd string, score int) HistResult {
	meta := idx.meta[cmd]
	return HistResult{
		ID:           idx.ids[cmd],
		Cmd:          cmd,
		FuzzyScore:   score,
		Source:       meta.source,
		LastUsedUnix: meta.ranAtNS / int64(time.Second),
	}
}

func newHistoryIndex(entries, session, atuin []scoring.HistoryEntry, atuinMode int, persistent bool) *historyIndex {
	idx := &historyIndex{
		commands: make([]string, 0, len(entries)),
		meta:     make(map[string]historyMeta, len(entries)),
		ids:      make(map[string]int, len(entries)),
	}
	add := func(entry scoring.HistoryEntry, source string) {
		meta, ok := idx.meta[entry.Cmd]
		if !ok {
			idx.commands = append(idx.commands, entry.Cmd)
			meta.source = source
		}
		if source == "atuin" {
			meta.source = source
		}
		meta.ranAtNS = max(meta.ranAtNS, entry.RanAtNS)
		idx.meta[entry.Cmd] = meta
	}

	// A persisted session command keeps its database position across terminals.
	var persisted map[string]bool
	if persistent && atuinMode == 0 && len(session) > 0 {
		persisted = make(map[string]bool, len(session))
		for _, entry := range session {
			persisted[entry.Cmd] = false
		}
		for _, entry := range entries {
			if _, ok := persisted[entry.Cmd]; ok {
				persisted[entry.Cmd] = true
			}
		}
	}
	for _, entry := range slices.Backward(session) {
		if !persisted[entry.Cmd] {
			add(entry, "session")
		}
	}
	if atuinMode > 0 {
		for _, entry := range slices.Backward(atuin) {
			add(entry, "atuin")
		}
	}
	for _, entry := range entries {
		source := "history"
		if persisted[entry.Cmd] {
			source = "session"
		}
		add(entry, source)
	}
	for i, cmd := range idx.commands {
		idx.ids[cmd] = len(idx.commands) - i
	}
	return idx
}

func WarmHistorySearch() {
	mu.Lock()
	if !historyPartial || historyStore == nil || warming != nil || len(sessionHistory) != 0 {
		mu.Unlock()
		return
	}
	store, cursor := historyStore, historyCursor
	done := make(chan struct{})
	warming = done
	mu.Unlock()

	// Build the full index without blocking navigation through recent commands.
	entries, err := store.History(context.Background())
	var idx *historyIndex
	if err == nil {
		idx = newHistoryIndex(entries, nil, nil, 0, true)
		idx.searcher = fuzzy.NewPlainSearcher(idx.commands)
	}
	mu.Lock()
	defer mu.Unlock()
	defer close(done)
	if warming != done {
		return
	}
	warming = nil
	if err != nil || !historyPartial || historyCursor != cursor || len(sessionHistory) != 0 {
		return
	}
	historyCache = idx
	historyPartial = false
}

func SearchHistory(query string, aliases map[string]string) ([]HistResult, error) {
	mu.Lock()
	if query != "" && warming != nil {
		done := warming
		mu.Unlock()
		<-done
		mu.Lock()
	}
	defer mu.Unlock()

	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		return nil, homeErr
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
		shellPosition = shellCursor{}
		importPending = true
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

	atuinOnly := atuinMode == 1 && len(atuinCmds) > 0
	ctx := context.Background()
	changed := false
	if info, err := os.Stat(histFile); err == nil {
		changed = info.ModTime().UnixNano() != lastModTime
		if prev := shellPosition.info; prev != nil {
			changed = changed || info.Size() != prev.Size() || !os.SameFile(info, prev)
		}
		lastModTime = info.ModTime().UnixNano()
	} else if os.IsNotExist(err) {
		shellPosition = shellCursor{}
		lastModTime = 0
	}
	if changed {
		importPending = true
		if historyStore == nil || atuinMode != 0 {
			historyCache = nil
		}
	}
	if historyPartial && query != "" {
		historyCache = nil
	}
	if historyStore != nil && !atuinOnly && historyCache != nil {
		if atuinMode == 0 && importPending {
			if _, err := importShell(ctx, histFile, shellName); err == nil {
				changed = true
			}
		}
		if changed || query == "" || time.Now().After(nextVersionCheck) {
			nextVersionCheck = time.Now().Add(250 * time.Millisecond)
			if atuinMode == 0 {
				if err := syncHistory(ctx); err != nil {
					nextVersionCheck = time.Time{}
				}
			} else if id, err := historyStore.HistoryCursor(ctx); err == nil && id != historyCursor {
				historyCache = nil
			}
		}
	}
	if historyCache == nil {
		var entries []scoring.HistoryEntry
		var err error
		if !atuinOnly {
			entries, err = loadHistory(ctx, histFile, shellName, query == "" && atuinMode == 0)
			if err != nil {
				return nil, err
			}
		}

		sessionHistoryMu.Lock()
		historyCache = newHistoryIndex(entries, sessionHistory, atuinCmds, atuinMode, historyStore != nil)
		sessionHistoryMu.Unlock()

	}

	if query == "" {
		var results []HistResult
		limit := min(len(historyCache.commands), menuLimit)

		for i := range limit {
			cmd := historyCache.commands[i]
			results = append(results, historyCache.result(cmd, 0))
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

		// extract pure substring matches (all words present) based strictly on recency order (historyCache.commands is newest-first)
		// this ensures that long commands with exact substrings are never truncated by the fuzzy searcher's limit
		strictMatches := 0
		words := strings.Fields(qLow)
		if len(words) == 0 {
			words = []string{qLow}
		}

		for _, cmd := range historyCache.commands {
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
			results = append(results, historyCache.result(cmd, 10000))
			strictMatches++
			if strictMatches >= 200 {
				break
			}
		}

		if historyCache.searcher == nil {
			historyCache.searcher = fuzzy.NewPlainSearcher(historyCache.commands)
		}
		matches := historyCache.searcher.SearchWithScores(q, &fuzzy.SearchOptions{Limit: 1000})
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
			results = append(results, historyCache.result(m.Str, m.Score))
		}
	}

	addAliasMatches := func(altQ string) {
		altQLow := strings.ToLower(strings.TrimSpace(altQ))
		if altQLow == "" {
			return
		}
		for _, cmd := range historyCache.commands {
			if seenCmds[cmd] {
				continue
			}
			cmdLow := strings.ToLower(cmd)
			if cmdLow == altQLow || strings.HasPrefix(cmdLow, altQLow+" ") || (strings.Contains(altQLow, " ") && strings.HasPrefix(cmdLow, altQLow)) {
				seenCmds[cmd] = true
				results = append(results, historyCache.result(cmd, 10000))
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
