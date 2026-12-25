package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

type call struct {
	method string
	args   []any
}

type fakeApp struct {
	calls []call
	err   error
}

func (f *fakeApp) record(method string, args ...any) error {
	f.calls = append(f.calls, call{method, args})
	return f.err
}

func (f *fakeApp) New(_ context.Context, o tmt.NewOptions) error { return f.record("New", o) }
func (f *fakeApp) Init(_ context.Context, o tmt.InitOptions) error {
	return f.record("Init", o)
}
func (f *fakeApp) Refresh(_ context.Context, topic string) error {
	return f.record("Refresh", topic)
}
func (f *fakeApp) Add(_ context.Context, topic string, repos []string) error {
	return f.record("Add", topic, repos)
}
func (f *fakeApp) Open(_ context.Context, o tmt.OpenOptions) error { return f.record("Open", o) }
func (f *fakeApp) Ls(_ context.Context, o tmt.LsOptions) error     { return f.record("Ls", o) }
func (f *fakeApp) Fresh(_ context.Context, query string) error     { return f.record("Fresh", query) }
func (f *fakeApp) Done(_ context.Context, o tmt.DoneOptions) error { return f.record("Done", o) }
func (f *fakeApp) Fork(_ context.Context, o tmt.ForkOptions) (tmt.Task, error) {
	err := f.record("Fork", o)
	return tmt.Task{Dir: "/t/fork", Topic: "fork-2"}, err
}
func (f *fakeApp) Close(_ context.Context, yes bool) error { return f.record("Close", yes) }
func (f *fakeApp) GC(_ context.Context, yes bool) error    { return f.record("GC", yes) }
func (f *fakeApp) Pick(context.Context) error              { return f.record("Pick") }
func (f *fakeApp) Switch(context.Context) error            { return f.record("Switch") }
func (f *fakeApp) Window(_ context.Context, o tmt.WindowOptions) error {
	return f.record("Window", o)
}
func (f *fakeApp) Create(context.Context) error { return f.record("Create") }
func (f *fakeApp) Fill(_ context.Context, topic string, repos []string) (string, error) {
	return "ccp", f.record("Fill", topic, repos)
}
func (f *fakeApp) AgentWorktree(_ context.Context, in io.Reader, out io.Writer) error {
	data, _ := io.ReadAll(in)
	fmt.Fprintln(out, "/t/agent")
	return f.record("AgentWorktree", string(data))
}
func (f *fakeApp) AgentStart(_ context.Context, in io.Reader, _ io.Writer) error {
	data, _ := io.ReadAll(in)
	return f.record("AgentStart", string(data))
}
func (f *fakeApp) AgentStop(_ context.Context, in io.Reader) error {
	data, _ := io.ReadAll(in)
	return f.record("AgentStop", string(data))
}
func (f *fakeApp) Follow(_ context.Context, path string) error { return f.record("Follow", path) }
func (f *fakeApp) Preview(_ context.Context, kind, dir, name string) error {
	return f.record("Preview", kind, dir, name)
}
func (f *fakeApp) Complete(_ context.Context, kind, arg string) error {
	return f.record("Complete", kind, arg)
}

var _ app = (*tmt.App)(nil)

type harness struct {
	app     *fakeApp
	builds  int
	closed  int
	stdout  bytes.Buffer
	stderr  bytes.Buffer
	runCode int
}

func execute(t *testing.T, f *fakeApp, args ...string) *harness {
	t.Helper()
	h := &harness{app: f}
	cmd := newRootCmd(func() (app, func() error, error) {
		h.builds++
		return f, func() error { h.closed++; return nil }, nil
	})
	cmd.SetOut(&h.stdout)
	cmd.SetErr(&h.stderr)
	h.runCode = run(context.Background(), cmd, args, &h.stderr)
	return h
}

