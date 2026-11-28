package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
	"git.kwkaiser.io/kwkaiser/tmt/internal/userhooks"
)

var defaultAgentCommands = map[string]string{
	"claude": "ccp",
	"codex":  "codex",
}

type backendConfig struct {
	FZFColors     string
	Popup         bool
	Agent         string
	AgentCommands map[string]string
	AgentDirs     map[string]string
	Events        eventsConfig
	Hooks         []userhooks.Rule
}

type eventsConfig struct {
	SegmentSize int64
	MaxSize     int64
	MaxAge      time.Duration
}

type fileConfig struct {
	Agent  string            `yaml:"agent"`
	Agents map[string]string `yaml:"agents"`
	Dirs   map[string]string `yaml:"dirs"`
	Events fileEvents        `yaml:"events"`
	Hooks  []fileHook        `yaml:"hooks"`
}

type fileHook struct {
	On     stringList            `yaml:"on"`
	When   map[string]stringList `yaml:"when"`
	Run    string                `yaml:"run"`
	Notify bool                  `yaml:"notify"`
}

type stringList []string

func (l *stringList) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		*l = stringList{n.Value}
		return nil
	case yaml.SequenceNode:
		var out []string
		if err := n.Decode(&out); err != nil {
			return err
		}
		*l = out
		return nil
	}
	return fmt.Errorf("line %d: want a string or a list of strings", n.Line)
}

func loadHooks(path string, hooks []fileHook) ([]userhooks.Rule, error) {
	var rules []userhooks.Rule
	for i, h := range hooks {
		if len(h.On) == 0 {
			return nil, fmt.Errorf("%s: hooks[%d]: on is required", path, i)
		}
		if h.Run == "" && !h.Notify {
			return nil, fmt.Errorf("%s: hooks[%d]: set run or notify", path, i)
		}
		when := make(map[string][]string, len(h.When))
		for k, v := range h.When {
			when[k] = v
		}
		rules = append(rules, userhooks.Rule{On: h.On, When: when, Run: h.Run, Notify: h.Notify})
	}
	return rules, nil
}

type fileEvents struct {
	SegmentSize string `yaml:"segment_size"`
	MaxSize     string `yaml:"max_size"`
	MaxAge      string `yaml:"max_age"`
}

var defaultEvents = eventsConfig{
	SegmentSize: 4 << 20,
	MaxSize:     32 << 20,
	MaxAge:      30 * 24 * time.Hour,
}

var sizeUnits = map[string]int64{
	"": 1, "b": 1,
	"k": 1 << 10, "kb": 1 << 10, "kib": 1 << 10,
	"m": 1 << 20, "mb": 1 << 20, "mib": 1 << 20,
	"g": 1 << 30, "gb": 1 << 30, "gib": 1 << 30,
}

func parseSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	num, unit := s, ""
	if i >= 0 {
		num, unit = s[:i], strings.ToLower(strings.TrimSpace(s[i:]))
	}
	mult, ok := sizeUnits[unit]
	if !ok || num == "" {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	n, err := strconv.ParseFloat(num, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return int64(n * float64(mult)), nil
}

func parseAge(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("invalid age %q", s)
		}
		return time.Duration(n * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid age %q", s)
	}
	return d, nil
}

func loadEvents(path string, fe fileEvents) (eventsConfig, error) {
	ec := defaultEvents
	var err error
	if fe.SegmentSize != "" {
		if ec.SegmentSize, err = parseSize(fe.SegmentSize); err != nil {
			return ec, fmt.Errorf("%s: events.segment_size: %w", path, err)
		}
	}
	if fe.MaxSize != "" {
		if ec.MaxSize, err = parseSize(fe.MaxSize); err != nil {
			return ec, fmt.Errorf("%s: events.max_size: %w", path, err)
		}
	}
	if fe.MaxAge != "" {
		if ec.MaxAge, err = parseAge(fe.MaxAge); err != nil {
			return ec, fmt.Errorf("%s: events.max_age: %w", path, err)
		}
	}
	return ec, nil
}

func envOr(getenv func(string) string, name, fallback string) string {
	if v := getenv(name); v != "" {
		return v
	}
	return fallback
}

