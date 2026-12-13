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
	next := shellCursor{info, scoring.ShellOffset{FileID: fileID, Size: info.Size(), Modified: info.ModTime().UnixNano()}}
	var offset int64
	digest := sha256.New()
	if fileID != "" && fileID == prev.FileID && len(prev.Digest) == sha256.Size+1 && prev.Size >= 0 {
		if next.Size == prev.Size && next.Modified == prev.Modified {
			next.Digest = prev.Digest
			return nil, next, nil
		}
		// Matching tails can hide edits earlier in a rewritten file.
		if next.Size > prev.Size && prev.Digest[0] == 1 {
			if _, err = io.CopyN(digest, f, prev.Size); err != nil {
				return nil, prev, err
			}
			if bytes.Equal(digest.Sum(nil), prev.Digest[1:]) {
				offset = prev.Size
			} else {
				digest.Reset()
			}
		}
	}
	reader := io.NewSectionReader(f, offset, next.Size-offset)
	scanner := bufio.NewScanner(io.TeeReader(reader, digest))
	scanner.Buffer(nil, 4*1024*1024)
	// A concurrent shell write can stop mid-line or between continuation lines.
	// Revisit that tail when the next append arrives.
	var complete byte
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		advance, token, scanErr := bufio.ScanLines(data, atEOF)
		if advance > 0 {
			complete = 0
			if data[advance-1] != '\n' {
				return advance, nil, scanErr
			}
			switch {
			case name == "zsh" && bytes.HasSuffix(token, []byte("\\")):
			case name == "bash" && bytes.HasPrefix(token, []byte("#")):
			case name == "fish" && bytes.HasPrefix(token, []byte("- cmd: ")):
			default:
				complete = 1
			}
		}
		return advance, token, scanErr
	})
	entries := readShellHistory(scanner, name)
	if err = scanner.Err(); err != nil {
		return nil, prev, err
	}
	next.Digest = digest.Sum([]byte{complete})
	return entries, next, nil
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
