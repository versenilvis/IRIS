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
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/versenilvis/iris/cli"
	_ "github.com/versenilvis/iris/commands"
	"github.com/versenilvis/iris/internal/config"
	"github.com/versenilvis/iris/internal/logger"
	"github.com/versenilvis/iris/spec"
	"golang.org/x/term"
)

var (
	rootCmd = &cobra.Command{
		Use:   "iris",
		Short: "IRIS is an awesome cli auto-completion tool",
		Long: `IRIS (a.k.a Intelligent Real-time Input Suggestion) is a shell auto-autocompletion tool.
It works exactly like coding editor suggestion menu drop down.`,
		Run: func(cmd *cobra.Command, args []string) {
			defer func() {
				if r := recover(); r != nil {
					WriteCrashLog(r)
					restoreTerminal()
					printCrashNotice()
					startRescueShell()
					os.Exit(2)
				}
			}()
			if pidStr := os.Getenv("IRIS_PID"); pidStr != "" {
				if pid, err := strconv.Atoi(pidStr); err == nil && pid > 0 {
					if logDir, err := config.CachePath(); err == nil {
						argsFile := filepath.Join(logDir, "reload-args")
						_ = os.WriteFile(argsFile, []byte(strings.Join(os.Args[1:], "\n")), 0600)
					}
					_ = syscall.Kill(pid, syscall.SIGUSR1)
					fmt.Println("\r\033[K\033[36m[IRIS] Sent reload signal to parent session.\033[0m")
					return
				}
			}
			runWrapper()
		},
	}
	shellFlag          string
	configDirFlagValue string
	shellLoginFlag     bool
	debugMode          bool
)

func init() {
	rootCmd.PersistentFlags().StringVarP(&shellFlag, "shell", "s", "", "shell to use (bash, zsh, fish)")
	rootCmd.PersistentFlags().BoolVar(&shellLoginFlag, "shell-login", false, "run the selected shell as a login shell")
	rootCmd.PersistentFlags().BoolVarP(&debugMode, "debug", "d", false, "enable debug logging to iris.log")
	// read before cobra parses, in scanConfigDirFlag; registered so --help
	// lists it and parsing does not reject it
	rootCmd.PersistentFlags().StringVar(&configDirFlagValue, "config-dir", "", "directory holding config.toml and theme.toml (env: "+config.ConfigDirEnv+")")

	rootCmd.PersistentPreRun = func(cmd *cobra.Command, args []string) {
		if shellFlag != "" {
			config.Get().Core.Shell = shellFlag
		}
		if cmd.Flags().Changed("shell-login") {
			config.Get().Core.ShellLogin = shellLoginFlag
		}
		logDir, err := config.CachePath()
		if err == nil {
			logger.Init(filepath.Join(logDir, "iris.log"), debugMode || config.Get().Core.Debug)
			logger.Infof("IRIS session started: os=%s, arch=%s, go=%s, pid=%d", runtime.GOOS, runtime.GOARCH, runtime.Version(), os.Getpid())
			cfg := config.Get()
			logger.Debugf("IRIS loaded config: shell=%q, shell-login=%v, mode=%q, ghost-text=%v, max-suggestions=%d", cfg.Core.Shell, cfg.Core.ShellLogin, cfg.Core.Mode, cfg.UI.GhostText, cfg.UI.MaxSuggestions)
		}
		_ = spec.LoadSpecs(spec.GetCachedSpecsDir(), spec.GetUserSpecsDir())
	}
	cli.Register(rootCmd, Version)
}

