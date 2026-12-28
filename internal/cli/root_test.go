package cli

import (
	"bytes"
	"context"
	"errors"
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
func (f *fakeApp) Ls(_ context.Context, o tmt.LsOptions) error { return f.record("Ls", o) }
func (f *fakeApp) Fresh(_ context.Context, query string) error { return f.record("Fresh", query) }
func (f *fakeApp) Rm(_ context.Context, o tmt.RmOptions) error { return f.record("Rm", o) }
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
		{[]string{"new", "web", "login"}, call{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Repos: []string{}}}}},
		{[]string{"new", "-B", "feat/x", "web", "login", "api", "ui"}, call{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Branch: "feat/x", Repos: []string{"api", "ui"}}}}},
		{[]string{"new", "web", "login", "api", "-B", "b"}, call{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Branch: "b", Repos: []string{"api"}}}}},
		{[]string{"init"}, call{"Init", []any{tmt.InitOptions{}}}},
		{[]string{"init", "-f", "--description", "x", "/t/repo"}, call{"Init", []any{tmt.InitOptions{Dir: "/t/repo", Description: "x", Force: true}}}},
		{[]string{"__devshell", "login"}, call{"Refresh", []any{"login"}}},
		{[]string{"add", "api"}, call{"Add", []any{"", []string{"api"}}}},
		{[]string{"add", "-t", "login", "api", "ui"}, call{"Add", []any{"login", []string{"api", "ui"}}}},
		{[]string{"ls"}, call{"Ls", []any{tmt.LsOptions{}}}},
		{[]string{"ls", "--json"}, call{"Ls", []any{tmt.LsOptions{JSON: true}}}},
		{[]string{"fresh"}, call{"Fresh", []any{""}}},
		{[]string{"fresh", "~/src"}, call{"Fresh", []any{"~/src"}}},
		{[]string{"rm"}, call{"Rm", []any{tmt.RmOptions{}}}},
		{[]string{"rm", "-f", "-y", "login"}, call{"Rm", []any{tmt.RmOptions{Topic: "login", Force: true, Yes: true}}}},
		{[]string{"rm", "-fy"}, call{"Rm", []any{tmt.RmOptions{Force: true, Yes: true}}}},
		{[]string{"rm", "login", "-f"}, call{"Rm", []any{tmt.RmOptions{Topic: "login", Force: true}}}},
		{[]string{"rm", "-y", "login", "-f"}, call{"Rm", []any{tmt.RmOptions{Topic: "login", Force: true, Yes: true}}}},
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

func TestArgErrors(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"new"}, "tmt: usage: tmt new [-B branch] <base> <topic> [repo...]\n"},
		{[]string{"new", "web"}, "tmt: usage: tmt new [-B branch] <base> <topic> [repo...]\n"},
		{[]string{"init", "a", "b"}, "tmt: usage: tmt init [-f] [--description text] [dir]\n"},
		{[]string{"add"}, "tmt: usage: tmt add [-t topic] <repo...>\n"},
		{[]string{"add", "-t", "login"}, "tmt: usage: tmt add [-t topic] <repo...>\n"},
		{[]string{"ls", "x"}, "tmt: usage: tmt ls [--json]\n"},
		{[]string{"fresh", "a", "b"}, "tmt: usage: tmt fresh [base]\n"},
		{[]string{"rm", "a", "b"}, "tmt: usage: tmt rm [-f] [-y] [topic]\n"},
		{[]string{"rm", "a", "-f", "b"}, "tmt: usage: tmt rm [-f] [-y] [topic]\n"},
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

func TestUnknownFlag(t *testing.T) {
	h := execute(t, &fakeApp{}, "ls", "-x")
	if h.runCode != 1 {
		t.Fatalf("code = %d; want 1", h.runCode)
	}
	if h.builds != 0 {
		t.Fatalf("builds = %d; want 0", h.builds)
	}
}

func TestHelp(t *testing.T) {
	h := execute(t, &fakeApp{}, "--help")
	if h.runCode != 0 {
		t.Fatalf("code = %d", h.runCode)
	}
	if got := h.stdout.String(); got != usage {
		t.Fatalf("help = %q; want usage", got)
	}
}

func TestNoArgs(t *testing.T) {
	h := execute(t, &fakeApp{})
	if h.runCode != 1 || !strings.Contains(h.stderr.String(), "usage:") {
		t.Fatalf("code = %d, stderr = %q", h.runCode, h.stderr.String())
	}
}

func TestVersion(t *testing.T) {
	h := execute(t, &fakeApp{}, "--version")
	if h.runCode != 0 || strings.TrimSpace(h.stdout.String()) != "tmt version dev" {
		t.Fatalf("code = %d, out = %q", h.runCode, h.stdout.String())
	}
}

func TestExitCodes(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{nil, 0},
		{errors.New("boom"), 1},
		{tmt.ErrUnsafe, 2},
	} {
		h := execute(t, &fakeApp{err: tc.err}, "ls")
		if h.runCode != tc.want {
			t.Fatalf("err %v: code = %d; want %d", tc.err, h.runCode, tc.want)
		}
	}
}

func TestBuildError(t *testing.T) {
	cmd := newRootCmd(func() (app, func() error, error) { return nil, nil, errors.New("bad") })
	var stderr bytes.Buffer
	if code := run(context.Background(), cmd, []string{"ls"}, &stderr); code != 1 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(stderr.String(), "bad") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCleanupError(t *testing.T) {
	f := &fakeApp{}
	cmd := newRootCmd(func() (app, func() error, error) {
		return f, func() error { return errors.New("cleanup failed") }, nil
	})
	var stderr bytes.Buffer
	if code := run(context.Background(), cmd, []string{"ls"}, &stderr); code != 1 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(stderr.String(), "cleanup failed") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestFlagAfterArg(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	h := execute(t, &fakeApp{}, "new", "web", "login", "-B", "b")
	if h.runCode != 0 {
		t.Fatalf("code = %d; stderr %q", h.runCode, h.stderr.String())
	}
	want := []call{{"New", []any{tmt.NewOptions{Base: "web", Topic: "login", Branch: "b", Repos: []string{}}}}}
	if !reflect.DeepEqual(h.app.calls, want) {
		t.Fatalf("calls = %#v; want %#v", h.app.calls, want)
	}
}
