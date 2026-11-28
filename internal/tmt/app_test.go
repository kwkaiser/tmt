package tmt_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/eventlog"
	"git.kwkaiser.io/kwkaiser/tmt/internal/taskstore"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

type fakeMux struct {
	current  string
	live     map[string]bool
	ensured  []tmt.Session
	attached []string
	killed   []string
	statuses []tmt.MuxStatus
	windows  map[string]tmt.WindowID
	panes    map[tmt.WindowID][]tmt.Pane
	created  []tmt.Window
	splits   []string
	ran      map[tmt.PaneID]string
	focused  []string
}

func (m *fakeMux) CurrentSession(context.Context) (string, error) { return m.current, nil }
func (m *fakeMux) HasSession(_ context.Context, name string) (bool, error) {
	return m.live[name], nil
}
func (m *fakeMux) Sessions(context.Context) ([]string, error) {
	var names []string
	for n, up := range m.live {
		if up {
			names = append(names, n)
		}
	}
	return names, nil
}
func (m *fakeMux) EnsureSession(_ context.Context, s tmt.Session) error {
	m.ensured = append(m.ensured, s)
	return nil
}
func (m *fakeMux) Attach(_ context.Context, name string) error {
	m.attached = append(m.attached, name)
	return errors.New("open terminal failed: not a terminal")
}
func (m *fakeMux) KillSession(_ context.Context, name string) error {
	m.killed = append(m.killed, name)
	return nil
}
func (m *fakeMux) SetStatus(_ context.Context, s tmt.MuxStatus, _ string) error {
	m.statuses = append(m.statuses, s)
	return nil
}
func (m *fakeMux) FindWindow(_ context.Context, session, name string) (tmt.WindowID, bool, error) {
	id, ok := m.windows[session+"/"+name]
	return id, ok, nil
}
func (m *fakeMux) NewWindow(_ context.Context, session string, w tmt.Window) (tmt.WindowID, error) {
	m.created = append(m.created, w)
	id := tmt.WindowID("@new")
	if m.panes == nil {
		m.panes = map[tmt.WindowID][]tmt.Pane{}
	}
	m.panes[id] = []tmt.Pane{{ID: "%new"}}
	return id, nil
}
func (m *fakeMux) SelectWindow(_ context.Context, id tmt.WindowID) error {
	m.focused = append(m.focused, string(id))
	return nil
}
func (m *fakeMux) KillWindow(context.Context, tmt.WindowID) error { return nil }
func (m *fakeMux) Notify(context.Context, string, string) error   { return nil }
func (m *fakeMux) Panes(_ context.Context, id tmt.WindowID) ([]tmt.Pane, error) {
	return m.panes[id], nil
}
func (m *fakeMux) SplitWindow(_ context.Context, id tmt.WindowID, dir string) (tmt.PaneID, error) {
	m.splits = append(m.splits, string(id)+" "+dir)
	return "%split", nil
}
func (m *fakeMux) RunInPane(_ context.Context, id tmt.PaneID, command string) error {
	if m.ran == nil {
		m.ran = map[tmt.PaneID]string{}
	}
	m.ran[id] = command
	return nil
}
func (m *fakeMux) SelectPane(_ context.Context, id tmt.PaneID) error {
	m.focused = append(m.focused, string(id))
	return nil
}

type fakeAgent struct {
	written []tmt.Task
	hooked  []string
}

func (f *fakeAgent) Name() string { return "fake" }
func (f *fakeAgent) WriteHooks(_ context.Context, t tmt.Task, self string) error {
	f.hooked = append(f.hooked, t.Topic+":"+self)
	return nil
}

func (f *fakeAgent) Command(_, promptFile string) string {
	if promptFile == "" {
		return "agent"
	}
	return "agent <" + promptFile
}
func (f *fakeAgent) Trust(context.Context, string) error { return nil }
func (f *fakeAgent) WriteContext(_ context.Context, t tmt.Task, _ []string) error {
	f.written = append(f.written, t)
	return nil
}
func (f *fakeAgent) ReadContext(context.Context, tmt.Task) (string, error) { return "", nil }
func (f *fakeAgent) For(string) tmt.Agent                                  { return f }

type noEnv struct{}

func (noEnv) Allow(context.Context, string) error   { return nil }
func (noEnv) Warm(string)                           {}
func (noEnv) Wrap(_, command string) string         { return command }
func (noEnv) Write(context.Context, tmt.Task) error { return nil }

type noTrash struct{}

func (noTrash) Discard(path string) error { return os.RemoveAll(path) }
func (noTrash) Empty() error              { return nil }

type eofPrompt struct{ asked []string }

func (p *eofPrompt) Confirm(_ context.Context, msg string) (bool, error) {
	p.asked = append(p.asked, msg)
	return false, nil
}
func (p *eofPrompt) Input(context.Context, string, string) (string, bool, error) {
	return "", false, nil
}

