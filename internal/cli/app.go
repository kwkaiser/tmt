package cli

import (
	"os"
	"path/filepath"

	"git.kwkaiser.io/kwkaiser/tmt/internal/clone"
	"git.kwkaiser.io/kwkaiser/tmt/internal/devshell"
	"git.kwkaiser.io/kwkaiser/tmt/internal/direnv"
	"git.kwkaiser.io/kwkaiser/tmt/internal/gitcli"
	"git.kwkaiser.io/kwkaiser/tmt/internal/prompt"
	"git.kwkaiser.io/kwkaiser/tmt/internal/taskfiles"
	"git.kwkaiser.io/kwkaiser/tmt/internal/taskstore"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
	"git.kwkaiser.io/kwkaiser/tmt/internal/trash"
	"git.kwkaiser.io/kwkaiser/tmt/internal/zoxide"
)

func newApp() (app, func() error, error) {
	cfg, err := loadConfig(os.Getenv, os.Executable)
	if err != nil {
		return nil, nil, err
	}
	p := prompt.New()
	a := &tmt.App{
		Config:  cfg,
		Tasks:   taskstore.New(cfg.Root),
		Git:     gitcli.New(),
		Prompt:  p,
		Cloner:  clone.New(),
		Trash:   trash.New(filepath.Join(cfg.Root, ".trash")),
		Dirs:    zoxide.New(),
		Context: &taskfiles.Agent{Warn: os.Stderr},
		Env:     direnv.New(),
		Shell:   devshell.New(),
		Out:     os.Stdout,
		Err:     os.Stderr,
	}
	return a, p.Close, nil
}
