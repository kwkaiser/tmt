package opencode

import (
	"context"
	"os"
	"path/filepath"

	"git.kwkaiser.io/kwkaiser/tmt/internal/taskfiles"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

const contextFile = "AGENTS.md"

type Agent struct {
	Cmd string
}

var _ tmt.Agent = (*Agent)(nil)

func New(command string) *Agent {
	return &Agent{Cmd: command}
}

const Name = "opencode"

func (a *Agent) Name() string { return Name }

func (a *Agent) Command(dir, promptFile string) string {
	return taskfiles.Command(dir, a.Cmd, promptFile)
}

func (a *Agent) Trust(context.Context, string) error { return nil }

func (a *Agent) WriteContext(ctx context.Context, t tmt.Task, worktrees []string) error {
	if err := os.WriteFile(filepath.Join(t.Dir, contextFile), []byte(taskfiles.RenderContext(t, worktrees)), 0o644); err != nil {
		return err
	}
	return taskfiles.WriteEnvFiles(t.Dir)
}

func (a *Agent) ReadContext(ctx context.Context, t tmt.Task) (string, error) {
	data, err := os.ReadFile(filepath.Join(t.Dir, contextFile))
	if err != nil {
		return "", err
	}
	return string(data), nil
}