type fakeRepo struct {
	tmt.Repo
	path      string
	branch    string
	dirty     int
	own       int
	merged    []tmt.MergedPR
	heads     map[string]string
	deleted   *[]string
	worktrees []tmt.Worktree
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
func (r *fakeRepo) RevParse(_ context.Context, ref string) (string, bool, error) {
	sha, ok := r.heads[ref]
	return sha, ok, nil
}
func (r *fakeRepo) PruneWorktrees(context.Context) error { return nil }
func (r *fakeRepo) DeleteBranch(_ context.Context, branch string) error {
	*r.deleted = append(*r.deleted, branch)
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

type fakeForge struct {
	states map[string]tmt.PRState
}

func (f *fakeForge) For(context.Context, tmt.Repo) (tmt.Forge, error) { return f, nil }
func (f *fakeForge) PRStates(_ context.Context, _ tmt.Repo, branches []string) (map[string]tmt.PRState, error) {
	out := map[string]tmt.PRState{}
	for _, b := range branches {
		if s, ok := f.states[b]; ok {
			out[b] = s
		}
	}
	return out, nil
}
func (f *fakeForge) MergedBranches(_ context.Context, r tmt.Repo) ([]tmt.MergedPR, error) {
	return r.(*fakeRepo).merged, nil
}

type env struct {
	app     *tmt.App
	root    string
	base    string
	store   *taskstore.Store
	mux     *fakeMux
	agent   *fakeAgent
	git     *fakeGit
	prompt  *eofPrompt
	out     *bytes.Buffer
	events  *eventlog.Log
	environ map[string]string
}

var fixedNow = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

func newEnv(t *testing.T) *env {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		root:    filepath.Join(dir, "tasks"),
		base:    filepath.Join(dir, "work"),
		mux:     &fakeMux{live: map[string]bool{}},
		agent:   &fakeAgent{},
		git:     &fakeGit{repos: map[string]*fakeRepo{}},
		prompt:  &eofPrompt{},
		out:     &bytes.Buffer{},
		environ: map[string]string{},
	}
	if err := os.MkdirAll(e.base, 0o755); err != nil {
		t.Fatal(err)
	}
	e.store = taskstore.New(e.root)
	e.events = eventlog.New(filepath.Join(e.root, ".tmt"))
	e.app = &tmt.App{
		Config: tmt.Config{Root: e.root, BranchPrefix: "u/me/", Self: "/bin/tmt"},
		Tasks:  e.store,
		Git:    e.git,
		Forges: &fakeForge{},
		Mux:    e.mux,
		Prompt: e.prompt,
		Trash:  noTrash{},
		Agents: e.agent,
		Env:    noEnv{},
		Shell:  noEnv{},
		Out:    e.out,
		Err:    &bytes.Buffer{},
		Now:    func() time.Time { return fixedNow },
		Events: e.events,
		Getenv: func(k string) string { return e.environ[k] },
	}
	return e
}

func agentEnv(task tmt.Task) string {
	return "export TMT_TASK='" + task.Topic + "' TMT_DIR='" + task.Dir + "' && "
}

func (e *env) task(t *testing.T, topic string) tmt.Task {
	t.Helper()
	task, err := e.store.ByTopic(context.Background(), topic)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func (e *env) status(t *testing.T, task tmt.Task) tmt.TaskStatus {
	t.Helper()
	st, ok, err := e.store.Status(context.Background(), task)
	if err != nil || !ok {
		t.Fatalf("Status = %v, %v", ok, err)
	}
	return st
}

func (e *env) addWorktree(t *testing.T, task tmt.Task, name string, r *fakeRepo) {
	t.Helper()
	wt := filepath.Join(task.Dir, name)
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(task.Base, name)
	r.path = src
	e.git.repos[src] = r
	e.git.repos[wt] = r
}

func TestNewDetachDoesNotAttach(t *testing.T) {
	e := newEnv(t)
	err := e.app.New(context.Background(), tmt.NewOptions{Base: e.base, Topic: "login", Prompt: "fix the login bug", Detach: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.mux.attached) != 0 {
		t.Fatalf("attached = %v; want none", e.mux.attached)
	}
	if len(e.mux.ensured) != 1 || e.mux.ensured[0].Name != "work-login" {
		t.Fatalf("ensured = %+v", e.mux.ensured)
	}
	if want := "'/bin/tmt' '__fill' 'work-login'"; e.mux.ensured[0].Command != want {
		t.Fatalf("command = %q; want %q", e.mux.ensured[0].Command, want)
	}
	task := e.task(t, "work-login")
	if task.Prompt != "fix the login bug" {
		t.Fatalf("Prompt = %q", task.Prompt)
	}
	if st := e.status(t, task); st.State != tmt.StateCreating {
		t.Fatalf("status = %+v; want creating", st)
	}
	if !strings.Contains(e.out.String(), "created work-login in "+task.Dir) {
		t.Fatalf("out = %q", e.out.String())
	}
}

func TestNewAttaches(t *testing.T) {
	e := newEnv(t)
	err := e.app.New(context.Background(), tmt.NewOptions{Base: e.base, Topic: "login"})
	if err == nil || !reflect.DeepEqual(e.mux.attached, []string{"work-login"}) {
		t.Fatalf("err = %v, attached = %v", err, e.mux.attached)
	}
}

func TestFillPassesPrompt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Prompt: "go", Detach: true}); err != nil {
		t.Fatal(err)
	}
	cmd, err := e.app.Fill(ctx, "work-login", nil)
	if err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	if want := agentEnv(task) + "agent <" + filepath.Join(task.Dir, tmt.PromptFile); cmd != want {
		t.Fatalf("Fill = %q; want %q", cmd, want)
	}
	if n := len(e.agent.written); n == 0 || e.agent.written[n-1].Prompt != "go" {
		t.Fatalf("context written = %+v", e.agent.written)
	}
	if st := e.status(t, task); st.State != tmt.StateRunning {
		t.Fatalf("status = %+v; want running", st)
	}
}

