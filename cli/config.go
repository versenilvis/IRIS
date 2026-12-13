package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
	"github.com/spf13/cobra"
	"github.com/versenilvis/iris/internal/config"
)

var ConfigCmd = &cobra.Command{
	Use:   "config",
	Short: "manage iris configuration",
}

var ConfigInitCmd = &cobra.Command{
	Use:   "init",
	Short: "initialize default configuration file with comments",
	Run: func(cmd *cobra.Command, args []string) {
		path, err := config.ConfigPath()
		if err != nil {
			fmt.Printf("failed to get config path: %v\n", err)
			return
		}

		if _, statErr := os.Stat(path); statErr == nil {
			fmt.Printf("config file already exists at %s\n", path)
			return
		}

		_ = os.MkdirAll(filepath.Dir(path), 0755)

		defaultContent := `# ~/.config/iris/config.toml
# iris configuration file

[core]
# schema version
# do not edit this field manually
version = 1

# override shell: "bash", "zsh", "fish", keep empty for auto detection
shell = ""

# run the selected shell as a login shell
shell-login = false

# startup mode: "last", "spec", "history"
# "last" = remember last mode used
mode = "last"

# enable debug logging
debug = false

# expand aliases on space and in the suggestion menu
expand-alias = true

# automatically execute command after accepting suggestion
auto-execute = false

# automatically close brackets and quotes
# conflicts with shell autopair plugins (e.g. zsh-autopair, fish autopair), do not enable both
auto-close = false

# 0 = IRIS history, 1 = atuin history only, 2 = atuin history + IRIS history
atuin-history = 0

# custom atuin database path (leave empty for default)
atuin-db-path = ""

# probe unknown binaries with ` + "`__complete`" + ` for Cobra-based CLI suggestions.
cobra-probe-enabled = true

# include command spec suggestions while in history mode
spec-in-history = true

# what navigate-up/navigate-down do while the menu is closed:
# "history" = browse iris history, "shell" = leave the key to the shell (e.g. atuin)
navigate-closed = "history"

# predict next command based on learned command sequences
prediction = true

[ui]
# visual style: "modern" (icons, category pills, shortcut footer) or "classic" (minimalist, centered number, no icons)
style = "modern"

# enable Nerd Fonts icons in overlay menu
nerd-fonts = true

# show hidden files with dot prefix
hidden-files = false

# 0 = off, 1 = on, 2 = ghost text only (menu opens on toggle key)
# legacy true/false still accepted
ghost-text = 1

# maximum suggestions to display
max-suggestions = 100

# maximum suggestion rows shown in the menu
max-height = 6

# overlay width, as columns (80) or a share of the terminal ("80%")
# 0 keeps the built-in default width
max-width = 0

[git]
# hide current branch in checkout/switch list
filter-active-branch = true

# merge remote and local branches with same name
deduplicate-branches = true

[updater]
# check for updates on startup
check-on-startup = true

# update channel: "stable", "nightly"
channel = "stable"

# interval between update checks, e.g. "24h", "6h", "30m"
check-interval = "24h"

# 0 = off (default, notify only), 1 = auto-install, 2 = always confirm first
auto-update = 0

[zoxide]
# also complete cd from zoxide's frecency database, not just the
# children of the current directory (requires zoxide on PATH)
extend-cd = false

[keybindings]
toggle-mode = "ctrl+r"
toggle-menu = "shift+tab"
select = "tab"
navigate-up = "up"
navigate-down = "down"
navigate-right = "right"

`
		err = os.WriteFile(path, []byte(defaultContent), 0644)
		if err != nil {
			fmt.Printf("failed to write config file: %v\n", err)
			return
		}
		fmt.Printf("initialized config file at %s\n", path)
	},
}

var ConfigShowCmd = &cobra.Command{
	Use:   "show",
	Short: "show the resolved configuration",
	Run: func(cmd *cobra.Command, args []string) {
		enc := toml.NewEncoder(cmd.OutOrStdout())
		if err := enc.Encode(config.Get()); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "failed to encode config: %v\n", err)
		}
	},
}

func init() {
	ConfigCmd.AddCommand(ConfigInitCmd)
	ConfigCmd.AddCommand(ConfigShowCmd)
}
