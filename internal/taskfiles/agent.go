package taskfiles

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

const (
	contextFile = "AGENTS.md"
	claudeFile  = "CLAUDE.md"
)

type Agent struct {
	Cmd  string
	Warn io.Writer
}

var _ tmt.Agent = (*Agent)(nil)

func (a *Agent) Command(_, promptFile string) string {
	return Command(a.Cmd, promptFile)
}

func (a *Agent) WriteContext(ctx context.Context, t tmt.Task, worktrees []string) error {
	if err := os.WriteFile(filepath.Join(t.Dir, contextFile), []byte(RenderContext(t, worktrees)), 0o644); err != nil {
		return err
	}
	if err := linkClaudeFile(t.Dir); err != nil {
		return err
	}
	if err := writeMCP(t.Dir); err != nil {
		return err
	}
	warn := a.Warn
	if warn == nil {
		warn = io.Discard
	}
	if err := writeSkills(t.Dir, warn); err != nil {
		return err
	}
	return WriteEnvFiles(t.Dir)
}

func linkClaudeFile(dir string) error {
	path := filepath.Join(dir, claudeFile)
	if target, err := os.Readlink(path); err == nil && target == contextFile {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Symlink(contextFile, path)
}

func (a *Agent) ReadContext(ctx context.Context, t tmt.Task) (string, error) {
	data, err := os.ReadFile(filepath.Join(t.Dir, contextFile))
	if err != nil {
		return "", err
	}
	return string(data), nil
}