func TestNewForwardsRuntimeEnv(t *testing.T) {
	e := newEnv(t)
	e.environ["TMT_ROOT"] = e.root
	e.environ["TMT_CONFIG"] = "sandbox/config.yaml"
	e.environ["TMT_AGENT"] = "codex"
	e.environ["TMT_FZF_COLORS"] = "dark"
	if err := e.app.New(context.Background(), tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	config, err := filepath.Abs("sandbox/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := "export TMT_ROOT='" + e.root + "' TMT_CONFIG='" + config + "' TMT_AGENT='codex' && '/bin/tmt' '__fill' 'work-login'"
	if len(e.mux.ensured) != 1 || e.mux.ensured[0].Command != want {
		t.Fatalf("ensured = %+v; want command %q", e.mux.ensured, want)
	}
}

func TestFillForwardsRuntimeEnv(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	e.environ["TMT_ROOT"] = e.root
	e.environ["TMT_BRANCH_PREFIX"] = "me/"
	e.environ["TMT_CLAUDE_COMMAND"] = "ccpm --it's"
	e.environ["TMT_MUX"] = "herdr"
	cmd, err := e.app.Fill(ctx, "work-login", nil)
	if err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	want := "export TMT_TASK='" + task.Topic + "' TMT_DIR='" + task.Dir + "' TMT_ROOT='" + e.root +
		`' TMT_BRANCH_PREFIX='me/' TMT_CLAUDE_COMMAND='ccpm --it'\''s' TMT_MUX='herdr' && agent`
	if cmd != want {
		t.Fatalf("Fill = %q; want %q", cmd, want)
	}
}

func TestFillWithoutPrompt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	cmd, err := e.app.Fill(ctx, "work-login", nil)
	if err != nil || cmd != agentEnv(e.task(t, "work-login"))+"agent" {
		t.Fatalf("Fill = %q, %v; want agent", cmd, err)
	}
}

func TestOpenWithPrompt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	e.mux.ensured = nil
	e.mux.live["work-login"] = true
	if err := e.app.Open(ctx, tmt.OpenOptions{Topic: "work-login", Prompt: "next", Detach: true}); err == nil {
		t.Fatal("expected error opening a live session with a prompt")
	}
	if task := e.task(t, "work-login"); task.Prompt != "" {
		t.Fatalf("Prompt = %q; want unchanged", task.Prompt)
	}

	e.mux.live["work-login"] = false
	if err := e.app.Open(ctx, tmt.OpenOptions{Topic: "work-login", Prompt: "next", Detach: true}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	if task.Prompt != "next" {
		t.Fatalf("Prompt = %q; want next", task.Prompt)
	}
	if len(e.mux.ensured) != 1 || e.mux.ensured[0].Command != agentEnv(task)+"agent <"+filepath.Join(task.Dir, tmt.PromptFile) {
		t.Fatalf("ensured = %+v", e.mux.ensured)
	}
	if len(e.mux.attached) != 0 {
		t.Fatalf("attached = %v", e.mux.attached)
	}
	if len(e.agent.written) != 1 || e.agent.written[0].Prompt != "next" {
		t.Fatalf("context written = %+v", e.agent.written)
	}
}

func TestOpenWithoutPromptIgnoresStoredPrompt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Prompt: "first", Detach: true}); err != nil {
		t.Fatal(err)
	}
	e.mux.ensured = nil
	if err := e.app.Open(ctx, tmt.OpenOptions{Topic: "work-login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	if len(e.mux.ensured) != 1 || e.mux.ensured[0].Command != agentEnv(e.task(t, "work-login"))+"agent" {
		t.Fatalf("ensured = %+v", e.mux.ensured)
	}
}

