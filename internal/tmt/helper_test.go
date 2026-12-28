package tmt_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/taskstore"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

type fakeFiles struct {
	written []tmt.Task
}

func (f *fakeFiles) Write(_ context.Context, t tmt.Task) error {
	f.written = append(f.written, t)
	return nil
}

type noEnv struct{}

func (noEnv) Allow(context.Context, string) error   { return nil }
func (noEnv) Warm(string)                           {}
func (noEnv) Write(context.Context, tmt.Task) error { return nil }

type noTrash struct{}

func (noTrash) Discard(path string) error { return os.RemoveAll(path) }
func (noTrash) Empty() error              { return nil }

type yesPrompt struct{ asked []string }

func (p *yesPrompt) Confirm(_ context.Context, msg string) (bool, error) {
	p.asked = append(p.asked, msg)
	return true, nil
}

type fakeRepo struct {
	tmt.Repo
	path      string
	branch    string
	dirty     int
	own       int
	worktrees []tmt.Worktree
	deleted   *[]string
}

func (r *fakeRepo) Path() string { return r.path }
func (r *fakeRepo) Status(context.Context, bool) (tmt.Status, error) {
	return tmt.Status{Branch: r.branch, Dirty: r.dirty}, nil
}
func (r *fakeRepo) Branch(context.Context) (string, error)     { return r.branch, nil }
func (r *fakeRepo) DefaultRef(context.Context) (string, error) { return "origin/main", nil }
func (r *fakeRepo) HasRemoteBranch(context.Context, string) (bool, error) {
	return false, nil
}
func (r *fakeRepo) CountCommits(context.Context, string, string) (int, error) { return r.own, nil }
func (r *fakeRepo) Worktrees(context.Context) ([]tmt.Worktree, error)         { return r.worktrees, nil }
func (r *fakeRepo) PruneWorktrees(context.Context) error                      { return nil }
func (r *fakeRepo) DeleteBranch(_ context.Context, branch string) error {
	if r.deleted != nil {
		*r.deleted = append(*r.deleted, branch)
	}
	return nil
}

type fakeGit struct {
	repos map[string]*fakeRepo
}

func (g *fakeGit) Open(path string) (tmt.Repo, error) {
	if r, ok := g.repos[path]; ok {
		return r, nil
	}
	return nil, errors.New("no repo at " + path)
}
func (g *fakeGit) Find(context.Context, string) (tmt.Repo, bool, error) { return nil, false, nil }
func (g *fakeGit) IsRepo(path string) bool                              { _, ok := g.repos[path]; return ok }

type env struct {
	app    *tmt.App
	root   string
	base   string
	store  *taskstore.Store
	files  *fakeFiles
	git    *fakeGit
	prompt *yesPrompt
	out    *bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		root:   filepath.Join(dir, "tasks"),
		base:   filepath.Join(dir, "work"),
		files:  &fakeFiles{},
		git:    &fakeGit{repos: map[string]*fakeRepo{}},
		prompt: &yesPrompt{},
		out:    &bytes.Buffer{},
	}
	if err := os.MkdirAll(e.base, 0o755); err != nil {
		t.Fatal(err)
	}
	e.store = taskstore.New(e.root)
	e.app = &tmt.App{
		Config: tmt.Config{Root: e.root, BranchPrefix: "u/me/", Self: "/bin/tmt"},
		Tasks:  e.store,
		Git:    e.git,
		Prompt: e.prompt,
		Trash:  noTrash{},
		Files:  e.files,
		Env:    noEnv{},
		Shell:  noEnv{},
		Out:    e.out,
		Err:    &bytes.Buffer{},
	}
	return e
}

func (e *env) task(t *testing.T, topic string) tmt.Task {
	t.Helper()
	task, err := e.store.ByTopic(context.Background(), topic)
	if err != nil {
		t.Fatal(err)
	}
	return task
}
