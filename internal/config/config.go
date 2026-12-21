package config

import (
	"encoding"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BurntSushi/toml"
)

type Duration time.Duration

// ghost-text was a bool before it grew a third mode, so old configs must keep loading
type GhostTextMode int

func (g *GhostTextMode) UnmarshalTOML(val any) error {
	switch v := val.(type) {
	case bool:
		if v {
			*g = GhostTextOn
		} else {
			*g = GhostTextOff
		}
	case int64:
		*g = GhostTextMode(v)
	default:
		return fmt.Errorf("ghost-text must be a boolean or integer")
	}
	return nil
}

const (
	GhostTextOff GhostTextMode = iota
	GhostTextOn
	GhostTextIndividual
)

var (
	_ encoding.TextUnmarshaler = (*Duration)(nil)
	_ encoding.TextMarshaler   = (*Duration)(nil)
)

func (d *Duration) UnmarshalText(text []byte) error {
	dur, err := time.ParseDuration(string(text))
	if err != nil {
		return err
	}
	*d = Duration(dur)
	return nil
}

func (d Duration) MarshalText() ([]byte, error) {
	return []byte(time.Duration(d).String()), nil
}

type CoreConfig struct {
	Version     int    `toml:"version"`
	Shell       string `toml:"shell"`
	ShellLogin  bool   `toml:"shell-login"`
	Mode        string `toml:"mode"`
	Debug       bool   `toml:"debug"`
	ExpandAlias bool   `toml:"expand-alias"`
	AutoExecute bool   `toml:"auto-execute"`
	AutoClose   bool   `toml:"auto-close"`
	// 0 = IRIS history, 1 = atuin only, 2 = atuin + IRIS
	Atuin             int    `toml:"atuin-history"`
	AtuinDBPath       string `toml:"atuin-db-path"`
	CobraProbeEnabled bool   `toml:"cobra-probe-enabled"`
	SpecInHistory     bool   `toml:"spec-in-history"`
	// NavigateClosed decides what the navigate keys do while the suggestion
	// menu is closed: "history" browses iris' own merged history (the default),
	// "shell" forwards the key to the shell instead.
	//
	// Forwarding matters when the navigate keys are left on the arrows and
	// something else already owns them at the prompt -- atuin binds Up, for
	// instance. Without it the only way to keep that binding is to move iris
	// onto other keys, which costs arrow-key navigation of the menu entirely.
	NavigateClosed string `toml:"navigate-closed"`
	Prediction     bool   `toml:"prediction"`
}

type UIConfig struct {
	Style            string        `toml:"style"`
	GhostText        GhostTextMode `toml:"ghost-text"`
	ShowHiddenFiles  bool          `toml:"hidden-files"`
	MaxSuggestions   int           `toml:"max-suggestions"`
	MaxHeight        int           `toml:"max-height"`
	MaxWidth         Width         `toml:"max-width"`
	NerdFonts        bool          `toml:"nerd-fonts"`
}

type GitConfig struct {
	FilterActiveBranch  bool `toml:"filter-active-branch"`
	DeduplicateBranches bool `toml:"deduplicate-branches"`
}

type UpdaterConfig struct {
	CheckOnStartup bool     `toml:"check-on-startup"`
	Channel        string   `toml:"channel"`
	CheckInterval  Duration `toml:"check-interval"`
	// AutoUpdate: 0 = off (default), 1 = auto-install, 2 = always confirm first
	AutoUpdate int `toml:"auto-update"`
}

type KeybindingsConfig struct {
	ToggleMode       string `toml:"toggle-mode"`
	ToggleMenu       string `toml:"toggle-menu"`
	SelectSuggestion string `toml:"select"`
	NavigateUp       string `toml:"navigate-up"`
	NavigateDown     string `toml:"navigate-down"`
	NavigateRight    string `toml:"navigate-right"`
	AIToggle         string `toml:"ai-toggle"`
	AIFix            string `toml:"ai-fix"`
}

func (k *KeybindingsConfig) GetAIToggle() string {
	if k.AIToggle != "" {
		return k.AIToggle
	}
	return k.AIFix
}

type ZoxideConfig struct {
	// ExtendCd adds zoxide's frecency database to `cd` completions.
	//
	// Without it `cd` only offers direct children of the current directory,
	// because that is all the file generator walks -- so `cd proj` finds
	// nothing unless you are already standing in the parent. With it, any
	// directory zoxide has seen is reachable by name from anywhere, which is
	// what `cd` is usually wanted for.
	//
	// Off by default: it shells out to zoxide, and the suggestions are absolute
	// paths from outside the current directory, which is a real change in what
	// `cd` offers.
	ExtendCd bool `toml:"extend-cd"`
}

