package root

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	"github.com/versenilvis/iris/integration"
	"github.com/versenilvis/iris/integration/shell"
	"github.com/versenilvis/iris/internal/ai"
	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/internal/ctxcheck"
	"github.com/versenilvis/iris/internal/logger"
	"github.com/versenilvis/iris/internal/scoring"
	"github.com/versenilvis/iris/internal/workspace"
	"github.com/versenilvis/iris/spec"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

var (
	prevRecordedCommand  string
	prevCmdCwd           string
	prevRecordedExitCode int
	prevCmdMu            sync.Mutex
)

func getPrevCommand() string {
	prevCmdMu.Lock()
	defer prevCmdMu.Unlock()
	if prevRecordedCommand == "" {
		if store, err := scoring.GetFrecencyStore(); err == nil && store != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			if cmd, cwd := store.GetLatestHistoryEntry(ctx); cmd != "" {
				prevRecordedCommand = cmd
				prevCmdCwd = cwd
			}
		}
	}
	return prevRecordedCommand
}

func getPrevSkeleton() string {
	prevCmdMu.Lock()
	defer prevCmdMu.Unlock()
	if prevRecordedCommand == "" {
		return ""
	}
	return scoring.ExtractSkeleton(prevRecordedCommand)
}

func getPrevRecordedInfo() (string, string) {
	prevCmdMu.Lock()
	defer prevCmdMu.Unlock()
	if prevRecordedCommand == "" {
		return "", ""
	}
	return scoring.ExtractSkeleton(prevRecordedCommand), prevCmdCwd
}

func getPrevRecordedCommandAndExitCode() (string, string, int) {
	prevCmdMu.Lock()
	defer prevCmdMu.Unlock()
	return prevRecordedCommand, prevCmdCwd, prevRecordedExitCode
}

func setPrevRecordedInfo(cmd, cwd string, exitCode int) {
	prevCmdMu.Lock()
	defer prevCmdMu.Unlock()
	prevRecordedCommand = cmd
	prevCmdCwd = cwd
	prevRecordedExitCode = exitCode
}

var (
	predictLogOnce sync.Once
	predictLogMu   sync.Mutex
)

func logPredictionDebug(msg string) {
	cacheDir, err := config.CachePath()
	if err != nil {
		return
	}
	logPath := filepath.Join(cacheDir, "predict.log")

	predictLogMu.Lock()
	defer predictLogMu.Unlock()

	predictLogOnce.Do(func() {
		_ = os.MkdirAll(cacheDir, 0o700)
		_ = os.Chmod(cacheDir, 0o700)
	})

	if fi, statErr := os.Stat(logPath); statErr == nil && fi.Size() > 10*1024*1024 {
		_ = os.Rename(logPath, logPath+".old")
	}

	f, openErr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if openErr != nil {
		return
	}
	defer f.Close()
	_ = os.Chmod(logPath, 0o600)

	tStr := time.Now().Format("2006-01-02T15:04:05.000Z07:00")
	_, _ = fmt.Fprintf(f, "%s %s\n", tStr, msg)
}

func findPredictedCommand(query string) string {
	if !config.Get().Core.Prediction {
		return ""
	}
	store, err := scoring.GetFrecencyStore()
	if err != nil || store == nil {
		return ""
	}
	cwd := spec.GetCWD()
	prefix := strings.TrimLeft(query, " ")

	pid := workspace.DetectProjectIDCached(cwd)
	ctxTimeout, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	shName := ""
	if shell.Current != nil {
		shName = shell.Current.GetName()
	}
	dialect, _ := ctxcheck.DialectFromShell(shName)

	debugPredict := os.Getenv("IRIS_DEBUG_PREDICT") == "1"

	type candLog struct {
		cmd     string
		tier    int
		scopes  int
		verdict ctxcheck.Verdict
		allow   bool
	}
	var logs []candLog

	scopeOf := func(cmd string) int {
		return store.ScopeCount(ctxTimeout, cmd)
	}

	evalCandidate := func(c scoring.Candidate) (bool, ctxcheck.Verdict, int) {
		v := ctxcheck.ValidateWithTimeout(c.Cmd, cwd, dialect, 15*time.Millisecond)
		scopes := -1
		scopeQueryFn := func() int {
			scopes = scopeOf(c.Cmd)
			return scopes
		}
		allowed := ctxcheck.Allow(c, v, scopeQueryFn)
		return allowed, v, scopes
	}

	var chosen string

	prev := getPrevCommand()
	if prev != "" {
		candidates := store.QuerySequenceCandidates(ctxTimeout, prev, prefix, cwd, pid)
		limit := min(len(candidates), 12)
		for i := range limit {
			c := candidates[i]
			if len(c.Cmd) > 100 || strings.ContainsAny(c.Cmd, "\r\n") {
				continue
			}
			if strings.EqualFold(c.Cmd, prefix) {
				continue
			}
			if scoring.IsNavCommand(c.Cmd) && strings.EqualFold(c.Cmd, prev) {
				continue
			}
			allowed, v, scopes := evalCandidate(c)
			if debugPredict && len(logs) < 5 {
				logs = append(logs, candLog{cmd: c.Cmd, tier: c.Tier, scopes: scopes, verdict: v, allow: allowed})
			}
			if allowed {
				chosen = c.Cmd
				break
			}
		}
	}

	if chosen == "" {
		candidates := store.QueryHistoryCandidates(ctxTimeout, prefix, cwd, pid)
		limit := min(len(candidates), 12)
		for i := range limit {
			c := candidates[i]
			if len(c.Cmd) > 100 || strings.ContainsAny(c.Cmd, "\r\n") {
				continue
			}
			if prefix == "" && c.Tier < 1 {
				continue
			}
			if strings.EqualFold(c.Cmd, prefix) {
				continue
			}
			allowed, v, scopes := evalCandidate(c)
			if debugPredict && len(logs) < 5 {
				logs = append(logs, candLog{cmd: c.Cmd, tier: c.Tier, scopes: scopes, verdict: v, allow: allowed})
			}
			if allowed {
				chosen = c.Cmd
				break
			}
		}
	}

	if debugPredict {
		var parts []string
		for _, l := range logs {
			scopeStr := "-"
			if l.scopes >= 0 {
				scopeStr = strconv.Itoa(l.scopes)
			}
			parts = append(parts, fmt.Sprintf("%q(tier=%d,scopes=%s,v=%s,allow=%v)", l.cmd, l.tier, scopeStr, l.verdict, l.allow))
		}
		msg := fmt.Sprintf("[PREDICT] cwd=%s prefix=%q chosen=%q top5=[%s]", cwd, prefix, chosen, strings.Join(parts, ", "))
		logPredictionDebug(msg)
	}

	return chosen
}

func loadMode() string {
	mode := config.Get().Core.Mode
	if mode == "last" {
		state := config.LoadState()
		if state.LastMode == "history" || state.LastMode == "spec" {
			return state.LastMode
		}
		return "spec"
	}
	if mode == "history" || mode == "spec" {
		return mode
	}
	return "spec"
}

func saveMode(mode string) {
	state := config.LoadState()
	state.LastMode = mode
	_ = config.SaveState(state)
}

func shellArgs(login bool) []string {
	if login {
		return []string{"--login"}
	}
	return nil
}

var (
	oldState     *term.State
	oldStateFd   int
	oldStateMu   sync.Mutex
	activeMode   string
	activeModeMu sync.RWMutex
	stdoutMu     sync.Mutex
)

func writeStdout(data []byte) {
	if len(data) == 0 {
		return
	}
	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	_, _ = os.Stdout.Write(data)
}

func restoreStdoutTTY() {
	if term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return
	}
	os.Stdout = tty
}

// restoreTerminal restores the terminal state if needed
func restoreTerminal() {
	oldStateMu.Lock()
	defer oldStateMu.Unlock()
	if oldState != nil {
		_ = term.Restore(oldStateFd, oldState)
		oldState = nil
	}
}

func syncProcessCWD(cwd string) {
	if !filepath.IsAbs(cwd) {
		return
	}
	_ = os.Chdir(cwd)
}

