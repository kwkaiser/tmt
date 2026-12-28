package tmt

import "context"

type TaskFiles interface {
	Write(ctx context.Context, t Task) error
}

type EnvTrust interface {
	Allow(ctx context.Context, dir string) error
	Warm(dir string)
}

type DevShell interface {
	Write(ctx context.Context, t Task) error
}
