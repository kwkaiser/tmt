package cli

import (
	"os"
	"path/filepath"

	"git.kwkaiser.io/kwkaiser/tmt/internal/claude"
	"git.kwkaiser.io/kwkaiser/tmt/internal/clone"
	"git.kwkaiser.io/kwkaiser/tmt/internal/codex"
	"git.kwkaiser.io/kwkaiser/tmt/internal/devshell"
	"git.kwkaiser.io/kwkaiser/tmt/internal/direnv"
	"git.kwkaiser.io/kwkaiser/tmt/internal/forge"
	"git.kwkaiser.io/kwkaiser/tmt/internal/fzf"
	"git.kwkaiser.io/kwkaiser/tmt/internal/gitcli"
	"git.kwkaiser.io/kwkaiser/tmt/internal/mux"
	"git.kwkaiser.io/kwkaiser/tmt/internal/opencode"
	"git.kwkaiser.io/kwkaiser/tmt/internal/prompt"
	"git.kwkaiser.io/kwkaiser/tmt/internal/taskstore"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
	"git.kwkaiser.io/kwkaiser/tmt/internal/trash"
	"git.kwkaiser.io/kwkaiser/tmt/internal/zoxide"
)

func newApp() (app, func() error, error) {
	cfg, bc, err := loadConfig(os.Getenv, os.Executable, os.ReadFile)
	if err != nil {
		return nil, nil, err
	}
	m, err := mux.New(os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	p := prompt.New()
	a := &tmt.App{
		Config: cfg,
		Tasks:  taskstore.New(cfg.Root),
		Git:    gitcli.New(),
		Forges: forge.NewResolver(),
		Mux:    m,
		Picker: fzf.New(bc.FZFColors, bc.Popup),
		Prompt: p,
		Cloner: clone.New(),
		Trash:  trash.New(filepath.Join(cfg.Root, ".trash")),
		Dirs:   zoxide.New(),
		Agent:  newAgent(bc),
		Env:    direnv.New(),
		Shell:  devshell.New(),
		Out:    os.Stdout,
		Err:    os.Stderr,
	}
	return a, p.Close, nil
}

func newAgent(bc backendConfig) tmt.Agent {
	switch bc.Agent {
	case codex.Name:
		return codex.New(bc.AgentCommands[codex.Name])
	case opencode.Name:
		return opencode.New(bc.AgentCommands[opencode.Name])
	default:
		return claude.New(bc.AgentCommands[claude.Name])
	}
}