// nullTokenSplit is a bufio.SplitFunc for the null-byte-delimited messages
// iris passes over its IPC pipes.
func nullTokenSplit(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexByte(data, '\x00'); i >= 0 {
		return i + 1, data[0:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// In ghost-text mode 2 the menu toggle hides the menu box only: ghost text
// outlives it, so rendering must keep going with the menu off.
func menuOnlyHidden(mode config.GhostTextMode, menuEnabled bool) bool {
	return !menuEnabled && mode == config.GhostTextIndividual
}

// repaintSettleDelay is how long the pty has to stay quiet before a deferred
// overlay draw runs. Long enough to cover a shell repaint arriving in several
// chunks, short enough that navigation still feels immediate.
const repaintSettleDelay = 12 * time.Millisecond

// maxRepaintWait caps how long a deferred draw can be pushed back in total. It
// is generous because it only ever applies when the replacement moves the box:
// a menu that appears late is a blink, but one drawn into a line the shell is
// still painting corrupts it for good. The shell repaints incrementally and
// will not repair cells it does not know were overwritten.
const maxRepaintWait = 150 * time.Millisecond

// echoMarkerLen is how much of the tail of a replaced line iris looks for in
// the shell's output to know the repaint reached the end.
const echoMarkerLen = 12

// echoSettleDelay is the short window kept after the echo is seen, for the tail
// of the repaint.
const echoSettleDelay = 5 * time.Millisecond

// echoMarker is the tail of text that its echo must contain. Escape sequences
// are stripped from the shell's output before matching, so highlighting that
// splits the line into coloured runs does not hide it.
func echoMarker(text string) []byte {
	stripped := ansi.Strip(text)
	if r := []rune(stripped); len(r) > echoMarkerLen {
		stripped = string(r[len(r)-echoMarkerLen:])
	}
	return []byte(stripped)
}

// runWrapper sets up the pty environment, launches the shell,
// and manages the main input loop to provide real-time suggestions
// it handles raw terminal mode to intercept keystrokes and
// coordinates between the shell process and the suggestion overlay
func runWrapper() {
	restoreStdoutTTY()
	spec.LoadSessionVarsFromEnv()
	var naiveBuffer string
	var submitted, confirmed string
	var pendingMultiline string
	var suppressRenderLine string
	var suppressRenderUntil time.Time
	cursorOffset := 0
	var bufferMu sync.Mutex
	var bufferSynced atomic.Bool
	bufferSynced.Store(true)
	var userNavigated atomic.Bool
	var historyPreviewOnly atomic.Bool
	var renderMenuNow func()
	var intercepted bool

	r, w, err := os.Pipe() // pipe for ipc communication from shell to iris
	if err != nil {
		return
	}

	// relay cwd changes up to the watchdog over the fd it handed the wrapper so external tools
	// don't just see the initial working directory
	var watchdogCWD *os.File
	if fdStr := os.Getenv("IRIS_WATCHDOG_CWD_FD"); fdStr != "" {
		if fd, fdErr := strconv.Atoi(fdStr); fdErr == nil {
			watchdogCWD = os.NewFile(uintptr(fd), "watchdog-cwd-relay")
		}
	}

	var shellName string
	if active := os.Getenv("IRIS_ACTIVE_SHELL"); active != "" {
		shellName = active
		_ = os.Unsetenv("IRIS_ACTIVE_SHELL")
	} else if shellFlag != "" {
		shellName = shellFlag
	} else {
		shellName = detectShell()
	}

	shell.Init(shellName)
	if store, storeErr := scoring.GetFrecencyStore(); storeErr == nil {
		integration.SetHistoryStore(store)
	} else {
		logger.Warnf("Using shell history only: %v", storeErr)
	}
	go func() {
		if hist, histErr := integration.SearchHistory("", nil); histErr == nil && len(hist) > 0 {
			cmds := make([]string, len(hist))
			for i, h := range hist {
				cmds[i] = h.Cmd
			}
			spec.SeedHistoryVarCounts(cmds)
			if loadMode() == "history" {
				integration.WarmHistorySearch()
			}
		}
	}()

	adapter := shell.GetCurrent()

	var activeShellMu sync.RWMutex
	activeShellName := shellName
	getShellName := func() string {
		activeShellMu.RLock()
		defer activeShellMu.RUnlock()
		return activeShellName
	}

	ctx := context.Background()
	c := exec.CommandContext(ctx, adapter.GetShellPath(), shellArgs(config.Get().Core.ShellLogin)...)
	c.ExtraFiles = make([]*os.File, 11)
	// pass write end of pipe to shell as fd 13 (since index 10 maps to 13)
	c.ExtraFiles[10] = w

	ptmx, tts, err := pty.Open()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "[IRIS] failed to open PTY: %v\n", err)
		return
	}
	defer func() { _ = ptmx.Close() }()

	c.Stdin, c.Stdout, c.Stderr = tts, tts, tts
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	// the shell compares its own tty against this to tell whether the inherited
	// IRIS_* vars belong to it or leaked in from an outer terminal
	c.Env = append(adapter.GetEnv(13, os.Getpid()), "IRIS_TTY="+tts.Name())

	if err = c.Start(); err != nil {
		_ = tts.Close()
		_, _ = fmt.Fprintf(os.Stderr, "[IRIS] failed to start shell: %v\n", err)
		return
	}
	_ = tts.Close()

	stdinFile := os.Stdin
	if !term.IsTerminal(int(stdinFile.Fd())) {
		if tty, ttyErr := os.OpenFile("/dev/tty", os.O_RDWR, 0); ttyErr == nil {
			stdinFile = tty
		}
	}

	_ = pty.InheritSize(stdinFile, ptmx)
	spec.ShellPID = c.Process.Pid

	logger.Infof("PTY child shell started: shell=%s, path=%s, pid=%d", shellName, adapter.GetShellPath(), c.Process.Pid)

	// put terminal in raw mode to intercept every keystroke
	var errMakeRaw error
	if term.IsTerminal(int(stdinFile.Fd())) {
		oldState, errMakeRaw = term.MakeRaw(int(stdinFile.Fd()))
		if errMakeRaw != nil {
			logger.Errorf("Failed to set terminal raw mode: %v", errMakeRaw)
			panic(errMakeRaw)
		}
		oldStateFd = int(stdinFile.Fd())
		logger.Debugf("Terminal set to raw mode successfully")
		defer func() {
			oldStateMu.Lock()
			defer oldStateMu.Unlock()
			if oldState != nil {
				_ = term.Restore(int(stdinFile.Fd()), oldState)
				oldState = nil
			}
		}()
	} else {
		logger.Warnf("stdinFile is not a terminal, skipping raw mode")
	}

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGWINCH, syscall.SIGUSR1, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				WriteCrashLog(r)
				restoreTerminal()
				printCrashNotice()
				startRescueShell()
				os.Exit(2)
			}
		}()
		for s := range sigCh {
			switch s {
			case syscall.SIGTERM, syscall.SIGHUP:
				restoreTerminal()
				if c.Process != nil {
					// kill entire shell process group to prevent orphan processes
					_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
					_ = c.Process.Kill()
				}
				_ = ptmx.Close()
				os.Exit(0)
			case syscall.SIGWINCH:
				logger.Debugf("Received SIGWINCH terminal resize signal")
				_ = pty.InheritSize(stdinFile, ptmx) // handle terminal window resize
			// this is the core feature of reloading
			// it helps IRIS reload itself that you dont need to restart the shell manually
			// SIGUSR1 is the signal to active reload when you type "just reload"
			case syscall.SIGUSR1:
				// trigger iris reload by executing itself again
				exe, _ := os.Executable()
				_ = os.Setenv("IRIS_RELOADED", "true")

				innerShell := getActiveInnerShell(c.Process.Pid, getShellName())
				if innerShell != "" {
					// to detect which is last shell (bash, zsh, fish)
					_ = os.Setenv("IRIS_ACTIVE_SHELL", innerShell)
				}

				if c.Process != nil {
					cwd, linkErr := os.Readlink(fmt.Sprintf("/proc/%d/cwd", c.Process.Pid))
					if linkErr != nil {
						ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
						out, errCmd := exec.CommandContext(ctx, "lsof", "-p", fmt.Sprintf("%d", c.Process.Pid), "-a", "-d", "cwd", "-F", "n").Output()
						cancel()
						if errCmd == nil {
							for line := range strings.SplitSeq(string(out), "\n") {
								if strings.HasPrefix(line, "n") {
									cwd = strings.TrimSpace(line[1:])
									linkErr = nil
									break
								}
							}
						}
					}
					if linkErr == nil {
						_ = os.Chdir(cwd)
					}
					_ = syscall.Kill(c.Process.Pid, syscall.SIGKILL)
					_ = ptmx.Close()
				}

				restoreTerminal()
				execArgs := []string{os.Args[0]}
				if logDir, pathErr := config.CachePath(); pathErr == nil {
					argsFile := filepath.Join(logDir, "reload-args")
					if data, readErr := os.ReadFile(argsFile); readErr == nil {
						lines := strings.SplitSeq(string(data), "\n")
						for line := range lines {
							trimmed := strings.TrimSpace(line)
							if trimmed != "" {
								execArgs = append(execArgs, trimmed)
							}
						}
						_ = os.Remove(argsFile)
					} else {
						execArgs = os.Args
					}
				} else {
					execArgs = os.Args
				}
				if sv := spec.ExportSessionVarsEnv(); sv != "" {
					_ = os.Setenv("IRIS_SESSION_VARS", sv)
				} else {
					_ = os.Unsetenv("IRIS_SESSION_VARS")
				}
				_ = syscall.Exec(exe, execArgs, os.Environ())
			}
		}
	}()

	overlay := integration.NewOverlay()

	// start background update check (async)
	pendingUpdate = startBackgroundUpdateCheck()
	updatePrinted := false

	initialPGID, err := unix.Getpgid(spec.ShellPID)
	if err != nil {
		initialPGID = spec.ShellPID
	}
	var shellPGID atomic.Int64
	shellPGID.Store(int64(initialPGID))
	var isCommandActive atomic.Bool
	var shellExecuting atomic.Bool
	var isAltScreenActive atomic.Bool

	switchActiveShell := func(newShell string, newPGID int) {
		switched := false
		activeShellMu.Lock()
		if activeShellName != newShell {
			activeShellName = newShell
			switched = true
		}
		activeShellMu.Unlock()
		if switched {
			shellExecuting.Store(false)
			shell.Init(newShell)
			spec.ActivateShellAliases(newShell)
		}
		if newPGID > 0 {
			shellPGID.Store(int64(newPGID))
		}
		isCommandActive.Store(false)
	}
	var disableGhostText atomic.Bool
	disableGhostText.Store(config.Get().UI.GhostText == config.GhostTextOff)
	var renderOverlayFn atomic.Value // holds func()
	renderOverlayFn.Store(func() {})
	config.AutoDetectConfigChange(func(cfg *config.Config) {
		disableGhostText.Store(cfg.UI.GhostText == config.GhostTextOff)
		if renderer, ok := renderOverlayFn.Load().(func()); ok {
			renderer()
		}
	})
	spec.AutoDetectSpecsChange(spec.GetUserSpecsDir(), func() {
		if renderer, ok := renderOverlayFn.Load().(func()); ok {
			renderer()
		}
	})
	// A line rewrite reaches the terminal through the shell: iris writes the
	// replacement to the pty, the shell repaints, and only then does the cursor
	// sit on the row the box has to hang off. Drawing straight away anchors the
	// box at the old row, and a line that grew onto more wrapped rows repaints
	// over the top of it.
	var deferredDrawMu sync.Mutex
	var deferredDrawTimer *time.Timer
	var deferredDrawDeadline time.Time
	var echoWant, echoSeen []byte
	var waitForLastLine bool

	drawAfterEcho := func(line string, draw func()) {
		deferredDrawMu.Lock()
		defer deferredDrawMu.Unlock()
		if deferredDrawTimer != nil {
			deferredDrawTimer.Stop()
		}

		// A paste widget can be silent before drawing a whole block over the menu.
		// Only the last line can confirm that the shell reached the new cursor row.
		lastBreak := strings.LastIndexByte(line, '\n')
		waitForLastLine = lastBreak >= 0
		echoWant = echoMarker(line[lastBreak+1:])
		echoSeen = echoSeen[:0]
		delay := repaintSettleDelay
		if waitForLastLine {
			delay = maxRepaintWait
		}
		deferredDrawDeadline = time.Now().Add(maxRepaintWait)
		var timer *time.Timer
		timer = time.AfterFunc(delay, func() {
			deferredDrawMu.Lock()
			if deferredDrawTimer != timer {
				deferredDrawMu.Unlock()
				return
			}
			deferredDrawTimer = nil
			echoWant = nil
			deferredDrawMu.Unlock()
			draw()
		})
		deferredDrawTimer = timer
	}

	noteEcho := func(chunk []byte) {
		deferredDrawMu.Lock()
		defer deferredDrawMu.Unlock()
		if deferredDrawTimer == nil || echoWant == nil {
			return
		}
		echoSeen = append(echoSeen, ansi.Strip(string(chunk))...)
		if bytes.Contains(echoSeen, echoWant) {
			echoWant = nil
			deferredDrawTimer.Reset(echoSettleDelay)
		} else if keep := len(echoWant); len(echoSeen) > keep {
			echoSeen = append(echoSeen[:0], echoSeen[len(echoSeen)-keep:]...)
		}
	}

	postponeDeferredDraw := func() {
		deferredDrawMu.Lock()
		defer deferredDrawMu.Unlock()
		if deferredDrawTimer == nil || waitForLastLine || echoWant == nil {
			return
		}
		if time.Now().Add(repaintSettleDelay).Before(deferredDrawDeadline) {
			deferredDrawTimer.Reset(repaintSettleDelay)
		}
	}

	isExecuting := func() bool {
		if isAltScreenActive.Load() {
			return true
		}
		activePGID := int(shellPGID.Load())
		pgrp, pgrpErr := unix.IoctlGetInt(int(ptmx.Fd()), unix.TIOCGPGRP)
		if pgrpErr == nil {
			if pgrp == activePGID {
				// Builtins such as read -s keep the shell in the foreground.
				if shellExecuting.Load() {
					return true
				}
				isCommandActive.Store(false)
				return false
			}
			if fgShell, ok := detectForegroundShell(pgrp); ok {
				switchActiveShell(fgShell, pgrp)
				return false
			}
			return true
		}
		return isCommandActive.Load()
	}

	var suggestionsEnabled atomic.Bool
	suggestionsEnabled.Store(config.Get().UI.GhostText != config.GhostTextIndividual)

	var pasteEnabled atomic.Bool
	replaceInputLine := func(text string) []byte {
		if text == naiveBuffer && cursorOffset == 0 {
			return []byte{}
		}
		return replaceInput(getShellName(), naiveBuffer, text, cursorOffset, pasteEnabled.Load())
	}

	previewSelection := func(selectedCmd string, replaceLine bool) {
		bufferMu.Lock()
		var toWrite []byte
		if replaceLine && selectedCmd != "" {
			safeSelected := historyText(selectedCmd)
			toWrite = replaceInputLine(safeSelected)
			if toWrite != nil {
				naiveBuffer = safeSelected
				cursorOffset = 0
			}
		}
		bufCopy := naiveBuffer
		offsetCopy := cursorOffset
		bufferMu.Unlock()

		// keep TypedQuery untouched so Esc/Ctrl+R can restore what the user typed
		overlay.SetCursorOffset(offsetCopy)

		draw := func() {
			var b strings.Builder
			if !disableGhostText.Load() {
				b.WriteString(overlay.RenderGhostText(bufCopy, true, offsetCopy == 0))
			}
			b.WriteString(overlay.Render())
			writeStdout([]byte(b.String()))
		}
		if len(toWrite) > 0 {
			if strings.Contains(bufCopy, "\n") {
				writeStdout([]byte(overlay.Clear()))
			}
			overlay.SetScreenLine(bufCopy)
			drawAfterEcho(bufCopy, draw)
			_, _ = ptmx.Write(toWrite)
		} else {
			draw()
		}
	}

	handleNavKey := func(dir string) {
		if overlay.IsVisible() {
			intercepted = true
			userNavigated.Store(true)

			moved, selectedCmd := overlay.MoveCursor(dir)
			if !moved {
				return
			}

			activeModeMu.RLock()
			isHistMode := activeMode == "history" && !historyPreviewOnly.Load()
			activeModeMu.RUnlock()
			previewSelection(selectedCmd, isHistMode)
		} else if suggestionsEnabled.Load() {
			// hidden-overlay history navigation only when suggestions are enabled;
			// otherwise let the navigation keys pass through to the shell
			intercepted = true
			userNavigated.Store(true)

			activeModeMu.Lock()
			if activeMode == "" {
				activeMode = loadMode()
			}
			activeModeMu.Unlock()

			activeModeMu.RLock()
			currentMode := activeMode
			activeModeMu.RUnlock()

			bufferMu.Lock()
			bufQuery := naiveBuffer
			bufferMu.Unlock()

			results := MergeResults(bufQuery, currentMode)
			if len(results) > 0 {
				limit := min(len(results), 100)
				var historyList []spec.Suggestion

				if dir == "up" {
					for j := limit - 1; j >= 0; j-- {
						historyList = append(historyList, results[j])
					}
				} else {
					for j := range limit {
						historyList = append(historyList, results[j])
					}
				}

				selected := overlay.SetHistoryList(historyList, dir == "up", bufQuery)
				if selected != "" {
					previewSelection(selected, true)
				}
			}
		}
	}

	// bridge pty output to actual stdout
	go func() {
		defer func() {
			if r := recover(); r != nil {
				WriteCrashLog(r)
				restoreTerminal()
				printCrashNotice()
				startRescueShell()
				os.Exit(2)
			}
		}()
		var lastPromptBuf []byte
		var altScreenCarry []byte
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			if err != nil {
				restoreTerminal()
				if err == io.EOF || errors.Is(err, syscall.EIO) || strings.Contains(err.Error(), "input/output error") {
					os.Exit(0)
				}
				logger.Errorf("Unexpected PTY read error: %v", err)
				os.Exit(1)
			}

			// detect alternate screen buffer (smcup/rmcup) used by TUI apps (nvim, atuin, fzf)
			chunk := buf[:n]
			if enter, ok := scanAltScreen(altScreenCarry, chunk); ok {
				isAltScreenActive.Store(enter)
				if enter {
					writeStdout([]byte(overlay.ClearAndDisable()))
				}
			}
			if enabled, ok := pasteMode(altScreenCarry, chunk); ok {
				pasteEnabled.Store(enabled)
			}
			altScreenCarry = keepAltScreenCarry(chunk)

			// Push the pending draw back before writing, not after: stdout is
			// the terminal (tmux, and whatever renders it), so this write can
			// block for as long as that side is slow to consume. Postponing
			// afterwards lets the settle timer expire mid-repaint, and the box
			// then lands in the middle of a line the shell is still painting.
			postponeDeferredDraw()
			writeStdout(chunk)
			noteEcho(chunk)

			bufferMu.Lock()
			nbEmpty := naiveBuffer == ""
			navigated := userNavigated.Load()
			bufferMu.Unlock()

			if isExecuting() {
				lastPromptBuf = nil
			} else if nbEmpty && !navigated {
				lastPromptBuf = append(lastPromptBuf, buf[:n]...)
				if idx := bytes.LastIndexByte(lastPromptBuf, '\n'); idx >= 0 {
					lastPromptBuf = append([]byte(nil), lastPromptBuf[idx+1:]...)
				}
				pLen := integration.ComputeCursorCol(lastPromptBuf)
				if pLen >= 0 {
					overlay.SetPromptLen(pLen)
					if config.Get().UI.GhostText != config.GhostTextOff {
						disableGhostText.Store(false)
					}
					if config.Get().Core.Prediction {
						renderOverlayFn.Load().(func())()
					}
				}
			}
		}
	}()

	// listen for suggestion requests from shell scripts via the ipc pipe
	go func() {
		defer func() {
			if r := recover(); r != nil {
				WriteCrashLog(r)
				restoreTerminal()
				printCrashNotice()
				startRescueShell()
				os.Exit(2)
			}
		}()
		scanner := bufio.NewScanner(r)
		// enlarge scanner buffer so large alias dumps never trigger ErrTooLong
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		scanner.Split(nullTokenSplit)

		for scanner.Scan() {
			query := scanner.Text()

			if payload, ok := strings.CutPrefix(query, "IRIS_SHELL:"); ok {
				if newShell, newPGID, valid := parseShellSwitch(payload); valid {
					switchActiveShell(newShell, newPGID)
				}
				continue
			}

			if cwd, ok := strings.CutPrefix(query, "IRIS_CWD:"); ok {
				spec.SetCWD(cwd)
				workspace.InvalidateProjectIDCache()
				syncProcessCWD(cwd)
				if watchdogCWD != nil {
					_, _ = fmt.Fprintf(watchdogCWD, "%s\x00", cwd)
				}
				continue
			}

			if payload, ok := strings.CutPrefix(query, "IRIS_ALIASES:"); ok {
				if curAdapter := shell.GetCurrent(); curAdapter != nil {
					spec.SetLiveAliasesForShell(getShellName(), curAdapter.ParseLiveAliases(payload))
				}
				continue
			}

			if payload, ok := strings.CutPrefix(query, "IRIS_ABBRS:"); ok {
				if parser, ok := shell.GetCurrent().(shell.LiveAbbrParser); ok {
					spec.SetLiveAbbrsForShell(getShellName(), parser.ParseLiveAbbrs(payload))
				}
				continue
			}

			reported, hasLine := strings.CutPrefix(query, "IRIS_CMD_START:")
			if query == "IRIS_CMD_START" || hasLine {
				shellExecuting.Store(true)
				isCommandActive.Store(true)
				bufferSynced.Store(true)
				bufferMu.Lock()
				cmd := submitted
				// Prefer the original editor line, before alias and parameter expansion.
				if hasLine && reported != "" && cmd != "" {
					cmd = reported
				}
				submitted = ""
				if cmd != "" {
					confirmed = cmd
				}
				naiveBuffer = ""
				cursorOffset = 0
				bufferMu.Unlock()
				if cmd != "" {
					integration.RecordSessionCommand(cmd)
				}
				writeStdout([]byte(overlay.ClearAndDisable()))
				SetCurrentAISuggestion(nil)
				continue
			}

			if query == "IRIS_CMD_STOP" || strings.HasPrefix(query, "IRIS_CMD_STOP:") {
				exitCode := 0
				if after, ok := strings.CutPrefix(query, "IRIS_CMD_STOP:"); ok {
					if code, err := strconv.Atoi(after); err == nil {
						exitCode = code
					}
				}
				isCommandActive.Store(false)
				isAltScreenActive.Store(false)
				SetCurrentAISuggestion(nil)
				ctxcheck.InvalidateCache()
				bufferMu.Lock()
				cmdToRecord := strings.TrimSpace(confirmed)
				confirmed, submitted = "", ""
				shellExecuting.Store(false)
				pendingMultiline = ""
				bufferMu.Unlock()
				if cmdToRecord != "" {
					if exitCode != 130 {
						spec.ApplySessionEnvFromCommand(cmdToRecord)
					}
					spec.RecordUsedVarsFromCommand(cmdToRecord)
					cwd := spec.GetCWD()
					prevCmd := getPrevCommand()
					prevSkeleton, prevCwd := getPrevRecordedInfo()
					currSkeleton := scoring.ExtractSkeleton(cmdToRecord)
					go func(c, d string, code int, pCmd, pSkel, pCwd, cSkel string) {
						defer func() {
							if r := recover(); r != nil {
								WriteCrashLog(r)
							}
						}()
						ctxRecord, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
						defer cancel()
						if store, err := scoring.GetFrecencyStore(); err == nil && store != nil {
							_ = store.Record(ctxRecord, c, d, code)
							if pSkel != "" && cSkel != "" {
								_ = store.RecordTransition(ctxRecord, pSkel, cSkel, d, code)
							}
							if pCmd != "" && c != "" {
								if !scoring.IsNavCommand(c) || !strings.EqualFold(c, pCmd) {
									_ = store.RecordSequence(ctxRecord, pCmd, c, d, code)
								}
							}
						}
					}(cmdToRecord, cwd, exitCode, prevCmd, prevSkeleton, prevCwd, currSkeleton)
					setPrevRecordedInfo(cmdToRecord, cwd, exitCode)
				}
				// hook: after user executes a command, print the update notice exactly once per session
				if !updatePrinted {
					select {
					case result, ok := <-pendingUpdate:
						if ok && result.hasUpdate {
							switch result.kind {
							case updateResultAutoInstalled:
								printAutoUpdateInstalledNotice(result.latestVersion)
							case updateResultConfirm:
								printAutoUpdateConfirmPrompt(result.latestVersion, result.notes)
								armAutoUpdateConfirm(result.latestVersion)
							case updateResultGiveUp:
								printAutoUpdateGiveUpNotice(result.latestVersion)
							default:
								printUpdateNotice(result.latestVersion, result.notes)
							}
							updatePrinted = true
						}
					default:
					}
				}
				continue
			}

			isCommandActive.Store(false)
			// a query means the shell's line editor is live, so any full screen
			// app launched from a widget (atuin, fzf) has handed the screen back
			isAltScreenActive.Store(false)

			// iris is writing the line itself while the menu is being walked, so
			// the shell is only echoing that back. The atomic flips before the
			// rewrite goes out; the overlay's copy only catches up on the draw.
			if userNavigated.Load() || overlay.GetUserNavigated() {
				continue
			}

			line, offset, ok := parseLineReport(query)
			if !ok {
				continue
			}

			bufferMu.Lock()
			if suppressRenderLine != "" {
				if time.Now().After(suppressRenderUntil) {
					suppressRenderLine = ""
				} else if line == suppressRenderLine && offset == cursorOffset {
					suppressRenderLine = ""
					naiveBuffer = line
					cursorOffset = offset
					bufferMu.Unlock()
					continue
				} else {
					bufferMu.Unlock()
					continue
				}
			}
			bufferMu.Unlock()

			if line == "" {
				bufferSynced.Store(true)
				bufferMu.Lock()
				wasEmpty := naiveBuffer == ""
				naiveBuffer = ""
				cursorOffset = 0
				bufferMu.Unlock()
				if !wasEmpty {
					writeStdout([]byte(overlay.ClearAndDisable()))
					SetCurrentAISuggestion(nil)
				}
				if config.Get().UI.GhostText != config.GhostTextOff {
					disableGhostText.Store(false)
				}
				if config.Get().Core.Prediction {
					if renderer, ok := renderOverlayFn.Load().(func()); ok {
						renderer()
					}
				}
				continue
			}

			bufferSynced.Store(true)
			bufferMu.Lock()
			// the cursor alone moving still has to redraw, so it counts as a change
			if naiveBuffer == line && cursorOffset == offset {
				bufferMu.Unlock()
				continue
			}
			naiveBuffer = line
			cursorOffset = offset
			bufferMu.Unlock()

			if renderer, ok := renderOverlayFn.Load().(func()); ok {
				renderer()
			}
		}
		if err := scanner.Err(); err != nil {
			logger.Errorf("IPC scanner error: %v", err)
		}
	}()

	activeModeMu.Lock()
	activeMode = loadMode()
	activeModeMu.Unlock()

	writeStdout([]byte(overlay.Clear()))

	var renderTimer *time.Timer
	var renderMu sync.Mutex
	var aiTimer *time.Timer
	var aiCancel context.CancelFunc
	var aiMu sync.Mutex

	renderMenuNow = func() {
		if isExecuting() {
			return
		}

		// copy state safely inside timer
		bufferMu.Lock()
		bufCopy := naiveBuffer
		offsetCopy := cursorOffset
		bufferMu.Unlock()

		// Esc and unhandled keys disable ghost text only until the next key.
		// Letting that outlive this render means RenderGhostText never runs to
		// erase the glyphs already on the line, so they smear as the user edits.
		if config.Get().UI.GhostText != config.GhostTextOff {
			disableGhostText.Store(false)
		}

		activeModeMu.RLock()
		modeCopy := activeMode
		activeModeMu.RUnlock()

		navCopy := userNavigated.Load()

		runes := []rune(bufCopy)
		// with the cursor mid-line, rank against the whole command but render
		// against the prefix: searching the prefix alone re-ranks on every
		// keystroke and makes the ghost text flip around behind the cursor
		queryForSearch := bufCopy
		var tail string
		if offsetCopy > 0 && offsetCopy <= len(runes) {
			tail = string(runes[len(runes)-offsetCopy:])
			bufCopy = string(runes[:len(runes)-offsetCopy])
		}

		aiMu.Lock()
		if aiTimer != nil {
			aiTimer.Stop()
		}
		if aiCancel != nil {
			aiCancel()
			aiCancel = nil
		}
		if aiSugg := GetCurrentAISuggestion(); aiSugg != nil && queryForSearch != "" {
			normalizedCmd := strings.TrimSpace(aiSugg.Cmd)
			if !strings.HasPrefix(strings.ToLower(normalizedCmd), strings.ToLower(queryForSearch)) {
				qTokens := strings.Fields(queryForSearch)
				cTokens := strings.Fields(normalizedCmd)
				if len(qTokens) == 0 || len(cTokens) == 0 || !strings.EqualFold(qTokens[0], cTokens[0]) {
					SetCurrentAISuggestion(nil)
				}
			}
		}
		aiKey := config.Get().Keybindings.GetAIToggle()
		if config.Get().AI.IsAuto(aiKey) && bufCopy != "" && !navCopy && offsetCopy == 0 {
			queryTarget := bufCopy
			debounceMS := config.Get().AI.DebounceMS
			if debounceMS <= 0 {
				debounceMS = 500
			}
			aiTimer = time.AfterFunc(time.Duration(debounceMS)*time.Millisecond, func() {
				// Require at least 3 characters to trigger AI completion to save API quota and avoid 6000 TPM limit (Groq api docs)
				if len(strings.TrimSpace(queryTarget)) < 3 {
					return
				}
				aiMu.Lock()
				ctx, cancel := context.WithCancel(context.Background())
				aiCancel = cancel
				aiMu.Unlock()
				defer cancel()

				cwd := spec.GetCWD()
				var recentCmds []string
				var lastCmd string
				if hist, err := integration.SearchHistory("", nil); err == nil {
					// Limit to 3 recent commands to keep prompt concise and reduce token consumption
					for i := 0; i < len(hist) && i < 3; i++ {
						recentCmds = append(recentCmds, hist[i].Cmd)
					}
					if len(recentCmds) > 0 {
						lastCmd = recentCmds[0]
					}
				}
				lastCode := 0
				if prevCmd, _, prevCode := getPrevRecordedCommandAndExitCode(); prevCmd == lastCmd {
					lastCode = prevCode
				}
				env := ai.NewEnvSnapshot(cwd, lastCmd, lastCode, recentCmds)
				sugg, err := GetAIEngine().Suggest(ctx, queryTarget, env, "")
				if err != nil || sugg == nil || ctx.Err() != nil {
					return
				}
				SetCurrentAISuggestion(sugg)
				if overlay.InjectAISuggestion(*sugg) {
					if renderer, ok := renderOverlayFn.Load().(func()); ok {
						renderer()
					}
				}
			})
		}
		aiMu.Unlock()

		var b strings.Builder
		overlay.SetScreenLine(queryForSearch)
		overlay.SetCursorOffset(offsetCopy)
		if !navCopy {
			// bufCopy is only the text before the cursor. An empty one means the
			// cursor sits at the start of a line that still has content, which
			// is not the same as nothing being typed.
			if queryForSearch == "" && !overlay.IsVisible() {
				if config.Get().Core.Prediction && !disableGhostText.Load() {
					predicted := findPredictedCommand("")
					bufferMu.Lock()
					if naiveBuffer == "" {
						overlay.SetPrediction(predicted)
						if predicted != "" {
							b.WriteString(overlay.RenderGhostText("", false, true))
							bufferMu.Unlock()
							writeStdout([]byte(b.String()))
							return
						}
					}
					bufferMu.Unlock()
				}
				overlay.SetPrediction("")
				writeStdout([]byte(overlay.ClearAndDisable()))
				SetCurrentAISuggestion(nil)
				return
			}
			searchQuery := queryForSearch
			if modeCopy == "spec" && offsetCopy > 0 {
				searchQuery = bufCopy
			}
			logger.Debugf("Render query: '%s', mode: %s", searchQuery, modeCopy)
			results := MergeResults(searchQuery, modeCopy)
			if len(results) == 0 && offsetCopy > 0 && searchQuery != bufCopy {
				results = MergeResults(bufCopy, modeCopy)
			}
			logger.Debugf("Render results found: %d", len(results))

			if config.Get().Core.Prediction {
				curr := overlay.GetPrediction()
				trimmedBuf := strings.TrimSpace(bufCopy)
				if curr != "" && trimmedBuf != "" && strings.HasPrefix(strings.ToLower(curr), strings.ToLower(trimmedBuf)) && !strings.EqualFold(curr, trimmedBuf) {
					// retain active prediction while user types matching prefix
				} else {
					predicted := findPredictedCommand(bufCopy)
					bufferMu.Lock()
					if naiveBuffer == bufCopy {
						overlay.SetPrediction(predicted)
					}
					bufferMu.Unlock()
				}
			} else {
				overlay.SetPrediction("")
			}

			if offsetCopy > 0 && tail != "" && modeCopy == "spec" {
				for i := range results {
					if !strings.HasSuffix(results[i].Cmd, tail) {
						results[i].Cmd += tail
					}
				}
			}

			if len(results) == 0 || (len(results) == 1 && strings.TrimSpace(results[0].Cmd) == strings.TrimSpace(queryForSearch) && !strings.HasSuffix(bufCopy, " ")) {
				b.WriteString(overlay.HideMenu(queryForSearch))
				if !disableGhostText.Load() && overlay.GetPrediction() != "" {
					b.WriteString(overlay.RenderGhostText(bufCopy, false, offsetCopy == 0))
				}
				writeStdout([]byte(b.String()))
				return
			}

			if overlay.IsVisible() {
				b.WriteString(overlay.Clear())
			}
			overlay.SetQueryAndItems(bufCopy, results)
			if offsetCopy > 0 {
				overlay.SetScreenLine(queryForSearch)
			}
		} else {
			if overlay.IsVisible() {
				b.WriteString(overlay.Clear())
			}
		}

		overlay.SetUserNavigated(navCopy)
		if !disableGhostText.Load() {
			b.WriteString(overlay.RenderGhostText(bufCopy, navCopy, offsetCopy == 0))
		}
		currentCmd := overlay.GetCurrentCmd()
		logger.Debugf("RenderOverlay nav: %v, typedQuery: '%s', currentCmd: '%s'", navCopy, overlay.GetTypedQuery(), currentCmd)
		if menuOnlyHidden(config.Get().UI.GhostText, suggestionsEnabled.Load()) {
			// Clear() erases the drawn box without dropping item state, so the
			// ghost text written above still has a suggestion behind it
			b.WriteString(overlay.Clear())
		} else {
			b.WriteString(overlay.Render())
		}
		writeStdout([]byte(b.String()))
	}

	renderOverlayFn.Store(func() {
		renderMu.Lock()
		defer renderMu.Unlock()

		if isExecuting() || (!suggestionsEnabled.Load() && !menuOnlyHidden(config.Get().UI.GhostText, suggestionsEnabled.Load())) {
			if renderTimer != nil {
				renderTimer.Stop()
				renderTimer = nil
			}
			return
		}

		if userNavigated.Load() {
			return
		}

		if renderTimer != nil {
			return
		}
		renderTimer = time.AfterFunc(20*time.Millisecond, func() {
			renderMu.Lock()
			renderTimer = nil
			renderMu.Unlock()
			renderMenuNow()
		})
	})

	if renderer, ok := renderOverlayFn.Load().(func()); ok {
		renderer()
	}

	// reads from stdin and decides what to forward or intercept
	// for most cases, I just handle the already have terminal shortcuts
	// for some shortcuts like tab, enter, shift tab, ctrl r,
	// they have a little bit different behavior to match our tool
	var paste []byte
	for {
		inputSlice := make([]byte, 128)
		n, err := stdinFile.Read(inputSlice)
		if err != nil {
			break
		}

		if n > 0 {
			if isExecuting() {
				paste = nil
				_, _ = ptmx.Write(inputSlice[:n])
				continue
			}

			if paste == nil && n > 2 && inputSlice[0] != '\033' {
				writeStdout([]byte(overlay.HideGhostTextSync()))
				if overlay.IsVisible() {
					writeStdout([]byte(overlay.Clear()))
				}
			}

			shouldOverlayDraw := false
			for i := 0; i < n; i++ {
				b := inputSlice[i]
				intercepted = false

				// A paste may span reads. Its contents are editor input, never Iris keybindings.
				if paste != nil {
					paste = append(paste, b)
					if bytes.HasSuffix(paste, []byte(pasteEnd)) {
						text := string(paste[len(pasteStart) : len(paste)-len(pasteEnd)])
						text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
						bufferMu.Lock()
						line := []rune(naiveBuffer)
						pos := max(0, len(line)-cursorOffset)
						naiveBuffer = string(line[:pos]) + text + string(line[pos:])
						bufferMu.Unlock()
						_, _ = ptmx.Write(paste)
						paste = nil
						shouldOverlayDraw = true
					}
					continue
				}
				if b == '\033' && bytes.HasPrefix(inputSlice[i:n], []byte(pasteStart)) {
					paste = []byte(pasteStart)
					i += len(pasteStart) - 1
					writeStdout([]byte(overlay.ClearAndDisable()))
					userNavigated.Store(false)
					historyPreviewOnly.Store(false)
					shouldOverlayDraw = false
					continue
				}

				// while an auto-update confirm prompt is pending, every
				// byte goes to it instead of normal key handling
				if handleAutoUpdateConfirmKey(b) {
					continue
				}

				if matched, consumed := config.MatchKey(inputSlice[i:], config.Get().Keybindings.ToggleMenu); matched {
					historyPreviewOnly.Store(false)
					intercepted = true
					newVal := !suggestionsEnabled.Load()
					suggestionsEnabled.Store(newVal)
					if !newVal {
						if menuOnlyHidden(config.Get().UI.GhostText, newVal) {
							writeStdout([]byte(overlay.Clear()))
						} else {
							writeStdout([]byte(overlay.ClearAndDisable()))
						}
					} else {
						shouldOverlayDraw = true
					}
					if renderer, ok := renderOverlayFn.Load().(func()); ok {
						renderer()
					}
					i += consumed - 1
					continue
				}

				if matched, consumed := config.MatchKey(inputSlice[i:], config.Get().Keybindings.ToggleMode); matched { // ctrl+r: toggle between command specs and command history
					i += consumed - 1
					intercepted = true
					activeModeMu.Lock()
					if activeMode == "spec" {
						activeMode = "history"
					} else {
						activeMode = "spec"
					}
					saveMode(activeMode)
					activeModeMu.Unlock()
					if userNavigated.Load() {
						bufferMu.Lock()
						safeQuery := historyText(overlay.GetTypedQuery())
						replace := replaceInputLine(safeQuery)
						if replace == nil {
							bufferMu.Unlock()
							continue
						}
						naiveBuffer = safeQuery
						cursorOffset = 0
						bufferMu.Unlock()
						_, _ = ptmx.Write(replace)
					}
					userNavigated.Store(false)
					historyPreviewOnly.Store(false)
					overlay.Show()
					shouldOverlayDraw = true
					continue
				}

				aiToggleKey := config.Get().Keybindings.GetAIToggle()
				if matched, consumed := config.MatchKey(inputSlice[i:], aiToggleKey); matched && aiToggleKey != "" {
					cfg := config.Get()
					if cfg.AI.Enabled {
						intercepted = true
						i += consumed - 1

						if GetCurrentAISuggestion() != nil && overlay.IsVisible() {
							SetCurrentAISuggestion(nil)
							writeStdout([]byte(overlay.ClearAndDisable()))
							if renderer, ok := renderOverlayFn.Load().(func()); ok {
								renderer()
							}
							continue
						}

						bufferMu.Lock()
						currentBuf := naiveBuffer
						bufferMu.Unlock()
						prevCmd, prevCwd, prevExitCode := getPrevRecordedCommandAndExitCode()

						targetCmd := strings.TrimSpace(currentBuf)
						targetExitCode := 0
						targetCwd := spec.GetCWD()
						if targetCmd == "" {
							targetCmd = strings.TrimSpace(prevCmd)
							targetExitCode = prevExitCode
							if prevCwd != "" {
								targetCwd = prevCwd
							}
						}

						if targetCmd != "" {
							if _, ok := cfg.AI.GetActiveProvider(); ok {
								suggestionsEnabled.Store(true)
								aiMu.Lock()
								if aiCancel != nil {
									aiCancel()
								}
								ctx, cancel := context.WithCancel(context.Background())
								aiCancel = cancel
								aiMu.Unlock()

								go func(failedCmd, cwd string, code int, initiatedWithEmptyBuf bool) {
									defer cancel()
									var recentCmds []string
									if hist, err := integration.SearchHistory("", nil); err == nil {
										for j := 0; j < len(hist) && j < 3; j++ {
											recentCmds = append(recentCmds, hist[j].Cmd)
										}
									}
									env := ai.NewEnvSnapshot(cwd, failedCmd, code, recentCmds)
									sugg, err := GetAIEngine().SuggestFix(ctx, failedCmd, code, env)
									if (err != nil || sugg == nil) && !initiatedWithEmptyBuf {
										sugg, err = GetAIEngine().Suggest(ctx, failedCmd, env, "")
									}
									if err != nil || sugg == nil || ctx.Err() != nil {
										return
									}
									if initiatedWithEmptyBuf {
										bufferMu.Lock()
										bufEmptyNow := naiveBuffer == ""
										bufferMu.Unlock()
										if !bufEmptyNow {
											return
										}
									}
									sugg.Source = "ai"
									sugg.Confidence = 100
									SetCurrentAISuggestion(sugg)
									overlay.Show()
									if renderer, ok := renderOverlayFn.Load().(func()); ok {
										renderer()
									}
								}(targetCmd, targetCwd, targetExitCode, currentBuf == "")
								continue
							}
						}
					}
				}

				var isNavUp, isNavDown bool
				var navConsumed int
				if isNavUp, navConsumed = config.MatchKey(inputSlice[i:], config.Get().Keybindings.NavigateUp); !isNavUp {
					isNavDown, navConsumed = config.MatchKey(inputSlice[i:], config.Get().Keybindings.NavigateDown)
				}

				// navigate-closed = "shell" leaves the key to the shell while the
				// menu is closed -- atuin binds Up, and claiming it here is what
				// forces the navigate keys off the arrows entirely.
				navToShell := !overlay.IsVisible() && config.Get().Core.NavigateClosed == "shell"
				if (isNavUp || isNavDown) && !navToShell {
					arrowDir := "down"
					if isNavUp {
						arrowDir = "up"
					}
					handleNavKey(arrowDir)
					i += navConsumed - 1
					continue
				}

				if matched, consumed := config.MatchKey(inputSlice[i:], config.Get().Keybindings.SelectSuggestion); matched && config.Get().Keybindings.SelectSuggestion != "" {
					intercepted = true
					var suggestion spec.Suggestion
					if overlay.IsVisible() {
						suggestion = overlay.GetCurrentSuggestion()
					}
					if suggestion.Cmd != "" {
						activeModeMu.RLock()
						currentMode := activeMode
						activeModeMu.RUnlock()

						bufferMu.Lock()
						newBuffer, newOffset, tail := applyTabCompletion(naiveBuffer, cursorOffset, suggestion, currentMode)
						body := strings.TrimSuffix(newBuffer, tail)
						isDir := strings.HasSuffix(body, "/") || strings.HasSuffix(body, "\\")
						refresh := isDir || (currentMode == "spec" && !suggestion.IsFile)
						replace := replaceInputLine(newBuffer)
						if replace == nil {
							bufferMu.Unlock()
							continue
						}
						naiveBuffer = newBuffer
						for range newOffset {
							replace = append(replace, 0x1b, '[', 'D')
						}
						cursorOffset = newOffset
						if isDir {
							suppressRenderLine = ""
							suppressRenderUntil = time.Time{}
						} else {
							suppressRenderLine = newBuffer
							suppressRenderUntil = time.Now().Add(250 * time.Millisecond)
						}
						bufferMu.Unlock()

						overlay.SetUserNavigated(false)
						userNavigated.Store(false)
						historyPreviewOnly.Store(false)
						if !refresh {
							renderMu.Lock()
							if renderTimer != nil {
								renderTimer.Stop()
								renderTimer = nil
							}
							renderMu.Unlock()
						}
						// Clear the old menu before the shell rewrites the line to avoid stale rows.
						writeStdout([]byte(overlay.ClearAndDisable()))
						_, _ = ptmx.Write(replace)
						shouldOverlayDraw = refresh
					}
					// always consume the full binding atomically so shell native tab completion doesn't fight iris
					i += consumed - 1
					continue
				}

				bufferMu.Lock()
				suppressRenderLine = ""
				suppressRenderUntil = time.Time{}
				bufferMu.Unlock()

				if matchedRight, navConsumed := config.MatchKey(inputSlice[i:], config.Get().Keybindings.NavigateRight); matchedRight && config.Get().Keybindings.NavigateRight != "" {
					rawSeq := append([]byte(nil), inputSlice[i:i+navConsumed]...)
					i += navConsumed - 1
					intercepted = true
					bufferMu.Lock()
					isEmptyQuery := naiveBuffer == "" && (!overlay.IsVisible() || overlay.GetTypedQuery() == "")
					bufferMu.Unlock()
					if isEmptyQuery {
						_, _ = ptmx.Write(rawSeq)
						continue
					}

					bufferMu.Lock()
					atEnd := (cursorOffset == 0)
					ghostText := ""
					if !disableGhostText.Load() {
						ghostText = overlay.GetGhostText(naiveBuffer, atEnd)
					}
					bufferMu.Unlock()

					if len(ghostText) > 0 {
						bufferMu.Lock()
						naiveBuffer += ghostText
						cursorOffset = 0
						bufferMu.Unlock()
						overlay.ClearGhostTextState()
						_, _ = ptmx.Write([]byte(ghostText))
						shouldOverlayDraw = true
						continue
					}

					bufferMu.Lock()
					if naiveBuffer != "" || overlay.IsVisible() {
						cursorOffset--
						if cursorOffset < 0 {
							cursorOffset = 0
						}
						shouldOverlayDraw = true
						userNavigated.Store(false)
					}
					bufferMu.Unlock()
					_, _ = ptmx.Write(rawSeq)
					continue
				}
				if b == 0x0d || b == 0x0a { // enter
					intercepted = true

					if b == 0x0d && i+1 < n && inputSlice[i+1] == 0x0a {
						i++ // consume trailing \n in \r\n to prevent matching ctrl+j
					}

					var selectedCmd string
					var shouldAutoExecute bool
					if overlay.IsVisible() && (config.Get().Core.AutoExecute || userNavigated.Load()) {
						selectedCmd = overlay.GetCurrentCmd()
						if selectedCmd != "" {
							shouldAutoExecute = true
						}
					}

					writeStdout([]byte(overlay.ClearAndDisable()))
					SetCurrentAISuggestion(nil)
					renderMu.Lock()
					if renderTimer != nil {
						renderTimer.Stop()
						renderTimer = nil
					}
					renderMu.Unlock()

					var cmdToSubmit string
					if shouldAutoExecute {
						activeModeMu.RLock()
						currentMode := activeMode
						activeModeMu.RUnlock()
						if currentMode == "spec" {
							s := strings.TrimSpace(selectedCmd)
							if strings.HasSuffix(s, "/") || strings.HasSuffix(s, "\\") {
								selectedCmd = s
							} else {
								selectedCmd = s + " "
							}
						}
						if currentMode == "history" {
							selectedCmd = historyText(selectedCmd)
						} else {
							selectedCmd = sanitizePTYText(selectedCmd)
						}
						bufferMu.Lock()
						replace := replaceInputLine(selectedCmd)
						bufferMu.Unlock()
						if replace == nil {
							continue
						}
						_, _ = ptmx.Write(replace)
						cmdToSubmit = selectedCmd
					} else {
						bufferMu.Lock()
						cmdToSubmit = naiveBuffer
						bufferMu.Unlock()
					}

					if strings.TrimSpace(cmdToSubmit) == "iris reload" {
						if newCfg, err := config.Load(); err == nil {
							config.Init(newCfg)
							disableGhostText.Store(newCfg.UI.GhostText == config.GhostTextOff)
						}
						msg := "echo -e '\\033[32m✓ Iris configuration reloaded successfully.\\033[0m'\r"
						bufferSynced.Store(true)
						bufferMu.Lock()
						replace := shell.ReplaceLine([]byte(msg), cursorOffset)
						naiveBuffer = ""
						cursorOffset = 0
						bufferMu.Unlock()
						_, _ = ptmx.Write(replace)
						activeModeMu.Lock()
						activeMode = loadMode()
						activeModeMu.Unlock()
						disableGhostText.Store(config.Get().UI.GhostText == config.GhostTextOff)
						shouldOverlayDraw = false
						userNavigated.Store(false)
						continue
					}

					bufferSynced.Store(true)
					bufferMu.Lock()
					fullCmd := joinMultilineCommand(pendingMultiline, cmdToSubmit)
					needsMore := spec.NeedsLineContinuation(fullCmd)
					if needsMore {
						pendingMultiline = fullCmd
					} else if submitted == "" && !shellExecuting.Load() {
						// Typeahead for a builtin must not replace the command awaiting confirmation.
						pendingMultiline = ""
						submitted = fullCmd
					}
					naiveBuffer = ""
					cursorOffset = 0
					bufferMu.Unlock()

					if !needsMore {
						isCommandActive.Store(true)
					}
					activeModeMu.Lock()
					activeMode = loadMode()
					activeModeMu.Unlock()
					_, _ = ptmx.Write([]byte{b}) // forward enter to terminal
					disableGhostText.Store(config.Get().UI.GhostText == config.GhostTextOff)
					shouldOverlayDraw = false
					userNavigated.Store(false)
					historyPreviewOnly.Store(false)
					continue
				}

				if b == '\033' {
					if isRel, consumedRel := config.IsKeyRelease(inputSlice[i:]); isRel {
						intercepted = true
						_, _ = ptmx.Write(inputSlice[i : i+consumedRel])
						i += consumedRel - 1
						continue
					}

					isNavUp, navConsumed := config.MatchKey(inputSlice[i:], config.Get().Keybindings.NavigateUp)
					if !isNavUp {
						isNavDown, navConsumed = config.MatchKey(inputSlice[i:], config.Get().Keybindings.NavigateDown)
					}
					if (isNavUp || isNavDown) && !navToShell {
						intercepted = true
						arrowDir := "down"
						if isNavUp {
							arrowDir = "up"
						}
						handleNavKey(arrowDir)
						i += navConsumed - 1
						continue
					}

					// ctrl/alt + arrow is the shell's own word motion: forward it
					// untouched and follow it, rather than falling through to
					// the unknown-sequence path that drops the tracked line.
					if motion, consumed := parseWordMotion(inputSlice[i:]); motion != motionNone {
						intercepted = true
						// the hint sits past the end of the line, so it has to be
						// erased before the cursor leaves: blanking it afterwards
						// lands on the text the cursor moved over
						writeStdout([]byte(overlay.HideGhostTextSync()))
						_, _ = ptmx.Write(inputSlice[i : i+consumed])
						i += consumed - 1
						bufferMu.Lock()
						cursorOffset = wordMotionOffset(getShellName(), naiveBuffer, cursorOffset, motion)
						hasLine := naiveBuffer != ""
						bufferMu.Unlock()
						if hasLine {
							shouldOverlayDraw = true
							userNavigated.Store(false)
						}
						continue
					}

					// handle escape sequences like arrow keys and functional shortcuts
					// left/right arrow cursor tracking
					isLeftRightArrow := false
					if matchedLeft, leftConsumed := config.MatchKey(inputSlice[i:], "left"); matchedLeft {
						intercepted = true
						rawSeq := append([]byte(nil), inputSlice[i:i+leftConsumed]...)
						i += leftConsumed - 1

						bufferMu.Lock()
						isEmptyQuery := naiveBuffer == "" && (!overlay.IsVisible() || overlay.GetTypedQuery() == "")
						bufferMu.Unlock()
						if isEmptyQuery {
							// nothing to track, but the shell may still have
							// a line of its own to move through
							_, _ = ptmx.Write(rawSeq)
							continue
						}

						writeStdout([]byte(overlay.HideGhostTextSync()))
						bufferMu.Lock()
						cursorOffset = min(cursorOffset+1, len([]rune(naiveBuffer)))
						bufferMu.Unlock()
						_, _ = ptmx.Write(rawSeq)
						shouldOverlayDraw = true
						userNavigated.Store(false)
						continue
					} else if matchedRight, navConsumed := config.MatchKey(inputSlice[i:], "right"); matchedRight {
						rawSeq := append([]byte(nil), inputSlice[i:i+navConsumed]...)
						i += navConsumed - 1
						intercepted = true
						bufferMu.Lock()
						isEmptyQuery := naiveBuffer == "" && (!overlay.IsVisible() || overlay.GetTypedQuery() == "") && overlay.GetPrediction() == ""
						bufferMu.Unlock()
						if isEmptyQuery {
							_, _ = ptmx.Write(rawSeq)
							continue
						}

						bufferMu.Lock()
						bufSnap := naiveBuffer
						atEnd := (cursorOffset == 0)
						predCmd := ""
						if !disableGhostText.Load() && config.Get().Core.Prediction && atEnd {
							predCmd = overlay.GetPrediction()
						}
						bufferMu.Unlock()

						trimmedBuf := strings.TrimSpace(bufSnap)
						isRelatedPred := bufSnap == "" || (trimmedBuf != "" && strings.HasPrefix(strings.ToLower(predCmd), strings.ToLower(trimmedBuf)))
						if predCmd != "" && isRelatedPred && predCmd != bufSnap {
							writeStdout([]byte(overlay.ClearAndDisable()))
							bufferMu.Lock()
							replace := replaceInputLine(predCmd)
							if replace != nil {
								naiveBuffer = predCmd
								cursorOffset = 0
							}
							bufferMu.Unlock()
							if replace != nil {
								userNavigated.Store(false)
								historyPreviewOnly.Store(false)
								_, _ = ptmx.Write(replace)
							}
							continue
						}

						writeStdout([]byte(overlay.HideGhostTextSync()))
						bufferMu.Lock()
						if naiveBuffer != "" || overlay.IsVisible() {
							if cursorOffset > 0 {
								cursorOffset--
							}
							shouldOverlayDraw = true
							userNavigated.Store(false)
						}
						bufferMu.Unlock()
						_, _ = ptmx.Write(rawSeq)
						isLeftRightArrow = true
					}

					if !intercepted {
						isStandaloneEsc := n == 1 && b == '\033'
						if isStandaloneEsc {
							activeModeMu.RLock()
							isHistMode := activeMode == "history"
							activeModeMu.RUnlock()
							if overlay.IsVisible() && isHistMode && userNavigated.Load() && !historyPreviewOnly.Load() {
								intercepted = true
								historyPreviewOnly.Store(true)
								typedQuery := historyText(overlay.GetTypedQuery())
								bufferMu.Lock()
								replace := replaceInputLine(typedQuery)
								if replace == nil {
									bufferMu.Unlock()
									continue
								}
								naiveBuffer = typedQuery
								cursorOffset = 0
								bufferMu.Unlock()

								overlay.SetCursorOffset(0)
								overlay.SetScreenLine(typedQuery)
								writeStdout([]byte(overlay.HideGhostTextSync()))

								draw := func() {
									var sb strings.Builder
									if !disableGhostText.Load() {
										sb.WriteString(overlay.RenderGhostText(typedQuery, true, true))
									}
									sb.WriteString(overlay.Render())
									writeStdout([]byte(sb.String()))
								}
								drawAfterEcho(typedQuery, draw)
								_, _ = ptmx.Write(replace)
								continue
							}
							if overlay.IsVisible() || historyPreviewOnly.Load() {
								intercepted = true
								historyPreviewOnly.Store(false)
								userNavigated.Store(false)
								renderMu.Lock()
								if renderTimer != nil {
									renderTimer.Stop()
									renderTimer = nil
								}
								renderMu.Unlock()
								deferredDrawMu.Lock()
								echoWant = nil
								if deferredDrawTimer != nil {
									deferredDrawTimer.Stop()
									deferredDrawTimer = nil
								}
								deferredDrawMu.Unlock()

								writeStdout([]byte(overlay.ClearAndDisable()))
								disableGhostText.Store(true)
								continue
							}
							historyPreviewOnly.Store(false)
							userNavigated.Store(false)
						}
						writeStdout([]byte(overlay.ClearAndDisable()))
						disableGhostText.Store(true)

						if !isLeftRightArrow && !isStandaloneEsc {
							bufferSynced.Store(false)
							bufferMu.Lock()
							naiveBuffer = ""
							cursorOffset = 0
							bufferMu.Unlock()
						}

						_, _ = ptmx.Write([]byte{b})
						for j := i + 1; j < n; j++ {
							char := inputSlice[j]
							_, _ = ptmx.Write([]byte{char})
							i = j
							if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || char == '~' {
								break
							}
						}
					}
					continue
				}
				if b == 0x03 || b == 0x15 { // ctrl+c, ctrl+u
					historyPreviewOnly.Store(false)
					intercepted = true
					writeStdout([]byte(overlay.ClearAndDisable()))
					SetCurrentAISuggestion(nil)
					renderMu.Lock()
					if renderTimer != nil {
						renderTimer.Stop()
						renderTimer = nil
					}
					renderMu.Unlock()
					isCommandActive.Store(false)
					bufferSynced.Store(true)
					_, _ = ptmx.Write([]byte{b})
					bufferMu.Lock()
					naiveBuffer = ""
					cursorOffset = 0
					if b == 0x03 {
						pendingMultiline = ""
						submitted = ""
					}
					bufferMu.Unlock()
					activeModeMu.Lock()
					activeMode = loadMode()
					activeModeMu.Unlock()
					disableGhostText.Store(config.Get().UI.GhostText == config.GhostTextOff)
					shouldOverlayDraw = false
					userNavigated.Store(false)
					historyPreviewOnly.Store(false)
					continue
				}

				if !intercepted {
					historyPreviewOnly.Store(false)
					bufferMu.Lock()
					decision := HandleAutoclose(b, naiveBuffer, cursorOffset, config.Get().Core.AutoClose, n > 1, isAltScreenActive.Load(), bufferSynced.Load())
					if decision.Action != AutocloseNone {
						naiveBuffer = decision.NewBuffer
						cursorOffset = decision.NewOffset
						isEmptyNow := len(naiveBuffer) == 0
						bufferMu.Unlock()

						writeStdout([]byte(overlay.HideGhostTextSync()))
						_, _ = ptmx.Write(decision.PtySequence)
						if isEmptyNow {
							writeStdout([]byte(overlay.ClearAndDisable()))
							SetCurrentAISuggestion(nil)
							userNavigated.Store(false)
						} else {
							shouldOverlayDraw = true
							userNavigated.Store(false)
							overlay.SetUserNavigated(false)
						}
						continue
					}
					bufferMu.Unlock()

					_, _ = ptmx.Write([]byte{b})
					// we handle line editing keys manually to keep naiveBuffer in sync
					// since terminal is in raw mode, we must update our state for every change
					switch b {
					case 0x01: // ctrl+a: move to beginning of line
						bufferMu.Lock()
						cursorOffset = utf8.RuneCountInString(naiveBuffer)
						if naiveBuffer != "" || overlay.IsVisible() {
							shouldOverlayDraw = true
						}
						bufferMu.Unlock()
						userNavigated.Store(false)
					case 0x05: // ctrl+e: move to end of line
						bufferMu.Lock()
						cursorOffset = 0
						if naiveBuffer != "" || overlay.IsVisible() {
							shouldOverlayDraw = true
						}
						bufferMu.Unlock()
						userNavigated.Store(false)

					case 127, 0x08: // backspace: remove character
						bufferMu.Lock()
						wasEmpty := len(naiveBuffer) == 0
						if !wasEmpty {
							runes := []rune(naiveBuffer)
							if cursorOffset <= 0 {
								if len(runes) > 0 {
									naiveBuffer = string(runes[:len(runes)-1])
								}
								cursorOffset = 0
							} else {
								if cursorOffset > len(runes) {
									cursorOffset = len(runes)
								}
								pos := len(runes) - cursorOffset
								if pos > 0 && pos <= len(runes) {
									naiveBuffer = string(append(runes[:pos-1], runes[pos:]...))
								}
							}
						}
						isEmptyNow := len(naiveBuffer) == 0
						bufferMu.Unlock()

						if wasEmpty || isEmptyNow {
							writeStdout([]byte(overlay.ClearAndDisable()))
							SetCurrentAISuggestion(nil)
							userNavigated.Store(false)
							if isEmptyNow && config.Get().Core.Prediction {
								if config.Get().UI.GhostText != config.GhostTextOff {
									disableGhostText.Store(false)
								}
								shouldOverlayDraw = true
							}
							continue
						}
						shouldOverlayDraw = true
						userNavigated.Store(false)
					case 0x17: // ctrl+w: delete the last word in the buffer
						bufferMu.Lock()
						wasEmpty := len(naiveBuffer) == 0
						trimBuf := strings.TrimRight(naiveBuffer, " ")
						lastSpace := strings.LastIndex(trimBuf, " ")
						if lastSpace >= 0 {
							naiveBuffer = trimBuf[:lastSpace+1]
						} else {
							naiveBuffer = ""
						}
						cursorOffset = 0
						isEmptyNow := len(naiveBuffer) == 0
						bufferMu.Unlock()

						if wasEmpty || isEmptyNow {
							writeStdout([]byte(overlay.ClearAndDisable()))
							SetCurrentAISuggestion(nil)
							userNavigated.Store(false)
							if isEmptyNow && config.Get().Core.Prediction {
								if config.Get().UI.GhostText != config.GhostTextOff {
									disableGhostText.Store(false)
								}
								shouldOverlayDraw = true
							}
							continue
						}
						shouldOverlayDraw = true
						userNavigated.Store(false)
					case 0x0c: // ctrl+l: clear screen but keep buffer and redraw menu
						shouldOverlayDraw = true
						userNavigated.Store(false)
					default:
						// track normal printable characters in the buffer for matching
						if b >= 32 && b != 127 {
							// expand alias on space, but only when typing manually (not pasting)
							// and only if expand-alias configuration is enabled
							bufferMu.Lock()
							isSpaceAlias := config.Get().Core.ExpandAlias && b == ' ' && naiveBuffer != "" && !strings.Contains(naiveBuffer, " ")
							var target string
							var ok bool
							if isSpaceAlias {
								target, ok = spec.GetAlias(naiveBuffer)
							}
							bufferMu.Unlock()

							if isSpaceAlias && ok {
								bufferMu.Lock()
								replace := shell.ReplaceLine([]byte(target+" "), cursorOffset)
								naiveBuffer = target + " "
								cursorOffset = 0
								bufferMu.Unlock()
								writeStdout([]byte(overlay.HideGhostTextSync()))
								// clear the current alias and replace it with the full command
								_, _ = ptmx.Write(replace)
								shouldOverlayDraw = true
								continue
							}
							bufferMu.Lock()
							pos := len(naiveBuffer)
							for j := 0; j < cursorOffset && pos > 0; j++ {
								_, size := utf8.DecodeLastRuneInString(naiveBuffer[:pos])
								pos -= size
							}
							// Keep UTF-8 bytes intact even when a rune spans PTY reads.
							naiveBuffer = naiveBuffer[:pos] + string(inputSlice[i:i+1]) + naiveBuffer[pos:]
							bufferMu.Unlock()
							shouldOverlayDraw = true
							userNavigated.Store(false)
							overlay.SetUserNavigated(false)
						}
					}
				}
			}
			if shouldOverlayDraw {
				if renderer, ok := renderOverlayFn.Load().(func()); ok {
					renderer()
				}
			}
		}
	}
}
