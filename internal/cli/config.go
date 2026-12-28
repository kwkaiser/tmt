package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"git.kwkaiser.io/kwkaiser/tmt/internal/mux"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

const defaultAgentCommand = "agent"

type backendConfig struct {
	FZFColors    string
	Popup        bool
	AgentCommand string
}

type fileConfig struct {
	Agent string `yaml:"agent"`
	Mux   *bool  `yaml:"mux"`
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

func loadAgent(getenv func(string) string, fc fileConfig) string {
	command := fc.Agent
	if command == "" {
		command = defaultAgentCommand
	}
	if v := strings.TrimSpace(getenv("TMT_AGENT_ARGS")); v != "" {
		command += " " + v
	}
	return command
}

func muxEnabled(getenv func(string) string, fc fileConfig) bool {
	switch m := getenv("TMT_MUX"); m {
	case mux.None:
		return false
	case "":
		return fc.Mux == nil || *fc.Mux
	default:
		return true
	}
}

func loadConfig(getenv func(string) string, executable func() (string, error), readFile func(string) ([]byte, error)) (tmt.Config, backendConfig, error) {
	self, err := executable()
	if err != nil {
		return tmt.Config{}, backendConfig{}, err
	}
	path := configPath(getenv)
	fc, err := readFileConfig(path, readFile)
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
		NoMux: !muxEnabled(getenv, fc),
	}
	backends := backendConfig{
		FZFColors:    getenv("TMT_FZF_COLORS"),
		Popup:        getenv("TMT_POPUP") != "",
		AgentCommand: loadAgent(getenv, fc),
	}
	return cfg, backends, nil
}