// relayWatchdogCWD reads null-delimited cwd updates the wrapper relays over
// r and applies each one to the watchdog's own working directory.
func relayWatchdogCWD(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Split(nullTokenSplit)
	for scanner.Scan() {
		syncProcessCWD(scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		logger.Errorf("watchdog cwd relay scanner error: %v", err)
	}
}

// runWatchdog spawns the watchdog parent process
func runWatchdog() {
	exe, err := os.Executable()
	if err != nil {
		runOriginal()
		return
	}

	cmdStdin := os.Stdin
	if !term.IsTerminal(int(cmdStdin.Fd())) {
		if tty, ttyErr := os.OpenFile("/dev/tty", os.O_RDWR, 0); ttyErr == nil {
			cmdStdin = tty
		}
	}

	// save original terminal settings in parent process if Stdin is a terminal
	var watchdogOldState *term.State
	if term.IsTerminal(int(cmdStdin.Fd())) {
		var errState error
		watchdogOldState, errState = term.MakeRaw(int(cmdStdin.Fd()))
		if errState == nil {
			_ = term.Restore(int(cmdStdin.Fd()), watchdogOldState)
		}
	}

	r, w, err := os.Pipe()
	if err != nil {
		runOriginal()
		return
	}

	cmd := exec.CommandContext(context.Background(), exe, os.Args[1:]...)
	cmd.Env = append(os.Environ(), "IRIS_IS_CHILD=true")
	cmd.Stdin = cmdStdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = w
	setWatchdogSysProcAttr(cmd)

	// give the wrapper a pipe to relay the shell's cwd back to the watchdog
	// so it doesn't stay stuck at its initial working directory
	// the watchdog holds the outer tty, so it's the process external tools
	// inspect to resolve this session's cwd.
	cwdR, cwdW, cwdErr := os.Pipe()
	if cwdErr == nil {
		cwdFD := 3 + len(cmd.ExtraFiles)
		cmd.ExtraFiles = append(cmd.ExtraFiles, cwdW)
		cmd.Env = append(cmd.Env, fmt.Sprintf("IRIS_WATCHDOG_CWD_FD=%d", cwdFD))
	}

	err = cmd.Start()
	if err != nil {
		runOriginal()
		return
	}

	sigWatchdog := make(chan os.Signal, 2)
	signal.Notify(sigWatchdog, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigWatchdog)
	go func() {
		s, ok := <-sigWatchdog
		if !ok || cmd.Process == nil {
			return
		}
		// forward termination signals so child exits before parent watchdog dies
		_ = cmd.Process.Signal(s)
		time.Sleep(500 * time.Millisecond)
		_ = cmd.Process.Kill()
	}()

	_ = w.Close()
	if cwdErr == nil {
		_ = cwdW.Close()
		go relayWatchdogCWD(cwdR)
	}

	// copy child stderr to both our buffer and the real stderr, filtering out panics
	var stderrBuf bytes.Buffer
	origStderr := os.Stderr
	tempBuf := make([]byte, 1024)
	suppress := false
	for {
		n, errRead := r.Read(tempBuf)
		if n > 0 {
			_, _ = stderrBuf.Write(tempBuf[:n])
			if stderrBuf.Len() > 64*1024 {
				// discard oldest bytes to avoid memory leak
				over := stderrBuf.Len() - 64*1024
				_ = stderrBuf.Next(over)
			}
			if !suppress {
				currentContent := stderrBuf.Bytes()
				searchStart := 0
				if len(currentContent) > n+12 {
					searchStart = len(currentContent) - (n + 12)
				}
				searchSlice := currentContent[searchStart:]
				idxPanic := bytes.Index(searchSlice, []byte("panic:"))
				idxFatal := bytes.Index(searchSlice, []byte("fatal error:"))
				triggerIdx := -1
				if idxPanic != -1 {
					triggerIdx = searchStart + idxPanic
				} else if idxFatal != -1 {
					triggerIdx = searchStart + idxFatal
				}

				if triggerIdx != -1 {
					suppress = true
					printedLen := len(currentContent) - n
					if triggerIdx > printedLen {
						_, _ = origStderr.Write(currentContent[printedLen:triggerIdx])
					}
				} else {
					_, _ = origStderr.Write(tempBuf[:n])
				}
			}
		}
		if errRead != nil {
			break
		}
	}

	// check if child exited abnormally or crashed
	errWait := cmd.Wait()
	if errWait != nil {
		content := stderrBuf.Bytes()
		if bytes.Contains(content, []byte("panic:")) || bytes.Contains(content, []byte("fatal error:")) {
			WriteCrashLog(string(content))
			// restore terminal state if watchdog saved it
			if watchdogOldState != nil {
				_ = term.Restore(int(cmdStdin.Fd()), watchdogOldState)
			}
			printCrashNotice()
			startRescueShell()
			os.Exit(2)
		}

		if exitErr, ok := errors.AsType[*exec.ExitError](errWait); ok {
			os.Exit(exitErr.ExitCode())
		}
		os.Exit(1)
	}
}

// runOriginal runs the normal command execution
func runOriginal() {
	if os.Getenv("IRIS_RELOADED") == "true" {
		fmt.Printf("\r\033[K\033[35m[IRIS] reloading...\033[0m\n")
		_ = os.Unsetenv("IRIS_RELOADED")
	}

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// configDirFlag is the long form of the flag; scanConfigDirFlag reads it
// straight out of os.Args because config.Load() runs before cobra parses
// anything, so the cobra flag value is not available yet.
const configDirFlag = "--config-dir"

// scanConfigDirFlag returns the --config-dir value, supporting both
// "--config-dir X" and "--config-dir=X".
func scanConfigDirFlag(args []string) (string, bool) {
	for i, arg := range args {
		if value, ok := strings.CutPrefix(arg, configDirFlag+"="); ok {
			return value, true
		}
		if arg == configDirFlag && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

// failConfigDir reports an unusable config dir and stops. The init script
// exports IRIS_ACTIVE_SHELL immediately before `exec iris`, so when it is set
// iris has replaced the user's shell and exiting would close the terminal --
// hand them a plain shell instead of a dead window.
func failConfigDir(err error) {
	fmt.Fprintf(os.Stderr, "\r\n\033[31m[IRIS] %v\033[0m\r\n", err)
	if os.Getenv("IRIS_ACTIVE_SHELL") != "" {
		fmt.Fprintf(os.Stderr, "\033[33m[IRIS] starting your shell without iris.\033[0m\r\n")
		startRescueShell()
	}
	os.Exit(1)
}

func Execute() {
	fromFlag := false
	if dir, ok := scanConfigDirFlag(os.Args[1:]); ok {
		_ = os.Setenv(config.ConfigDirEnv, dir)
		fromFlag = true
	}
	if _, dirErr := config.ConfigDir(); dirErr != nil {
		if badDir, ok := errors.AsType[*config.ConfigDirError](dirErr); ok {
			if fromFlag {
				badDir.Source = configDirFlag
			}
			failConfigDir(badDir)
		}
	}

	_ = config.MigrateFromLegacyJSON()
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[IRIS] config error: %v\n", err)
	}
	config.Init(cfg)

	if os.Getenv("IRIS_IS_CHILD") != "true" {
		runWatchdog()
		return
	}

	runOriginal()
}
