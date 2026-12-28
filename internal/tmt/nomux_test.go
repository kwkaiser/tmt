package tmt_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/gitcli"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

type panicMux struct{}

func (panicMux) CurrentSession(context.Context) (string, error) { panic("mux called") }
func (panicMux) PaneSession(context.Context) (string, error)    { panic("mux called") }
func (panicMux) HasSession(context.Context, string) (bool, error) {
	panic("mux called")
}
func (panicMux) Sessions(context.Context) ([]string, error) { panic("mux called") }
func (panicMux) EnsureSession(context.Context, tmt.Session) error {
	panic("mux called")
}
func (panicMux) Attach(context.Context, string) error      { panic("mux called") }
func (panicMux) KillSession(context.Context, string) error { panic("mux called") }
func (panicMux) SetStatus(context.Context, tmt.MuxStatus, string) error {
	panic("mux called")
}
func (panicMux) FindWindow(context.Context, string, string) (tmt.WindowID, bool, error) {
	panic("mux called")
}
func (panicMux) NewWindow(context.Context, string, tmt.Window) (tmt.WindowID, error) {
	panic("mux called")
}
func (panicMux) SelectWindow(context.Context, tmt.WindowID) error { panic("mux called") }
func (panicMux) KillWindow(context.Context, tmt.WindowID) error   { panic("mux called") }
func (panicMux) Panes(context.Context, tmt.WindowID) ([]tmt.Pane, error) {
	panic("mux called")
}
func (panicMux) SplitWindow(context.Context, tmt.WindowID, string) (tmt.PaneID, error) {
	panic("mux called")
}
func (panicMux) RunInPane(context.Context, tmt.PaneID, string) error { panic("mux called") }
func (panicMux) SelectPane(context.Context, tmt.PaneID) error        { panic("mux called") }

func (r *fakeRepo) BranchesContaining(context.Context, string) ([]string, error) {
	return r.containing, nil
}

func localNoMuxEnv(t *testing.T) *env {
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
	e.app.Config.NoMux = true
	e.app.Mux = panicMux{}
	return e
}

func TestNoMuxNewAddFreshLsDone(t *testing.T) {
	e := localNoMuxEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "local", Repos: []string{"api"}, Prompt: "do it"}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-local")
	if _, err := os.Stat(filepath.Join(task.Dir, "api", ".git")); err != nil {
		t.Fatalf("api worktree missing: %v", err)
	}
	if fi, err := os.Lstat(filepath.Join(task.Dir, "web")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("web link = %v, %v", fi, err)
	}
	if n := len(e.agent.written); n == 0 || e.agent.written[n-1].Prompt != "do it" {
		t.Fatalf("context written = %+v", e.agent.written)
	}
	if _, err := os.Lstat(filepath.Join(task.Dir, ".tmt-status")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status file exists: %v", err)
	}
	if _, ok, err := e.store.Status(ctx, task); err != nil || ok {
		t.Fatalf("Status = %v, %v; want no status", ok, err)
	}
	if !strings.Contains(e.out.String(), "created work-local in "+task.Dir) {
		t.Fatalf("out = %q", e.out.String())
	}

	e.out.Reset()
	if err := e.app.Ls(ctx, tmt.LsOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	var ls []map[string]any
	if err := json.Unmarshal(e.out.Bytes(), &ls); err != nil {
		t.Fatalf("%v\n%s", err, e.out.String())
	}
	if len(ls) != 1 || ls[0]["session_up"] != false || ls[0]["status"] != nil {
		t.Fatalf("ls = %v", ls)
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
	if err := e.app.Done(ctx, tmt.DoneOptions{Topic: task.Topic, Yes: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(task.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("task dir still exists: %v", err)
	}
}

func TestNoMuxRequiresMuxCommandsFail(t *testing.T) {
	e := newEnv(t)
	e.app.Config.NoMux = true
	e.app.Mux = panicMux{}
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"open", func() error { return e.app.Open(ctx, tmt.OpenOptions{Topic: "work-login"}) }},
		{"window", func() error { return e.app.Window(ctx, tmt.WindowOptions{Name: "api"}) }},
		{"pick", func() error { return e.app.Pick(ctx) }},
		{"switch", func() error { return e.app.Switch(ctx) }},
		{"close", func() error { return e.app.Close(ctx, true) }},
	} {
		if err := tc.run(); !errors.Is(err, tmt.ErrMuxDisabled) {
			t.Errorf("%s = %v; want ErrMuxDisabled", tc.name, err)
		}
	}
}

func TestNoMuxGC(t *testing.T) {
	e := newEnv(t)
	e.app.Config.NoMux = true
	e.app.Mux = panicMux{}
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	var deleted []string
	e.addWorktree(t, task, "api", &fakeRepo{
		branch:    "u/me/login-1",
		own:       1,
		merged:    []tmt.MergedPR{{Branch: "old", HeadSHA: "abc"}},
		heads:     map[string]string{"refs/heads/old": "abc"},
		worktrees: []tmt.Worktree{{Branch: "u/me/login-1"}},
		deleted:   &deleted,
	})
	e.app.Forges = &fakeForge{states: map[string]tmt.PRState{"u/me/login-1": tmt.PRMerged}}
	if err := e.app.GC(ctx, true); err != nil {
		t.Fatal(err)
	}
	if want := []string{"old", "u/me/login-1"}; !reflect.DeepEqual(deleted, want) {
		t.Fatalf("deleted = %v; want %v", deleted, want)
	}
	if _, err := os.Stat(task.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("task dir still exists: %v", err)
	}
}
