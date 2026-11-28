package tmt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

var (
	ErrAborted = errors.New("aborted")
	ErrUnsafe  = errors.New("pass -f to force")
)

const (
	rootWindow   = "agent"
	iconWorktree = "\ue725"
	iconRoot     = "\uf120"
	iconMain     = "\uf07b"
)

type Theme struct {
	Worktree string
	Main     string
	Root     string
	Accent   string
	Dim      string
}

type Config struct {
	Root         string
	BranchPrefix string
	CloneNames   []string
	Self         string
	Theme        Theme
}

type App struct {
	Config Config
	Tasks  TaskStore
	Git    RepoOpener
	Forges ForgeResolver
	Mux    Mux
	Picker Picker
	Prompt Prompter
	Cloner Cloner
	Trash  Trash
	Dirs   DirIndex
	Agents AgentSelector
	Env    EnvTrust
	Shell  DevShell
	Events EventLog
	Hooks  EventHooks
	Out    io.Writer
	Err    io.Writer
	Now    func() time.Time
	Getenv func(string) string
}

func (a *App) getenv(key string) string {
	if a.Getenv != nil {
		return a.Getenv(key)
	}
	return os.Getenv(key)
}

func (a *App) logf(format string, args ...any) {
	fmt.Fprintf(a.Out, "tmt: "+format+"\n", args...)
}

func (a *App) warnf(format string, args ...any) {
	fmt.Fprintf(a.Err, "tmt: "+format+"\n", args...)
}

func (a *App) table(rows [][]string) error {
	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	return w.Flush()
}

func paint(code, s string) string {
	return "\033[" + code + "m" + s + "\033[0m"
}

func (a *App) currentTask(ctx context.Context) (Task, error) {
	if s, err := a.Mux.CurrentSession(ctx); err == nil && s != "" {
		t, err := a.Tasks.BySession(ctx, s)
		if err == nil {
			return t, nil
		}
		if !errors.Is(err, ErrTaskNotFound) {
			return Task{}, err
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return Task{}, err
	}
	return a.Tasks.Containing(ctx, wd)
}

func (a *App) resolveTask(ctx context.Context, topic string) (Task, error) {
	if topic != "" {
		return a.Tasks.ByTopic(ctx, topic)
	}
	t, err := a.currentTask(ctx)
	if errors.Is(err, ErrTaskNotFound) {
		return Task{}, errors.New("not inside a task; pass a topic")
	}
	return t, err
}

func (a *App) entries(ctx context.Context, t Task, kind EntryKind) ([]string, error) {
	all, err := a.Tasks.Entries(ctx, t)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range all {
		if e.Kind == kind {
			names = append(names, e.Name)
		}
	}
	return names, nil
}

func (a *App) worktrees(ctx context.Context, t Task) ([]string, error) {
	return a.entries(ctx, t, EntryWorktree)
}

func (a *App) resolveBase(ctx context.Context, query string) (string, error) {
	if query == "~" || strings.HasPrefix(query, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		query = home + query[1:]
	}
	if fi, err := os.Stat(query); err == nil && fi.IsDir() {
		return filepath.Abs(query)
	}
	dir, err := a.Dirs.Query(ctx, query)
	if err != nil || dir == "" {
		return "", fmt.Errorf("could not resolve %q to a directory", query)
	}
	return dir, nil
}

func (a *App) baseRepos(base string, limit int) ([]string, error) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	var repos []string
	for _, e := range entries {
		p := filepath.Join(base, e.Name())
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() || !a.Git.IsRepo(p) {
			continue
		}
		repos = append(repos, e.Name())
		if limit > 0 && len(repos) == limit {
			break
		}
	}
	return repos, nil
}