func TestDispatch(t *testing.T) {
	cases := []struct {
		args []string
		want call
	}{
		{[]string{"create"}, call{"Create", nil}},
		{[]string{"new", "web", "login"}, call{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Repos: []string{}}}}},
		{[]string{"new", "-B", "feat/x", "web", "login", "api", "ui"}, call{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Branch: "feat/x", Repos: []string{"api", "ui"}}}}},
		{[]string{"new", "web", "login", "api", "-B", "b"}, call{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Branch: "b", Repos: []string{"api"}}}}},
		{[]string{"new", "-d", "--prompt", " fix it \n", "web", "login", "api"}, call{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Repos: []string{"api"}, Prompt: "fix it", Detach: true}}}},
		{[]string{"new", "web", "login", "--detach"}, call{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Repos: []string{}, Detach: true}}}},
		{[]string{"init"}, call{"Init", []any{tmt.InitOptions{}}}},
		{[]string{"init", "-f", "--description", "x", "/t/repo"}, call{"Init", []any{tmt.InitOptions{Dir: "/t/repo", Description: "x", Force: true}}}},
		{[]string{"__devshell", "login"}, call{"Refresh", []any{"login"}}},
		{[]string{"add", "api"}, call{"Add", []any{"", []string{"api"}}}},
		{[]string{"add", "-t", "login", "api", "ui"}, call{"Add", []any{"login", []string{"api", "ui"}}}},
		{[]string{"open"}, call{"Open", []any{tmt.OpenOptions{}}}},
		{[]string{"open", "login"}, call{"Open", []any{tmt.OpenOptions{Topic: "login"}}}},
		{[]string{"open", "-d", "--prompt", "go", "login"}, call{"Open", []any{tmt.OpenOptions{Topic: "login", Prompt: "go", Detach: true}}}},
		{[]string{"ls"}, call{"Ls", []any{tmt.LsOptions{}}}},
		{[]string{"ls", "-p"}, call{"Ls", []any{tmt.LsOptions{PR: true}}}},
		{[]string{"ls", "--json"}, call{"Ls", []any{tmt.LsOptions{JSON: true}}}},
		{[]string{"ls", "--json", "-p"}, call{"Ls", []any{tmt.LsOptions{PR: true, JSON: true}}}},
		{[]string{"fresh"}, call{"Fresh", []any{""}}},
		{[]string{"fresh", "~/src"}, call{"Fresh", []any{"~/src"}}},
		{[]string{"done"}, call{"Done", []any{tmt.DoneOptions{}}}},
		{[]string{"done", "-f", "-y", "login"}, call{"Done", []any{tmt.DoneOptions{Topic: "login", Force: true, Yes: true}}}},
		{[]string{"done", "-fy"}, call{"Done", []any{tmt.DoneOptions{Force: true, Yes: true}}}},
		{[]string{"done", "login", "-f"}, call{"Done", []any{tmt.DoneOptions{Topic: "login", Force: true}}}},
		{[]string{"done", "-y", "login", "-f"}, call{"Done", []any{tmt.DoneOptions{Topic: "login", Force: true, Yes: true}}}},
		{[]string{"close"}, call{"Close", []any{false}}},
		{[]string{"close", "-y"}, call{"Close", []any{true}}},
		{[]string{"gc"}, call{"GC", []any{false}}},
		{[]string{"gc", "--yes"}, call{"GC", []any{true}}},
		{[]string{"pick"}, call{"Pick", nil}},
		{[]string{"switch"}, call{"Switch", nil}},
		{[]string{"window", "api"}, call{"Window", []any{tmt.WindowOptions{Name: "api", Command: []string{}}}}},
		{[]string{"window", "-s", "w1", "-C", "/t/api", "api", "--", "nvim", "+3", "a b"}, call{"Window", []any{tmt.WindowOptions{Session: "w1", Name: "api", Dir: "/t/api", Command: []string{"nvim", "+3", "a b"}}}}},
		{[]string{"__preview", "task", "/t/web/web-login"}, call{"Preview", []any{"task", "/t/web/web-login", ""}}},
		{[]string{"__preview", "repo", "/t/web/web-login", "api"}, call{"Preview", []any{"repo", "/t/web/web-login", "api"}}},
		{[]string{"_complete", "tasks"}, call{"Complete", []any{"tasks", ""}}},
		{[]string{"__candidates", "base-repos", "web"}, call{"Complete", []any{"base-repos", "web"}}},
		{[]string{"__candidates", "task-repos", "-x"}, call{"Complete", []any{"task-repos", "-x"}}},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			h := execute(t, &fakeApp{}, c.args...)
			if h.runCode != 0 {
				t.Fatalf("code = %d; stderr %q", h.runCode, h.stderr.String())
			}
			if want := []call{c.want}; !reflect.DeepEqual(h.app.calls, want) {
				t.Fatalf("calls = %#v; want %#v", h.app.calls, want)
			}
			if h.builds != 1 || h.closed != 1 {
				t.Fatalf("builds = %d, closed = %d; want 1, 1", h.builds, h.closed)
			}
		})
	}
}