func configPath(getenv func(string) string) string {
	if p := getenv("TMT_CONFIG"); p != "" {
		return p
	}
	dir := getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "tmt", "config.yaml")
}

func readFileConfig(path string, readFile func(string) ([]byte, error)) (fileConfig, error) {
	var fc fileConfig
	data, err := readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fc, nil
	}
	if err != nil {
		return fc, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&fc); err != nil && !errors.Is(err, io.EOF) {
		return fc, fmt.Errorf("parse %s: %w", path, err)
	}
	return fc, nil
}

func expandHome(home, path string) string {
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return path
}

func checkAgent(name, where string) error {
	if _, ok := defaultAgentCommands[name]; ok {
		return nil
	}
	known := slices.Sorted(maps.Keys(defaultAgentCommands))
	return fmt.Errorf("%s: unknown agent %q (known: %s)", where, name, strings.Join(known, ", "))
}

func loadAgents(getenv func(string) string, path string, fc fileConfig) (string, map[string]string, map[string]string, error) {
	commands := maps.Clone(defaultAgentCommands)
	for name, cmd := range fc.Agents {
		if err := checkAgent(name, path); err != nil {
			return "", nil, nil, err
		}
		if cmd != "" {
			commands[name] = cmd
		}
	}
	if v := getenv("TMT_CLAUDE_COMMAND"); v != "" {
		commands["claude"] = v
	}
	agent := fc.Agent
	if agent == "" {
		agent = "claude"
	}
	agent = envOr(getenv, "TMT_AGENT", agent)
	if err := checkAgent(agent, "default agent"); err != nil {
		return "", nil, nil, err
	}
	dirs := make(map[string]string, len(fc.Dirs))
	for dir, name := range fc.Dirs {
		if err := checkAgent(name, path); err != nil {
			return "", nil, nil, err
		}
		abs := expandHome(getenv("HOME"), dir)
		if !filepath.IsAbs(abs) {
			return "", nil, nil, fmt.Errorf("%s: dir %q must be absolute or start with ~/", path, dir)
		}
		dirs[filepath.Clean(abs)] = name
	}
	return agent, commands, dirs, nil
}

func loadConfig(getenv func(string) string, executable func() (string, error), readFile func(string) ([]byte, error)) (tmt.Config, backendConfig, error) {
	self, err := executable()
	if err != nil {
		return tmt.Config{}, backendConfig{}, err
	}
	cfg := tmt.Config{
		Root:         envOr(getenv, "TMT_ROOT", getenv("HOME")+"/tasks"),
		BranchPrefix: envOr(getenv, "TMT_BRANCH_PREFIX", "u/kwkaiser/"),
		CloneNames:   strings.Fields(envOr(getenv, "TMT_CLONE", "node_modules .env .env.local .env.mcp")),
		Self:         self,
		Theme: tmt.Theme{
			Worktree: envOr(getenv, "TMT_COLOR_WORKTREE", "38;5;114"),
			Main:     envOr(getenv, "TMT_COLOR_MAIN", "38;5;244"),
			Root:     envOr(getenv, "TMT_COLOR_ROOT", "38;5;75"),
			Accent:   envOr(getenv, "TMT_COLOR_ACCENT", "38;5;221"),
			Dim:      envOr(getenv, "TMT_COLOR_DIM", "38;5;246"),
		},
	}
	path := configPath(getenv)
	fc, err := readFileConfig(path, readFile)
	if err != nil {
		return tmt.Config{}, backendConfig{}, err
	}
	agent, commands, dirs, err := loadAgents(getenv, path, fc)
	if err != nil {
		return tmt.Config{}, backendConfig{}, err
	}
	events, err := loadEvents(path, fc.Events)
	if err != nil {
		return tmt.Config{}, backendConfig{}, err
	}
	hooks, err := loadHooks(path, fc.Hooks)
	if err != nil {
		return tmt.Config{}, backendConfig{}, err
	}
	backends := backendConfig{
		FZFColors:     getenv("TMT_FZF_COLORS"),
		Popup:         getenv("TMT_POPUP") != "",
		Agent:         agent,
		AgentCommands: commands,
		AgentDirs:     dirs,
		Events:        events,
		Hooks:         hooks,
	}
	return cfg, backends, nil
}