func TestLsJSON(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "empty", Detach: true}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	var deleted []string
	e.addWorktree(t, task, "api", &fakeRepo{branch: "u/me/login-1", dirty: 2, own: 3, deleted: &deleted})
	if err := os.MkdirAll(filepath.Join(task.Dir, "ghost"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.app.Forges = &fakeForge{states: map[string]tmt.PRState{"u/me/login-1": tmt.PROpen}}
	e.mux.live["work-login"] = true
	if err := e.app.SetAgentStatus(ctx, tmt.StatusOptions{Topic: "work-login", State: tmt.StateBlocked, Message: "need input"}); err != nil {
		t.Fatal(err)
	}
	e.out.Reset()

	if err := e.app.Ls(ctx, tmt.LsOptions{PR: true, JSON: true}); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(e.out.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, e.out.String())
	}
	if len(got) != 2 {
		t.Fatalf("got %d tasks; want 2\n%s", len(got), e.out.String())
	}
	byTopic := map[string]map[string]any{}
	for _, g := range got {
		byTopic[g["topic"].(string)] = g
	}
	login := byTopic["work-login"]
	if login["session_up"] != true || login["base"] != e.base || login["dir"] != task.Dir || login["branch"] != "u/me/login-1" {
		t.Fatalf("login = %v", login)
	}
	if want := map[string]any{"state": "blocked", "message": "need input", "updated": "2026-11-28T09:00:00Z"}; !reflect.DeepEqual(login["status"], want) {
		t.Fatalf("status = %v; want %v", login["status"], want)
	}
	wantRepos := []any{
		map[string]any{"name": "api", "branch": "u/me/login-1", "dirty": 2.0, "commits": 3.0, "unpushed": 3.0, "orphaned": false, "pr": "OPEN"},
		map[string]any{"name": "ghost", "dirty": 0.0, "commits": 0.0, "unpushed": 0.0, "orphaned": true},
	}
	if !reflect.DeepEqual(login["repos"], wantRepos) {
		t.Fatalf("repos = %v; want %v", login["repos"], wantRepos)
	}
	empty := byTopic["work-empty"]
	if empty["session_up"] != false || !reflect.DeepEqual(empty["repos"], []any{}) {
		t.Fatalf("empty = %v", empty)
	}
	if st := empty["status"].(map[string]any); st["state"] != "creating" {
		t.Fatalf("empty status = %v", st)
	}
}

func TestLsJSONNoTasks(t *testing.T) {
	e := newEnv(t)
	if err := e.app.Ls(context.Background(), tmt.LsOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	if got := e.out.String(); got != "[]\n" {
		t.Fatalf("out = %q; want []", got)
	}
}

func TestLsTable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	var deleted []string
	e.addWorktree(t, task, "api", &fakeRepo{branch: "b", own: 1, deleted: &deleted})
	e.addWorktree(t, task, "web", &fakeRepo{branch: "b", deleted: &deleted})
	e.out.Reset()
	if err := e.app.Ls(ctx, tmt.LsOptions{}); err != nil {
		t.Fatal(err)
	}
	want := "TASK        BASE  SESSION  REPO  BRANCH  DIRTY  COMMITS  UNPUSHED\n" +
		"work-login  work  down     api   b       0      1        1\n" +
		"                           web   b       0      0        0\n"
	if got := e.out.String(); got != want {
		t.Fatalf("out =\n%s\nwant\n%s", got, want)
	}
}