func TestForkOutput(t *testing.T) {
	h := execute(t, &fakeApp{}, "__fork", "--dir", "/t/web/web-login")
	if h.runCode != 0 {
		t.Fatalf("code = %d; stderr %q", h.runCode, h.stderr.String())
	}
	if got, want := strings.TrimSpace(h.stdout.String()), `{"dir":"/t/fork","topic":"fork-2"}`; got != want {
		t.Fatalf("stdout = %q; want %q", got, want)
	}
	want := []call{{"Fork", []any{tmt.ForkOptions{Dir: "/t/web/web-login"}}}}
	if !reflect.DeepEqual(h.app.calls, want) {
		t.Fatalf("calls = %#v; want %#v", h.app.calls, want)
	}
}

func TestArgErrors(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"new"}, "tmt: usage: tmt new [-d] [-B branch] [--agent-args args] [--prompt text | --prompt-file path] <base> <topic> [repo...]\n"},
		{[]string{"new", "web"}, "tmt: usage: tmt new [-d] [-B branch] [--agent-args args] [--prompt text | --prompt-file path] <base> <topic> [repo...]\n"},
		{[]string{"init", "a", "b"}, "tmt: usage: tmt init [-f] [--description text] [dir]\n"},
		{[]string{"add"}, "tmt: usage: tmt add [-t topic] <repo...>\n"},
		{[]string{"add", "-t", "login"}, "tmt: usage: tmt add [-t topic] <repo...>\n"},
		{[]string{"open", "a", "b"}, "tmt: usage: tmt open [-d] [--agent-args args] [--prompt text | --prompt-file path] [topic]\n"},
		{[]string{"ls", "x"}, "tmt: usage: tmt ls [-p] [--json]\n"},
		{[]string{"fresh", "a", "b"}, "tmt: usage: tmt fresh [base]\n"},
		{[]string{"done", "a", "b"}, "tmt: usage: tmt done [-f] [-y] [topic]\n"},
		{[]string{"done", "a", "-f", "b"}, "tmt: usage: tmt done [-f] [-y] [topic]\n"},
		{[]string{"close", "x"}, "tmt: usage: tmt close [-y]\n"},
		{[]string{"gc", "x"}, "tmt: usage: tmt gc [-y]\n"},
		{[]string{"__preview", "task"}, "tmt: usage: tmt __preview <kind> <dir> [name]\n"},
		{[]string{"__candidates"}, "tmt: usage: tmt __candidates <kind> [arg]\n"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			h := execute(t, &fakeApp{}, c.args...)
			if h.runCode != 1 {
				t.Fatalf("code = %d; want 1", h.runCode)
			}
			if got := h.stderr.String(); got != c.want {
				t.Fatalf("stderr = %q; want %q", got, c.want)
			}
			if h.builds != 0 || len(h.app.calls) != 0 {
				t.Fatalf("builds = %d, calls = %v; want none", h.builds, h.app.calls)
			}
		})
	}
}

func TestPromptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt.md")
	if err := os.WriteFile(path, []byte("\nfix the login bug\nthen add tests\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := execute(t, &fakeApp{}, "new", "--prompt-file", path, "web", "login")
	if h.runCode != 0 {
		t.Fatalf("code = %d; stderr %q", h.runCode, h.stderr.String())
	}
	want := []call{{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Repos: []string{}, Prompt: "fix the login bug\nthen add tests"}}}}
	if !reflect.DeepEqual(h.app.calls, want) {
		t.Fatalf("calls = %#v; want %#v", h.app.calls, want)
	}
}

func TestPromptStdin(t *testing.T) {
	f := &fakeApp{}
	cmd := newRootCmd(func() (app, func() error, error) { return f, nil, nil })
	cmd.SetIn(strings.NewReader("from stdin\n"))
	var stderr bytes.Buffer
	if code := run(context.Background(), cmd, []string{"open", "--prompt-file", "-", "login"}, &stderr); code != 0 {
		t.Fatalf("code = %d; stderr %q", code, stderr.String())
	}
	want := []call{{"Open", []any{tmt.OpenOptions{Topic: "login", Prompt: "from stdin"}}}}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("calls = %#v; want %#v", f.calls, want)
	}
}

func TestPromptErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, args := range [][]string{
		{"new", "--prompt", "a", "--prompt-file", missing, "web", "login"},
		{"new", "--prompt-file", missing, "web", "login"},
	} {
		h := execute(t, &fakeApp{}, args...)
		if h.runCode != 1 || len(h.app.calls) != 0 {
			t.Fatalf("%v: code = %d, calls = %v", args, h.runCode, h.app.calls)
		}
	}
}