func (a *App) checkRepos(base string, repos []string) error {
	var missing []string
	for _, r := range repos {
		if !a.Git.IsRepo(filepath.Join(base, r)) {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("not a git repo under %s: %s", base, strings.Join(missing, " "))
	}
	return nil
}

func (a *App) writeContext(ctx context.Context, t Task) error {
	wts, err := a.worktrees(ctx, t)
	if err != nil {
		return err
	}
	if err := a.agent(t).WriteContext(ctx, t, wts); err != nil {
		return err
	}
	if err := a.agent(t).WriteHooks(ctx, t, a.Config.Self); err != nil {
		return err
	}
	if err := a.Shell.Write(ctx, t); err != nil {
		return err
	}
	if err := a.Env.Allow(ctx, t.Dir); err != nil {
		return err
	}
	a.Env.Warm(t.Dir)
	return nil
}

func (a *App) agentCommand(t Task, withPrompt bool) string {
	promptFile := ""
	if withPrompt && t.Prompt != "" {
		promptFile = filepath.Join(t.Dir, PromptFile)
	}
	env := exportPrefix(append([]string{EnvTask + "=" + shellQuote(t.Topic), EnvDir + "=" + shellQuote(t.Dir)}, a.forwardedEnv()...))
	return a.Env.Wrap(t.Dir, env+a.agent(t).Command(t.Dir, promptFile))
}

var (
	forwardedPathVars = []string{"TMT_ROOT", "TMT_CONFIG"}
	forwardedVars     = []string{"TMT_BRANCH_PREFIX", "TMT_CLONE", "TMT_AGENT", "TMT_CLAUDE_COMMAND", "TMT_MUX"}
)

func (a *App) forwardedEnv() []string {
	var env []string
	for _, k := range forwardedPathVars {
		if v := a.getenv(k); v != "" {
			if abs, err := filepath.Abs(v); err == nil {
				v = abs
			}
			env = append(env, k+"="+shellQuote(v))
		}
	}
	for _, k := range forwardedVars {
		if v := a.getenv(k); v != "" {
			env = append(env, k+"="+shellQuote(v))
		}
	}
	return env
}

func exportPrefix(assignments []string) string {
	if len(assignments) == 0 {
		return ""
	}
	return "export " + strings.Join(assignments, " ") + " && "
}

func (a *App) liveSessions(ctx context.Context) (map[string]bool, error) {
	names, err := a.Mux.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	live := make(map[string]bool, len(names))
	for _, n := range names {
		live[n] = true
	}
	return live, nil
}

func (a *App) setStatus(ctx context.Context, s MuxStatus, msg string) {
	if err := a.Mux.SetStatus(ctx, s, msg); err != nil {
		a.warnf("%v", err)
	}
}

func (a *App) ensureSession(ctx context.Context, t Task, command string) error {
	has, err := a.Mux.HasSession(ctx, t.Session)
	if err != nil {
		return err
	}
	if !has {
		if err := a.agent(t).Trust(ctx, t.Dir); err != nil {
			return err
		}
		if err := a.agent(t).WriteHooks(ctx, t, a.Config.Self); err != nil {
			return err
		}
	}
	wts, err := a.worktrees(ctx, t)
	if err != nil {
		return err
	}
	slices.SortStableFunc(wts, func(x, y string) int {
		return strings.Compare(strings.ToLower(x), strings.ToLower(y))
	})
	windows := make([]Window, len(wts))
	for i, r := range wts {
		windows[i] = Window{Name: r, Dir: filepath.Join(t.Dir, r)}
	}
	if err := a.Mux.EnsureSession(ctx, Session{
		Name:     t.Session,
		Dir:      t.Dir,
		Owner:    t.Dir,
		RootName: rootWindow,
		Command:  command,
		Windows:  windows,
	}); err != nil {
		return err
	}
	if !has {
		a.emit(ctx, t, EventSessionOpened, SourceCLI, nil)
	}
	return nil
}

func (a *App) open(ctx context.Context, t Task) error {
	if err := a.ensureSession(ctx, t, a.agentCommand(t, false)); err != nil {
		return err
	}
	return a.Mux.Attach(ctx, t.Session)
}

func (a *App) agent(t Task) Agent {
	return a.Agents.For(t.Base)
}
