package tmt

import "context"

type ContextWriter interface {
	WriteContext(ctx context.Context, t Task, worktrees []string) error
}

type EnvTrust interface {
	Allow(ctx context.Context, dir string) error
	Warm(dir string)
}

type DevShell interface {
	Write(ctx context.Context, t Task) error
}
