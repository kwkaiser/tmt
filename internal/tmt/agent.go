package tmt

import "context"

type Agent interface {
	Name() string
	Command(dir, promptFile string) string
	WriteHooks(ctx context.Context, t Task, self string) error
	Trust(ctx context.Context, dir string) error
	WriteContext(ctx context.Context, t Task, worktrees []string) error
	ReadContext(ctx context.Context, t Task) (string, error)
}

type EnvTrust interface {
	Allow(ctx context.Context, dir string) error
	Warm(dir string)
	Wrap(dir, command string) string
}

type DevShell interface {
	Write(ctx context.Context, t Task) error
}

type AgentSelector interface {
	For(base string) Agent
}
