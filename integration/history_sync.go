package integration

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"syscall"
	"time"

	"github.com/versenilvis/iris/internal/scoring"
)

type shellCursor struct {
	info os.FileInfo
	scoring.ShellOffset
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
	var fileID string
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		fileID = fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
	}
	tail, _, err := shellTail(f, info.Size())
	if err != nil {
		return nil, prev, err
	}
	next := shellCursor{info, scoring.ShellOffset{FileID: fileID, Size: info.Size(), Modified: info.ModTime().UnixNano(), Tail: tail[:]}}
	var offset int64
	// A shell can truncate and rewrite the same inode between two checks.
	if fileID != "" && prev.FileID == fileID {
		if info.Size() == prev.Size && next.Modified == prev.Modified && bytes.Equal(tail[:], prev.Tail) {
			return nil, next, nil
		}
		if info.Size() > prev.Size {
			old, complete, e := shellTail(f, prev.Size)
			if e == nil && complete && bytes.Equal(old[:], prev.Tail) {
				offset = prev.Size
			}
		}
	}
	scanner := bufio.NewScanner(io.NewSectionReader(f, offset, info.Size()-offset))
	scanner.Buffer(nil, 4*1024*1024)
	entries := readShellHistory(scanner, name)
	return entries, next, scanner.Err()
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
	if historyPartial && len(historyCache) > menuLimit {
		last := historyCache[menuLimit]
		delete(sourceMapCache, last)
		delete(idMapCache, last)
		historyCache = historyCache[:menuLimit]
		historyTimes = historyTimes[:menuLimit]
		if last == cmd {
			return
		}
	}
	// Preserve descending ranks. Stop as soon as an existing gap absorbs the insertion.
	rank := 1
	if at+1 < len(historyCache) {
		rank = idMapCache[historyCache[at+1]] + 1
	}
	idMapCache[cmd] = rank
	for i := at - 1; i >= 0; i-- {
		prev := historyCache[i]
		if idMapCache[prev] > rank {
			break
		}
		rank++
		idMapCache[prev] = rank
	}
}