func TestUnknownFlag(t *testing.T) {
	h := execute(t, &fakeApp{}, "ls", "-x")
	if h.runCode != 1 || !strings.HasPrefix(h.stderr.String(), "tmt: ") {
		t.Fatalf("code = %d, stderr = %q", h.runCode, h.stderr.String())
	}
}

func TestNoArgs(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}} {
		h := execute(t, &fakeApp{}, args...)
		if h.runCode != 1 {
			t.Fatalf("%v: code = %d; want 1", args, h.runCode)
		}
		if h.stderr.String() != usage {
			t.Fatalf("%v: stderr = %q; want usage", args, h.stderr.String())
		}
		if h.stdout.Len() != 0 || h.builds != 0 {
			t.Fatalf("%v: stdout = %q, builds = %d", args, h.stdout.String(), h.builds)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"-h"}, {"--help"}, {"help"}} {
		h := execute(t, &fakeApp{}, args...)
		if h.runCode != 0 {
			t.Fatalf("%v: code = %d; stderr %q", args, h.runCode, h.stderr.String())
		}
		out := h.stdout.String()
		if out != usage {
			t.Fatalf("%v: stdout = %q; want usage", args, out)
		}
		if h.builds != 0 {
			t.Fatalf("%v: built app for help", args)
		}
	}
	for _, sub := range []string{"create", "new", "add", "open", "ls", "fresh", "done", "close", "gc", "pick", "switch", "window"} {
		if !strings.Contains(usage, "tmt "+sub) {
			t.Errorf("usage missing %s", sub)
		}
	}
	if !strings.Contains(usage, "tasks live under $TMT_ROOT/<base name>/<base name>-<topic>") {
		t.Error("usage missing base note")
	}
}

func TestVersion(t *testing.T) {
	h := execute(t, &fakeApp{}, "--version")
	if h.runCode != 0 || !strings.Contains(h.stdout.String(), version) {
		t.Fatalf("code = %d, stdout = %q", h.runCode, h.stdout.String())
	}
}

func TestExitCodes(t *testing.T) {
	cases := []struct {
		err  error
		code int
		msg  string
	}{
		{fmt.Errorf("web-login: api has uncommitted changes; %w", tmt.ErrUnsafe), 2, "tmt: web-login: api has uncommitted changes; pass -f to force\n"},
		{tmt.ErrAborted, 1, "tmt: aborted\n"},
		{errors.New("boom"), 1, "tmt: boom\n"},
	}
	for _, c := range cases {
		h := execute(t, &fakeApp{err: c.err}, "done", "login")
		if h.runCode != c.code {
			t.Errorf("%v: code = %d; want %d", c.err, h.runCode, c.code)
		}
		if got := h.stderr.String(); got != c.msg {
			t.Errorf("%v: stderr = %q; want %q", c.err, got, c.msg)
		}
		if h.closed != 1 {
			t.Errorf("%v: closed = %d; want 1", c.err, h.closed)
		}
	}
}

func TestBuildError(t *testing.T) {
	var stderr bytes.Buffer
	cmd := newRootCmd(func() (app, func() error, error) { return nil, nil, errors.New("no mux") })
	cmd.SetErr(&stderr)
	if code := run(context.Background(), cmd, []string{"gc"}, &stderr); code != 1 {
		t.Fatalf("code = %d; want 1", code)
	}
	if stderr.String() != "tmt: no mux\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCleanupError(t *testing.T) {
	var stderr bytes.Buffer
	f := &fakeApp{}
	cmd := newRootCmd(func() (app, func() error, error) {
		return f, func() error { return errors.New("close tty") }, nil
	})
	if code := run(context.Background(), cmd, []string{"gc"}, &stderr); code != 1 {
		t.Fatalf("code = %d; want 1", code)
	}
	if stderr.String() != "tmt: close tty\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestFillExecsAgent(t *testing.T) {
	var got string
	orig := execShell
	execShell = func(command string) error { got = command; return nil }
	t.Cleanup(func() { execShell = orig })
	h := execute(t, &fakeApp{}, "__fill", "web-login", "api", "ui")
	if h.runCode != 0 {
		t.Fatalf("code = %d; stderr %q", h.runCode, h.stderr.String())
	}
	if want := []call{{"Fill", []any{"web-login", []string{"api", "ui"}}}}; !reflect.DeepEqual(h.app.calls, want) {
		t.Fatalf("calls = %#v; want %#v", h.app.calls, want)
	}
	if got != "ccp" {
		t.Fatalf("exec = %q; want ccp", got)
	}
}