func gcEnv(t *testing.T) (*env, *[]string) {
	t.Helper()
	e := newEnv(t)
	if err := e.app.New(context.Background(), tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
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
	e.app.Forges = &fakeForge{states: map[string]tmt.PRState{"u/me/login-1": tmt.PROpen}}
	return e, &deleted
}

func TestGCWithoutYesAborts(t *testing.T) {
	e, deleted := gcEnv(t)
	if err := e.app.GC(context.Background(), false); !errors.Is(err, tmt.ErrAborted) {
		t.Fatalf("GC = %v; want ErrAborted", err)
	}
	if len(e.prompt.asked) != 1 || len(*deleted) != 0 {
		t.Fatalf("asked = %v, deleted = %v", e.prompt.asked, *deleted)
	}
}

func TestGCYesSkipsConfirm(t *testing.T) {
	e, deleted := gcEnv(t)
	if err := e.app.GC(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(e.prompt.asked) != 0 {
		t.Fatalf("asked = %v; want none", e.prompt.asked)
	}
	if !reflect.DeepEqual(*deleted, []string{"old"}) {
		t.Fatalf("deleted = %v; want [old]", *deleted)
	}
}

func TestCloseYesSkipsConfirm(t *testing.T) {
	e := newEnv(t)
	e.mux.current = "scratch"
	if err := e.app.Close(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(e.prompt.asked) != 1 || len(e.mux.killed) != 0 {
		t.Fatalf("asked = %v, killed = %v", e.prompt.asked, e.mux.killed)
	}
	e.prompt.asked = nil
	if err := e.app.Close(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(e.prompt.asked) != 0 || !reflect.DeepEqual(e.mux.killed, []string{"scratch"}) {
		t.Fatalf("asked = %v, killed = %v", e.prompt.asked, e.mux.killed)
	}
}

func TestCloseYesRefusesUnsafeTask(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	var deleted []string
	e.addWorktree(t, task, "api", &fakeRepo{branch: "b", dirty: 1, deleted: &deleted})
	e.mux.current = "work-login"
	if err := e.app.Close(ctx, true); !errors.Is(err, tmt.ErrUnsafe) {
		t.Fatalf("Close = %v; want ErrUnsafe", err)
	}
	if len(e.prompt.asked) != 0 || len(e.mux.killed) != 0 {
		t.Fatalf("asked = %v, killed = %v", e.prompt.asked, e.mux.killed)
	}
}

func TestSetAgentStatus(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.app.SetAgentStatus(ctx, tmt.StatusOptions{Topic: "work-login", State: "bogus"}); err == nil {
		t.Fatal("expected error for unknown state")
	}
	if err := e.app.SetAgentStatus(ctx, tmt.StatusOptions{Topic: "work-login", State: tmt.StateFinished, Message: "done"}); err != nil {
		t.Fatal(err)
	}
	want := tmt.TaskStatus{State: tmt.StateFinished, Message: "done", Updated: fixedNow}
	if st := e.status(t, e.task(t, "work-login")); !reflect.DeepEqual(st, want) {
		t.Fatalf("status = %+v; want %+v", st, want)
	}
	if len(e.mux.statuses) != 0 {
		t.Fatalf("mux statuses = %v; want none outside the task session", e.mux.statuses)
	}

	e.mux.current = "work-login"
	if err := e.app.SetAgentStatus(ctx, tmt.StatusOptions{State: tmt.StateBlocked}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.mux.statuses, []tmt.MuxStatus{tmt.MuxBlocked}) {
		t.Fatalf("mux statuses = %v", e.mux.statuses)
	}
}

type failingMux struct{ fakeMux }

func (m *failingMux) EnsureSession(context.Context, tmt.Session) error {
	return errors.New("no server")
}

func TestNewRollsBackOnSessionError(t *testing.T) {
	e := newEnv(t)
	e.git.repos[filepath.Join(e.base, "api")] = &fakeRepo{path: filepath.Join(e.base, "api")}
	e.app.Mux = &failingMux{}
	err := e.app.New(context.Background(), tmt.NewOptions{Base: e.base, Topic: "login", Repos: []string{"api"}, Detach: true})
	if err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(filepath.Join(e.root, "work", "work-login")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("task dir left behind: %v", err)
	}
}

func (e *env) eventTypes(t *testing.T) []string {
	t.Helper()
	var got []string
	if _, err := e.events.Read(context.Background(), 0, func(ev tmt.Event) error {
		got = append(got, string(ev.Type)+":"+ev.Topic)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestLifecycleEvents(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.Fill(ctx, "work-login", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.app.SetAgentStatus(ctx, tmt.StatusOptions{Topic: "work-login", State: tmt.StateFinished, Message: "done"}); err != nil {
		t.Fatal(err)
	}
	if err := e.app.Done(ctx, tmt.DoneOptions{Topic: "work-login", Yes: true}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"task.created:work-login",
		"status.changed:work-login",
		"session.opened:work-login",
		"status.changed:work-login",
		"task.ready:work-login",
		"status.changed:work-login",
		"status.changed:work-login",
		"task.removed:work-login",
	}
	if got := e.eventTypes(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v\nwant %v", got, want)
	}
}

func TestNewRecordsParent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "parent", Detach: true}); err != nil {
		t.Fatal(err)
	}
	e.mux.current = "work-parent"
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "child", Detach: true}); err != nil {
		t.Fatal(err)
	}
	if p := e.task(t, "work-child").Parent; p != "work-parent" {
		t.Fatalf("Parent = %q", p)
	}
	e.mux.current = ""
	e.environ[tmt.EnvTask] = "work-parent"
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "other", Detach: true}); err != nil {
		t.Fatal(err)
	}
	if p := e.task(t, "work-other").Parent; p != "work-parent" {
		t.Fatalf("Parent from env = %q", p)
	}
	if p := e.task(t, "work-parent").Parent; p != "" {
		t.Fatalf("root Parent = %q", p)
	}
}

func TestShowEventsFilters(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, topic := range []string{"login", "signup"} {
		if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: topic, Detach: true}); err != nil {
			t.Fatal(err)
		}
	}
	lines := func(o tmt.EventsOptions) []tmt.Event {
		t.Helper()
		e.out.Reset()
		o.JSON = true
		if err := e.app.ShowEvents(ctx, o); err != nil {
			t.Fatal(err)
		}
		var got []tmt.Event
		for line := range strings.SplitSeq(strings.TrimSpace(e.out.String()), "\n") {
			var ev tmt.Event
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				t.Fatalf("line %q: %v", line, err)
			}
			got = append(got, ev)
		}
		return got
	}
	got := lines(tmt.EventsOptions{Topics: []string{"work-signup"}, Types: []string{"task.*"}})
	if len(got) != 1 || got[0].Type != tmt.EventTaskCreated || got[0].Topic != "work-signup" {
		t.Fatalf("filtered = %+v", got)
	}
	all := lines(tmt.EventsOptions{})
	got = lines(tmt.EventsOptions{Since: all[len(all)-2].Seq, HasSince: true})
	if len(got) != 1 || got[0].Seq != all[len(all)-1].Seq {
		t.Fatalf("since = %+v", got)
	}
}