type SuggestOnEmptyConfig struct {
	Enabled       bool `toml:"enabled"`
	DebounceMS    int  `toml:"debounce_ms"`
	MinIntervalMS int  `toml:"min_interval_ms"`
}

type ProviderConfig struct {
	InheritedFrom    string         `toml:"inherited_from"`
	Endpoint         string         `toml:"endpoint"`
	APIKey           string         `toml:"api_key"`
	APIKeyEnv        string         `toml:"api_key_env"`
	Model            string         `toml:"model"`
	TimeoutMS        int            `toml:"timeout_ms"`
	ExtraRequestBody map[string]any `toml:"extra_request_body"`
}

type AIConfig struct {
	Enabled        bool                      `toml:"enabled"`
	Auto           *bool                     `toml:"auto"`
	Provider       string                    `toml:"provider"`
	DebounceMS     int                       `toml:"debounce_ms"`
	MinIntervalMS  int                       `toml:"min_interval_ms"`
	Providers      map[string]ProviderConfig `toml:"providers"`
	SuggestOnEmpty SuggestOnEmptyConfig      `toml:"suggest_on_empty"`
}

func (c *AIConfig) IsAuto(aiToggleKey string) bool {
	if !c.Enabled {
		return false
	}
	if c.Auto != nil {
		return *c.Auto
	}
	return aiToggleKey == ""
}

func (c *AIConfig) GetActiveProvider() (ProviderConfig, bool) {
	if c.Providers == nil {
		return ProviderConfig{}, false
	}
	p, ok := c.Providers[c.Provider]
	return p, ok
}

func (p *ProviderConfig) GetAPIKey() string {
	if p.APIKey != "" {
		return p.APIKey
	}
	if p.APIKeyEnv != "" {
		return os.Getenv(p.APIKeyEnv)
	}
	return ""
}

type Config struct {
	Core        CoreConfig        `toml:"core"`
	UI          UIConfig          `toml:"ui"`
	Git         GitConfig         `toml:"git"`
	Updater     UpdaterConfig     `toml:"updater"`
	AI          AIConfig          `toml:"ai"`
	Zoxide      ZoxideConfig      `toml:"zoxide"`
	Keybindings KeybindingsConfig `toml:"keybindings"`
}

var (
	activeConfig atomic.Pointer[Config]
	once         sync.Once
)

func Get() *Config {
	once.Do(func() {
		if activeConfig.Load() == nil {
			activeConfig.Store(DefaultConfig())
		}
	})
	return activeConfig.Load()
}

func Init(cfg *Config) {
	activeConfig.Store(cfg)
	once.Do(func() {})
}

func AutoDetectConfigChange(onReload func(cfg *Config)) {
	cfgPath, err := ConfigPath()
	if err != nil {
		return
	}
	themePath, _ := ThemePath()

	go func() {
		statMod := func(p string) time.Time {
			if info, err := os.Stat(p); err == nil {
				return info.ModTime()
			}
			return time.Time{}
		}
		cfgLast := statMod(cfgPath)
		themeLast := statMod(themePath)
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			changed := false
			cfgMod := statMod(cfgPath)
			if !cfgLast.IsZero() && cfgMod.After(cfgLast) {
				cfgLast = cfgMod
				changed = true
			} else if cfgLast.IsZero() {
				cfgLast = cfgMod
			}
			if themePath != "" {
				themeMod := statMod(themePath)
				if !themeLast.IsZero() && (themeMod.After(themeLast) || themeMod.IsZero()) {
					themeLast = themeMod
					changed = true
				} else if themeLast.IsZero() {
					themeLast = themeMod
				}
			}
			if changed {
				if newCfg, err := Load(); err == nil {
					Init(newCfg)
					if onReload != nil {
						onReload(newCfg)
					}
				}
			}
		}
	}()
}

