package tmt_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func TestForkTask(t *testing.T) {
	e, _, wt := localRepoEnv(t)
	ensured := len(e.mux.ensured)
	ctx := context.Background()
	got, err := e.app.Fork(ctx, tmt.ForkOptions{Dir: wt})
	if err != nil {
		t.Fatal(err)
	}
	if got.Topic != "work-local-2" || got.Branch != "u/me/local-2" {
		t.Fatalf("fork = %+v; want topic work-local-2 on u/me/local-2", got)
	}
	if _, err := os.Stat(filepath.Join(got.Dir, "api", "c")); err != nil {
		t.Fatalf("forked worktree missing parent commit: %v", err)
	}
	if len(e.mux.ensured) != ensured {
		t.Fatalf("headless fork opened sessions: %+v", e.mux.ensured[ensured:])
	}
}

func TestForkRepoOutsideTask(t *testing.T) {
	e, _, _ := localRepoEnv(t)
	ensured := len(e.mux.ensured)
	ctx := context.Background()
	got, err := e.app.Fork(ctx, tmt.ForkOptions{Dir: filepath.Join(e.base, "api")})
	if err != nil {
		t.Fatal(err)
	}
	if got.Topic != "work-api-fork" || got.Branch != "u/me/api-fork-1" {
		t.Fatalf("fork = %+v; want topic work-api-fork on u/me/api-fork-1", got)
	}
	if _, err := os.Stat(filepath.Join(got.Dir, "api", "a")); err != nil {
		t.Fatalf("forked worktree missing repo commit: %v", err)
	}
	if len(e.mux.ensured) != ensured {
		t.Fatalf("headless fork opened sessions: %+v", e.mux.ensured[ensured:])
	}
}