func TestWait(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.app.Wait(ctx, tmt.WaitOptions{Topic: "work-login", Until: []string{"creating"}}); err != nil {
		t.Fatalf("Wait on the current state = %v", err)
	}
	if err := e.app.Wait(ctx, tmt.WaitOptions{Topic: "work-login", Timeout: 50 * time.Millisecond}); !errors.Is(err, tmt.ErrTimeout) {
		t.Fatalf("Wait = %v; want timeout", err)
	}

	e.out.Reset()
	done := make(chan error, 1)
	go func() { done <- e.app.Wait(ctx, tmt.WaitOptions{Topic: "work-login", Timeout: 5 * time.Second}) }()
	time.Sleep(100 * time.Millisecond)
	status := *e.app
	status.Out = &bytes.Buffer{}
	if err := status.SetAgentStatus(ctx, tmt.StatusOptions{Topic: "work-login", State: tmt.StateBlocked, Message: "need keys"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Wait = %v", err)
	}
	var ev tmt.Event
	if err := json.Unmarshal(e.out.Bytes(), &ev); err != nil || ev.Type != tmt.EventStatusChanged || ev.Data["state"] != "blocked" {
		t.Fatalf("Wait printed %q (%v)", e.out.String(), err)
	}
}

func (e *env) hook(t *testing.T, event, input string) string {
	t.Helper()
	e.out.Reset()
	if err := e.app.Hook(context.Background(), "claude", event, strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	return e.out.String()
}

func (e *env) running(t *testing.T) tmt.Task {
	t.Helper()
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.Fill(ctx, "work-login", nil); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	e.environ[tmt.EnvDir] = task.Dir
	return task
}

func TestHookTracksActivity(t *testing.T) {
	e := newEnv(t)
	task := e.running(t)
	if len(e.agent.hooked) == 0 {
		t.Fatal("hooks were never written")
	}
	steps := []struct {
		event, input string
		want         tmt.Activity
	}{
		{"SessionStart", `{"source":"startup"}`, tmt.ActivityIdle},
		{"UserPromptSubmit", `{"prompt":"go"}`, tmt.ActivityWorking},
		{"Stop", `{}`, tmt.ActivityIdle},
		{"SessionEnd", `{"reason":"other"}`, tmt.ActivityExited},
	}
	for _, s := range steps {
		out := e.hook(t, s.event, s.input)
		if s.event == "Stop" && strings.TrimSpace(out) != "{}" {
			t.Fatalf("Stop output = %q", out)
		}
		if st := e.status(t, task); st.Activity != s.want || st.State != tmt.StateRunning {
			t.Fatalf("after %s: %+v", s.event, st)
		}
	}
}

func TestHookIgnoresSubagentsAndUnknownTasks(t *testing.T) {
	e := newEnv(t)
	if out := e.hook(t, "Stop", `{"cwd":"/nowhere"}`); out != "" {
		t.Fatalf("out = %q", out)
	}
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	e.hook(t, "UserPromptSubmit", `{"cwd":"`+task.Dir+`","agent_id":"sub-1"}`)
	if st := e.status(t, task); st.Activity != "" {
		t.Fatalf("subagent changed activity: %+v", st)
	}
	e.hook(t, "UserPromptSubmit", `{"cwd":"`+filepath.Join(task.Dir, "nested")+`"}`)
	if st := e.status(t, task); st.Activity != tmt.ActivityWorking {
		t.Fatalf("cwd fallback did not resolve the task: %+v", st)
	}
}

func TestSendDeliversThroughHooksAndNudgesIdleAgents(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.running(t)
	e.mux.live["work-login"] = true
	e.mux.windows = map[string]tmt.WindowID{"work-login/agent": "@1"}
	e.mux.panes = map[tmt.WindowID][]tmt.Pane{"@1": {{ID: "%1"}}}

	e.hook(t, "UserPromptSubmit", `{}`)
	if err := e.app.Send(ctx, tmt.SendOptions{Topic: "work-login", From: "work-root", Text: "also fix signup"}); err != nil {
		t.Fatal(err)
	}
	if len(e.mux.ran) != 0 {
		t.Fatalf("nudged a working agent: %v", e.mux.ran)
	}
	var stop struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	out := e.hook(t, "Stop", `{}`)
	if err := json.Unmarshal([]byte(out), &stop); err != nil {
		t.Fatalf("Stop output %q: %v", out, err)
	}
	if stop.Decision != "block" || !strings.Contains(stop.Reason, "Message from work-root") || !strings.Contains(stop.Reason, "also fix signup") {
		t.Fatalf("Stop = %+v", stop)
	}
	if out := e.hook(t, "Stop", `{"stop_hook_active":true}`); strings.TrimSpace(out) != "{}" {
		t.Fatalf("second Stop re-delivered: %q", out)
	}

	if err := e.app.Send(ctx, tmt.SendOptions{Topic: "work-login", Text: "status?"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.mux.ran["%1"], "tmt message") {
		t.Fatalf("ran = %v", e.mux.ran)
	}
	var submit struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	out = e.hook(t, "UserPromptSubmit", `{"prompt":"You have a new tmt message"}`)
	if err := json.Unmarshal([]byte(out), &submit); err != nil {
		t.Fatalf("UserPromptSubmit output %q: %v", out, err)
	}
	if submit.HookSpecificOutput.HookEventName != "UserPromptSubmit" || !strings.Contains(submit.HookSpecificOutput.AdditionalContext, "Message from the user") {
		t.Fatalf("UserPromptSubmit = %+v", submit)
	}

	var via []string
	if _, err := e.events.Read(ctx, 0, func(ev tmt.Event) error {
		if ev.Type == tmt.EventMessageDelivered {
			via = append(via, ev.Data["via"].(string))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(via, []string{"stop_hook", "context"}) {
		t.Fatalf("delivered via = %v", via)
	}
}

func TestSendDoesNotNudgeExitedOrUnknownAgents(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.running(t)
	e.mux.live["work-login"] = true
	e.mux.windows = map[string]tmt.WindowID{"work-login/agent": "@1"}
	e.mux.panes = map[tmt.WindowID][]tmt.Pane{"@1": {{ID: "%1"}}}
	if err := e.app.Send(ctx, tmt.SendOptions{Topic: "work-login", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	e.hook(t, "SessionEnd", `{}`)
	if err := e.app.Send(ctx, tmt.SendOptions{Topic: "work-login", Text: "hi again"}); err != nil {
		t.Fatal(err)
	}
	if len(e.mux.ran) != 0 {
		t.Fatalf("nudged = %v", e.mux.ran)
	}
	out := e.hook(t, "SessionStart", `{"source":"startup"}`)
	if !strings.Contains(out, "hi again") || !strings.Contains(out, `"SessionStart"`) {
		t.Fatalf("SessionStart did not deliver queued messages: %q", out)
	}
}

func TestInboxPeekAndClaim(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{"one", "two"} {
		if err := e.app.Send(ctx, tmt.SendOptions{Topic: "work-login", Text: msg, NoNudge: true}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(peek bool) []tmt.Message {
		t.Helper()
		e.out.Reset()
		if err := e.app.ShowInbox(ctx, tmt.InboxOptions{Topic: "work-login", Peek: peek, JSON: true}); err != nil {
			t.Fatal(err)
		}
		var msgs []tmt.Message
		if err := json.Unmarshal(e.out.Bytes(), &msgs); err != nil {
			t.Fatal(err)
		}
		return msgs
	}
	if got := read(true); len(got) != 2 || got[0].Text != "one" || got[1].Text != "two" {
		t.Fatalf("peek = %+v", got)
	}
	if got := read(false); len(got) != 2 {
		t.Fatalf("claim = %+v", got)
	}
	if got := read(false); len(got) != 0 {
		t.Fatalf("claimed twice: %+v", got)
	}
}

func TestHookPermissionPromptBlocksAndRestores(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	task := e.running(t)
	e.hook(t, "UserPromptSubmit", `{}`)
	e.hook(t, "Notification", `{"notification_type":"permission_prompt","message":"Claude needs your permission to use Bash"}`)
	st := e.status(t, task)
	if st.Activity != tmt.ActivityWaiting || st.State != tmt.StateBlocked || !st.Auto || st.Message != "awaiting permission" {
		t.Fatalf("after permission prompt = %+v", st)
	}
	e.hook(t, "PostToolUse", `{"tool_name":"Bash"}`)
	st = e.status(t, task)
	if st.Activity != tmt.ActivityWorking || st.State != tmt.StateRunning || st.Auto {
		t.Fatalf("after approval = %+v", st)
	}

	if err := e.app.SetAgentStatus(ctx, tmt.StatusOptions{Topic: "work-login", State: tmt.StateBlocked, Message: "need keys"}); err != nil {
		t.Fatal(err)
	}
	e.hook(t, "UserPromptSubmit", `{}`)
	if st := e.status(t, task); st.State != tmt.StateBlocked || st.Message != "need keys" {
		t.Fatalf("declared blocked state was overridden: %+v", st)
	}
	e.hook(t, "PermissionRequest", `{"tool_name":"Bash"}`)
	if st := e.status(t, task); st.State != tmt.StateBlocked || st.Message != "need keys" || st.Auto {
		t.Fatalf("permission prompt replaced a declared block: %+v", st)
	}
}

func TestPostToolUseDeliversMidTurnAndWaitingAgentsAreNotNudged(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.running(t)
	e.mux.live["work-login"] = true
	e.mux.windows = map[string]tmt.WindowID{"work-login/agent": "@1"}
	e.mux.panes = map[tmt.WindowID][]tmt.Pane{"@1": {{ID: "%1"}}}
	e.hook(t, "Notification", `{"notification_type":"permission_prompt"}`)
	if err := e.app.Send(ctx, tmt.SendOptions{Topic: "work-login", Text: "use the staging db"}); err != nil {
		t.Fatal(err)
	}
	if len(e.mux.ran) != 0 {
		t.Fatalf("nudged a waiting agent: %v", e.mux.ran)
	}
	out := e.hook(t, "PostToolUse", `{"tool_name":"Bash"}`)
	if !strings.Contains(out, `"PostToolUse"`) || !strings.Contains(out, "use the staging db") {
		t.Fatalf("PostToolUse output = %q", out)
	}
}

func TestWaitOnActivity(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.running(t)
	e.hook(t, "UserPromptSubmit", `{}`)
	done := make(chan error, 1)
	e.out.Reset()
	go func() {
		done <- e.app.Wait(ctx, tmt.WaitOptions{Topic: "work-login", Until: []string{"idle"}, Timeout: 5 * time.Second})
	}()
	time.Sleep(100 * time.Millisecond)
	hooks := *e.app
	hooks.Out = &bytes.Buffer{}
	if err := hooks.Hook(ctx, "claude", "Stop", strings.NewReader(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Wait = %v", err)
	}
	var ev tmt.Event
	if err := json.Unmarshal(e.out.Bytes(), &ev); err != nil || ev.Type != tmt.EventAgentActivity || ev.Data["activity"] != "idle" {
		t.Fatalf("Wait printed %q (%v)", e.out.String(), err)
	}
}

func (e *env) eventsAfter(t *testing.T, since uint64) []tmt.Event {
	t.Helper()
	var got []tmt.Event
	if _, err := e.events.Read(context.Background(), since, func(ev tmt.Event) error {
		got = append(got, ev)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

func summarize(events []tmt.Event) []string {
	var out []string
	for _, ev := range events {
		s := string(ev.Type)
		for _, k := range []string{"cause", "repo", "state", "prev", "commits", "first"} {
			if v, ok := ev.Data[k]; ok {
				s += fmt.Sprintf(" %s=%v", k, v)
			}
		}
		out = append(out, s)
	}
	return out
}

func TestReconcilerEmitsObservedChanges(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	forge := &fakeForge{states: map[string]tmt.PRState{}}
	e.app.Forges = forge
	now := fixedNow
	e.app.Now = func() time.Time { return now }
	if err := e.app.New(ctx, tmt.NewOptions{Base: e.base, Topic: "login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	task := e.task(t, "work-login")
	repo := &fakeRepo{branch: "u/me/login-1", own: 2, heads: map[string]string{}}
	e.addWorktree(t, task, "api", repo)

	step := func() []string {
		t.Helper()
		last, err := e.events.Last(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.app.ReconcileOnce(ctx); err != nil {
			t.Fatal(err)
		}
		now = now.Add(2 * time.Minute)
		return summarize(e.eventsAfter(t, last))
	}

	if got := step(); len(got) != 0 {
		t.Fatalf("baseline emitted %v", got)
	}
	e.mux.live["work-login"] = true
	repo.heads["origin/u/me/login-1"] = "abc"
	forge.states["u/me/login-1"] = tmt.PROpen
	if got, want := step(), []string{"session.opened cause=external", "commits.pushed repo=api first=true"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after push = %v\nwant %v", got, want)
	}
	e.mux.live["work-login"] = false
	repo.heads["origin/u/me/login-1"] = "def"
	forge.states["u/me/login-1"] = tmt.PRMerged
	want := []string{"session.closed cause=vanished", "commits.pushed repo=api commits=2", "pr.changed repo=api state=MERGED prev=OPEN"}
	if got := step(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after merge = %v\nwant %v", got, want)
	}
	if got := step(); len(got) != 0 {
		t.Fatalf("steady state emitted %v", got)
	}

	if err := e.app.Open(ctx, tmt.OpenOptions{Topic: "work-login", Detach: true}); err != nil {
		t.Fatal(err)
	}
	e.mux.live["work-login"] = true
	if got := step(); len(got) != 0 {
		t.Fatalf("duplicated a session tmt already reported: %v", got)
	}

	if err := e.store.Remove(ctx, task); err != nil {
		t.Fatal(err)
	}
	if got, want := step(), []string{"task.removed cause=vanished"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after removal = %v\nwant %v", got, want)
	}
}
