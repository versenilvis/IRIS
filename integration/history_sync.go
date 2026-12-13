package integration

import (
	"bufio"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"slices"
	"sort"
	"time"

	"github.com/versenilvis/iris/internal/scoring"
)

type shellCursor struct {
	info os.FileInfo
	tail [32]byte
}

func shellTail(f *os.File, size int64) ([32]byte, bool, error) {
	var buf [4096]byte
	n := min(size, int64(len(buf)))
	if _, err := f.ReadAt(buf[:n], size-n); err != nil {
		return [32]byte{}, false, err
	}
	return sha256.Sum256(buf[:n]), n > 0 && buf[n-1] == '\n' && (n < 2 || buf[n-2] != '\\'), nil
}

func shellDelta(path, name string, prev shellCursor) ([]scoring.HistoryEntry, shellCursor, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, shellCursor{}, nil
	}
	if err != nil {
		return nil, prev, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, prev, err
	}
	var offset int64
	// A shell can truncate and rewrite the same inode between two checks.
	if prev.info != nil && os.SameFile(prev.info, info) && info.Size() > prev.info.Size() {
		tail, complete, e := shellTail(f, prev.info.Size())
		if e == nil && complete && tail == prev.tail {
			offset = prev.info.Size()
		}
	}
	tail, _, err := shellTail(f, info.Size())
	if err != nil {
		return nil, prev, err
	}
	scanner := bufio.NewScanner(io.NewSectionReader(f, offset, info.Size()-offset))
	scanner.Buffer(nil, 4*1024*1024)
	entries := readShellHistory(scanner, name)
	return entries, shellCursor{info, tail}, scanner.Err()
}

func syncHistory(ctx context.Context) error {
	check, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer cancel()
	changes, last, err := historyStore.HistoryChanges(check, historyCursor)
	if err != nil {
		return err
	}
	if len(changes) > 100 {
		historyCache = nil
		return nil
	}
	for _, e := range changes {
		source := sourceMapCache[e.Cmd]
		if source == "" {
			source = "history"
		}
		placeHistory(e.Cmd, e.RanAtNS, source)
	}
	historyCursor = last
	return nil
}

func placeHistory(cmd string, ts int64, source string) {
	pos := -1
	if sourceMapCache[cmd] != "" {
		pos = slices.Index(historyCache, cmd)
	}
	if pos >= 0 {
		historyCache = slices.Delete(historyCache, pos, pos+1)
		historyTimes = slices.Delete(historyTimes, pos, pos+1)
	} else {
		searcherCache = nil
	}
	// Newer event IDs win ties, including shell commands with no timestamp.
	at := sort.Search(len(historyTimes), func(i int) bool { return historyTimes[i] <= ts })
	historyCache = slices.Insert(historyCache, at, cmd)
	historyTimes = slices.Insert(historyTimes, at, ts)
	sourceMapCache[cmd] = source
	if at == 0 {
		next := 1
		if len(historyCache) > 1 {
			next = idMapCache[historyCache[1]] + 1
		}
		idMapCache[cmd] = next
	} else {
		for i, c := range historyCache {
			idMapCache[c] = len(historyCache) - i
		}
	}
}
