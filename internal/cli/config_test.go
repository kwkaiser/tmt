package cli

import (
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func env(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func executable() (string, error) { return "/bin/tmt", nil }

func noFile(string) ([]byte, error) { return nil, fs.ErrNotExist }

func TestConfigDefaults(t *testing.T) {
	cfg, backends, err := loadConfig(env(map[string]string{"HOME": "/home/k"}), executable, noFile)
	if err != nil {
		t.Fatal(err)
	}
	want := tmt.Config{
		Root:         "/home/k/tasks",
		BranchPrefix: "u/kwkaiser/",
		CloneNames:   []string{"node_modules", ".env", ".env.local", ".env.mcp"},
		Self:         "/bin/tmt",
		Theme: tmt.Theme{
			Worktree: "38;5;114",
			Main:     "38;5;244",
			Root:     "38;5;75",
			Accent:   "38;5;221",
			Dim:      "38;5;246",
		},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("config = %#v; want %#v", cfg, want)
	}
	wantBackends := backendConfig{
		AgentCommand: "agent",
	}
	if want := wantBackends; !reflect.DeepEqual(backends, want) {
		t.Fatalf("backends = %#v; want %#v", backends, want)
	}
}

func TestConfigEnv(t *testing.T) {
	cfg, backends, err := loadConfig(env(map[string]string{
		"HOME":               "/home/k",
		"TMT_ROOT":           "/srv/tasks",
		"TMT_BRANCH_PREFIX":  "kk/",
		"TMT_CLONE":          "  a\tb\n c ",
		"TMT_COLOR_WORKTREE": "38;2;1;2;3",
		"TMT_COLOR_MAIN":     "38;2;4;5;6",
		"TMT_COLOR_ROOT":     "38;2;7;8;9",
		"TMT_COLOR_ACCENT":   "1",
		"TMT_COLOR_DIM":      "2",
		"TMT_FZF_COLORS":     "fg:#ffffff,bg:-1",
		"TMT_POPUP":          "1",
	}), executable, noFile)
	if err != nil {
		t.Fatal(err)
	}
	want := tmt.Config{
		Root:         "/srv/tasks",
		BranchPrefix: "kk/",
		CloneNames:   []string{"a", "b", "c"},
		Self:         "/bin/tmt",
		Theme: tmt.Theme{
			Worktree: "38;2;1;2;3",
			Main:     "38;2;4;5;6",
			Root:     "38;2;7;8;9",
			Accent:   "1",
			Dim:      "2",
		},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("config = %#v; want %#v", cfg, want)
	}
	wantBackends := backendConfig{
		FZFColors:    "fg:#ffffff,bg:-1",
		Popup:        true,
		AgentCommand: "agent",
	}
	if !reflect.DeepEqual(backends, wantBackends) {
		t.Fatalf("backends = %#v; want %#v", backends, wantBackends)
	}
}

func TestConfigExecutableError(t *testing.T) {
	_, _, err := loadConfig(env(nil), func() (string, error) { return "", errors.New("no exe") }, noFile)
	if err == nil || err.Error() != "no exe" {
		t.Fatalf("err = %v", err)
	}
}

func files(m map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if s, ok := m[p]; ok {
			return []byte(s), nil
		}
		return nil, fs.ErrNotExist
	}
}

func TestConfigFileAgent(t *testing.T) {
	read := files(map[string]string{"/home/k/.config/tmt/config.yaml": "agent: claude --dangerously-skip-permissions\n"})
	_, backends, err := loadConfig(env(map[string]string{"HOME": "/home/k"}), executable, read)
	if err != nil {
		t.Fatal(err)
	}
	if backends.AgentCommand != "claude --dangerously-skip-permissions" {
		t.Fatalf("agent command = %q", backends.AgentCommand)
	}
}

func TestConfigAgentArgs(t *testing.T) {
	_, backends, err := loadConfig(env(map[string]string{
		"HOME":           "/home/k",
		"TMT_AGENT_ARGS": " --model opencode/big-pickle ",
	}), executable, noFile)
	if err != nil {
		t.Fatal(err)
	}
	if backends.AgentCommand != "agent --model opencode/big-pickle" {
		t.Fatalf("agent command = %q", backends.AgentCommand)
	}
}

func TestConfigFilePath(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		path string
	}{
		{map[string]string{"HOME": "/home/k"}, "/home/k/.config/tmt/config.yaml"},
		{map[string]string{"HOME": "/home/k", "XDG_CONFIG_HOME": "/xdg"}, "/xdg/tmt/config.yaml"},
		{map[string]string{"HOME": "/home/k", "XDG_CONFIG_HOME": "/xdg", "TMT_CONFIG": "/etc/tmt.yaml"}, "/etc/tmt.yaml"},
	} {
		if got := configPath(env(tc.env)); got != tc.path {
			t.Errorf("configPath(%v) = %q; want %q", tc.env, got, tc.path)
		}
	}
}

func TestConfigFileErrors(t *testing.T) {
	for name, body := range map[string]string{
		"agents key":    "agents:\n  aider: aider\n",
		"unknown field": "agnet: codex\n",
	} {
		read := files(map[string]string{"/home/k/.config/tmt/config.yaml": body})
		if _, _, err := loadConfig(env(map[string]string{"HOME": "/home/k"}), executable, read); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestConfigEmptyFile(t *testing.T) {
	read := files(map[string]string{"/home/k/.config/tmt/config.yaml": ""})
	cfg, backends, err := loadConfig(env(map[string]string{"HOME": "/home/k"}), executable, read)
	if err != nil {
		t.Fatal(err)
	}
	if backends.AgentCommand != "agent" {
		t.Fatalf("agent command = %q", backends.AgentCommand)
	}
	if cfg.NoMux {
		t.Fatal("NoMux = true; want mux enabled by default")
	}
}

func TestConfigMux(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		file string
		want bool
	}{
		{"default", map[string]string{"HOME": "/home/k"}, "", false},
		{"file false", map[string]string{"HOME": "/home/k"}, "mux: false\n", true},
		{"file true", map[string]string{"HOME": "/home/k"}, "mux: true\n", false},
		{"env none", map[string]string{"HOME": "/home/k", "TMT_MUX": "none"}, "", true},
		{"env none overrides file true", map[string]string{"HOME": "/home/k", "TMT_MUX": "none"}, "mux: true\n", true},
		{"env backend overrides file false", map[string]string{"HOME": "/home/k", "TMT_MUX": "tmux"}, "mux: false\n", false},
		{"env herdr", map[string]string{"HOME": "/home/k", "TMT_MUX": "herdr"}, "mux: false\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			read := files(map[string]string{"/home/k/.config/tmt/config.yaml": c.file})
			cfg, _, err := loadConfig(env(c.env), executable, read)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.NoMux != c.want {
				t.Fatalf("NoMux = %v; want %v", cfg.NoMux, c.want)
			}
		})
	}
}
