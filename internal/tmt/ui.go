package tmt

import "context"

type Prompter interface {
	Confirm(ctx context.Context, msg string) (bool, error)
}
