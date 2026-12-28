package tmt_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/gitcli"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func coreEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(e.base))
	t.Setenv("GIT_AUTHOR_NAME", "tmt")
	t.Setenv("GIT_AUTHOR_EMAIL", "tmt@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "tmt")
	t.Setenv("GIT_COMMITTER_EMAIL", "tmt@example.com")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "init.defaultBranch")
	t.Setenv("GIT_CONFIG_VALUE_0", "main")
	for _, repo := range []string{"api", "web"} {
		src := filepath.Join(e.base, repo)
		runGit(t, e.base, "init", "--quiet", src)
		commitFile(t, src, repo)
	}
	e.app.Git = gitcli.New()
	return e
}

func TestNewAddFreshLsDone(t *testing.T) {
	e := coreEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "local", Repos: []string{"api"}}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-local")
	if _, err := os.Stat(filepath.Join(task.Dir, "api", ".git")); err != nil {
		t.Fatalf("api worktree missing: %v", err)
	}
	if fi, err := os.Lstat(filepath.Join(task.Dir, "web")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("web link = %v, %v", fi, err)
	}
	if len(e.files.written) == 0 {
		t.Fatal("task files not written")
	}

	e.out.Reset()
	if err := e.app.Ls(ctx, tmt.LsOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	var ls []map[string]any
	if err := json.Unmarshal(e.out.Bytes(), &ls); err != nil {
		t.Fatalf("%v\n%s", err, e.out.String())
	}
	if len(ls) != 1 {
		t.Fatalf("ls = %v", ls)
	}
	if _, ok := ls[0]["session"]; ok {
		t.Fatalf("unexpected session in ls: %v", ls[0])
	}

	if err := e.app.Add(ctx, task.Topic, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(task.Dir, "web", ".git")); err != nil {
		t.Fatalf("web worktree missing: %v", err)
	}
	if err := e.app.Fresh(ctx, e.base); err != nil {
		t.Fatal(err)
	}
	if err := e.app.Refresh(ctx, task.Topic); err != nil {
		t.Fatal(err)
	}
	if err := e.app.Init(ctx, tmt.InitOptions{Dir: filepath.Join(e.base, "newrepo")}); err != nil {
		t.Fatal(err)
	}
	if err := e.app.Rm(ctx, tmt.RmOptions{Topic: task.Topic, Yes: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(task.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("task dir still exists: %v", err)
	}
}