func TestFillErrorSkipsExec(t *testing.T) {
	called := false
	orig := execShell
	execShell = func(string) error { called = true; return nil }
	t.Cleanup(func() { execShell = orig })
	h := execute(t, &fakeApp{err: errors.New("boom")}, "_fill", "web-login", "api")
	if h.runCode != 1 || called {
		t.Fatalf("code = %d, exec called = %v", h.runCode, called)
	}
}

func executeStdin(t *testing.T, f *fakeApp, stdin string, args ...string) *harness {
	t.Helper()
	h := &harness{app: f}
	cmd := newRootCmd(func() (app, func() error, error) {
		h.builds++
		return f, func() error { h.closed++; return nil }, nil
	})
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&h.stdout)
	cmd.SetErr(&h.stderr)
	h.runCode = run(context.Background(), cmd, args, &h.stderr)
	return h
}

func TestAgentHooks(t *testing.T) {
	h := executeStdin(t, &fakeApp{}, `{"name":"agent-1"}`, "__worktree")
	if h.runCode != 0 || h.stdout.String() != "/t/agent\n" {
		t.Fatalf("code = %d, stdout = %q", h.runCode, h.stdout.String())
	}
	if want := []call{{"AgentWorktree", []any{`{"name":"agent-1"}`}}}; !reflect.DeepEqual(h.app.calls, want) {
		t.Fatalf("calls = %#v", h.app.calls)
	}

	h = executeStdin(t, &fakeApp{err: errors.New("no mux")}, `{"agent_id":"1"}`, "__subagent", "start")
	if h.runCode != 0 || h.stderr.String() != "tmt: no mux\n" {
		t.Fatalf("start code = %d, stderr = %q", h.runCode, h.stderr.String())
	}

	h = executeStdin(t, &fakeApp{}, `{"agent_id":"1"}`, "__subagent", "stop")
	if want := []call{{"AgentStop", []any{`{"agent_id":"1"}`}}}; h.runCode != 0 || !reflect.DeepEqual(h.app.calls, want) {
		t.Fatalf("stop code = %d, calls = %#v", h.runCode, h.app.calls)
	}

	if h := execute(t, &fakeApp{}, "__subagent", "bogus"); h.runCode != 1 {
		t.Fatalf("bogus code = %d", h.runCode)
	}

	h = execute(t, &fakeApp{}, "__follow", "/t/a.jsonl")
	if want := []call{{"Follow", []any{"/t/a.jsonl"}}}; h.runCode != 0 || !reflect.DeepEqual(h.app.calls, want) {
		t.Fatalf("follow code = %d, calls = %#v", h.runCode, h.app.calls)
	}
}

func fakeEnv(t *testing.T, initial map[string]string) map[string]string {
	t.Helper()
	m := initial
	oldSet := setenv
	setenv = func(k, v string) error { m[k] = v; return nil }
	t.Cleanup(func() { setenv = oldSet })
	return m
}

func TestAgentArgs(t *testing.T) {
	cases := []struct {
		args    []string
		initial map[string]string
		want    map[string]string
	}{
		{[]string{"new", "web", "login"}, map[string]string{"TMT_AGENT_ARGS": "--x"}, map[string]string{"TMT_AGENT_ARGS": "--x"}},
		{[]string{"new", "--agent-args", "--harness opencode --model opencode/big-pickle", "web", "login"},
			map[string]string{}, map[string]string{"TMT_AGENT_ARGS": "--harness opencode --model opencode/big-pickle"}},
		{[]string{"open", "--agent-args", "--model opus", "login"}, map[string]string{"TMT_AGENT_ARGS": "--x"},
			map[string]string{"TMT_AGENT_ARGS": "--model opus"}},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			got := fakeEnv(t, c.initial)
			h := execute(t, &fakeApp{}, c.args...)
			if h.runCode != 0 {
				t.Fatalf("code = %d; stderr %q", h.runCode, h.stderr.String())
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("env = %v; want %v", got, c.want)
			}
		})
	}
}

func TestAgentFlagIsGone(t *testing.T) {
	got := fakeEnv(t, map[string]string{})
	h := execute(t, &fakeApp{}, "new", "--agent=claude", "web", "login")
	if h.runCode != 1 || h.builds != 0 || len(got) != 0 {
		t.Fatalf("code = %d builds = %d env = %v", h.runCode, h.builds, got)
	}
	if !strings.Contains(h.stderr.String(), "unknown flag: --agent") {
		t.Fatalf("stderr = %q", h.stderr.String())
	}
}