func Load() (*Config, error) {
	cfg := DefaultConfig()

	path, err := ConfigPath()
	if err == nil {
		if _, statErr := os.Stat(path); statErr == nil {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return cfg, fmt.Errorf("config: read %s: %w", path, readErr)
			}
			if _, decodeErr := toml.Decode(string(data), cfg); decodeErr != nil {
				return cfg, fmt.Errorf("config: parse %s: %w", path, decodeErr)
			}
		}
	}

	if themePath, err := ThemePath(); err == nil {
		LoadTheme(themePath)
	}

	applyEnv(cfg)

	// fallback for empty keybindings
	if cfg.Keybindings.ToggleMode == "" {
		cfg.Keybindings.ToggleMode = "ctrl+r"
	}
	if cfg.Keybindings.ToggleMenu == "" {
		cfg.Keybindings.ToggleMenu = "shift+tab"
	}
	if cfg.Keybindings.SelectSuggestion == "" {
		cfg.Keybindings.SelectSuggestion = "tab"
	}
	if cfg.Core.NavigateClosed == "" {
		cfg.Core.NavigateClosed = "history"
	}
	if cfg.Keybindings.NavigateUp == "" {
		cfg.Keybindings.NavigateUp = "up"
	}
	if cfg.Keybindings.NavigateDown == "" {
		cfg.Keybindings.NavigateDown = "down"
	}
	if cfg.Keybindings.NavigateRight == "" {
		cfg.Keybindings.NavigateRight = "right"
	}

	if err := validate(cfg); err != nil {
		return cfg, fmt.Errorf("config: invalid value: %w", err)
	}

	return cfg, nil
}

func Save(cfg *Config) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}

	err = os.MkdirAll(filepath.Dir(path), 0755)
	if err != nil {
		return err
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer file.Close()

	enc := toml.NewEncoder(file)
	if err := enc.Encode(cfg); err != nil {
		return err
	}

	return nil
}

func validate(cfg *Config) error {
	validModes := map[string]bool{"last": true, "spec": true, "history": true}
	if cfg.Core.Mode != "" && !validModes[cfg.Core.Mode] {
		return fmt.Errorf("core.mode: invalid value %q (want: last|spec|history)", cfg.Core.Mode)
	}

	validShells := map[string]bool{"": true, "bash": true, "zsh": true, "fish": true}
	if !validShells[cfg.Core.Shell] {
		return fmt.Errorf("core.shell: invalid value %q (want: bash|zsh|fish)", cfg.Core.Shell)
	}

	validChannels := map[string]bool{"stable": true, "nightly": true}
	if !validChannels[cfg.Updater.Channel] {
		return fmt.Errorf("updater.channel: invalid value %q (want: stable|nightly)", cfg.Updater.Channel)
	}

	if cfg.Updater.AutoUpdate < 0 || cfg.Updater.AutoUpdate > 2 {
		return fmt.Errorf("updater.auto-update: invalid value %d (want: 0=off, 1=auto, 2=confirm)", cfg.Updater.AutoUpdate)
	}

	if cfg.UI.GhostText < GhostTextOff || cfg.UI.GhostText > GhostTextIndividual {
		return fmt.Errorf("ui.ghost-text: invalid value %d (want: 0=off, 1=on, 2=individual)", cfg.UI.GhostText)
	}

	if cfg.UI.MaxSuggestions < 1 || cfg.UI.MaxSuggestions > 500 {
		return fmt.Errorf("ui.max-suggestions: must be between 1 and 500")
	}

	if err := cfg.UI.MaxWidth.validate(); err != nil {
		return fmt.Errorf("ui.max-width: %w", err)
	}
	if cfg.UI.MaxHeight < 1 || cfg.UI.MaxHeight > 50 {
		return fmt.Errorf("ui.max-height: must be between 1 and 50")
	}

	if err := validateKeybinding(cfg.Keybindings.AIToggle); err != nil {
		return fmt.Errorf("keybindings.ai-toggle: %w", err)
	}
	if err := validateKeybinding(cfg.Keybindings.AIFix); err != nil {
		return fmt.Errorf("keybindings.ai-fix: %w", err)
	}

	return nil
}

func validateKeybinding(k string) error {
	k = strings.ToLower(strings.TrimSpace(k))
	k = strings.TrimPrefix(k, "<")
	k = strings.TrimSuffix(k, ">")
	k = strings.ReplaceAll(k, "-", "+")
	if k == "" || k == "none" || k == "off" {
		return nil
	}
	if k == "enter" || k == "cr" || k == "return" || k == "ctrl+m" {
		return fmt.Errorf("reserved key %q cannot be used as keybinding", k)
	}
	if len(k) == 1 {
		return nil
	}
	if strings.HasPrefix(k, "ctrl+") && len(k) == 6 {
		ch := k[5]
		if ch >= 'a' && ch <= 'z' {
			return nil
		}
	}
	switch k {
	case "ctrl+space", "tab", "shift+tab", "up", "down", "right", "left":
		return nil
	}
	return fmt.Errorf("unsupported key %q", k)
}
