package tmt

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var topicPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type NewOptions struct {
	Base   string
	Topic  string
	Branch string
	Repos  []string
	Prompt string
	Detach bool
}

func (a *App) New(ctx context.Context, o NewOptions) error {
	t, err := a.create(ctx, o)
	if err != nil {
		return err
	}
	if o.Detach {
		a.logf("created %s in %s", t.Topic, t.Dir)
		return nil
	}
	return a.Mux.Attach(ctx, t.Session)
}

func (a *App) create(ctx context.Context, o NewOptions) (t Task, err error) {
	base, err := a.resolveBase(ctx, o.Base)
	if err != nil {
		return Task{}, err
	}
	if !topicPattern.MatchString(o.Topic) {
		return Task{}, fmt.Errorf("topic must match %s", topicPattern)
	}
	if err := a.checkRepos(base, o.Repos); err != nil {
		return Task{}, err
	}
	repos := slices.Compact(slices.Sorted(slices.Values(o.Repos)))

	baseName := filepath.Base(base)
	name := baseName + "-" + o.Topic
	branch := o.Branch
	if branch == "" {
		branch = a.Config.BranchPrefix + o.Topic + "-1"
	}
	t = Task{
		Dir:     filepath.Join(a.Config.Root, baseName, name),
		Topic:   name,
		Base:    base,
		Branch:  branch,
		Session: name,
		Parent:  a.parentTopic(ctx),
		Prompt:  o.Prompt,
	}
	if _, err := os.Lstat(t.Dir); err == nil {
		return Task{}, fmt.Errorf("%s already exists", t.Dir)
	}

	if err := a.Tasks.Create(ctx, t); err != nil {
		return Task{}, err
	}
	created := t
	defer func() {
		if err != nil {
			a.rollback(context.WithoutCancel(ctx), created, nil)
		}
	}()
	a.emit(ctx, t, EventTaskCreated, SourceCLI, map[string]any{
		"base":       t.Base,
		"branch":     t.Branch,
		"session":    t.Session,
		"dir":        t.Dir,
		"repos":      repos,
		"has_prompt": t.Prompt != "",
	})

	a.recordStatus(ctx, t, StateCreating, "")
	for _, r := range repos {
		if err := os.Mkdir(filepath.Join(t.Dir, r), 0o755); err != nil {
			return Task{}, err
		}
	}
	if _, err := a.Tasks.LinkMissing(ctx, t); err != nil {
		return Task{}, err
	}
	if err := a.ensureSession(ctx, t, a.fillCommand(t, repos)); err != nil {
		return Task{}, err
	}
	return t, nil
}

func (a *App) fillCommand(t Task, repos []string) string {
	args := append([]string{a.Config.Self, "__fill", t.Topic}, repos...)
	for i, s := range args {
		args[i] = shellQuote(s)
	}
	return exportPrefix(a.forwardedEnv()) + strings.Join(args, " ")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (a *App) Fill(ctx context.Context, topic string, repos []string) (string, error) {
	t, err := a.Tasks.ByTopic(ctx, topic)
	if err != nil {
		return "", err
	}
	a.setStatus(ctx, MuxWorking, "creating worktrees")
	a.recordStatus(ctx, t, StateCreating, "creating worktrees")
	if err := a.fill(ctx, t, repos); err != nil {
		ctx := context.WithoutCancel(ctx)
		a.setStatus(ctx, MuxBlocked, err.Error())
		a.emit(ctx, t, EventTaskFailed, SourceCLI, map[string]any{"error": err.Error()})
		a.recordStatus(ctx, t, StateBlocked, err.Error())
		return "", err
	}
	a.setStatus(ctx, MuxReady, "")
	wts, _ := a.worktrees(ctx, t)
	a.emit(ctx, t, EventTaskReady, SourceCLI, map[string]any{"worktrees": wts})
	a.recordStatus(ctx, t, StateRunning, "")
	return a.agentCommand(t, true), nil
}

func (a *App) fill(ctx context.Context, t Task, repos []string) (err error) {
	var created []createdBranch
	defer func() {
		if err != nil {
			a.rollback(context.WithoutCancel(ctx), t, created)
		}
	}()
	if err := a.fresh(ctx, t.Base); err != nil {
		a.warnf("fresh failed for %s, continuing", t.Base)
	}
	for _, r := range repos {
		a.setStatus(ctx, MuxWorking, "creating worktree "+r)
		if err := a.addRepo(ctx, t, r, &created); err != nil {
			return err
		}
	}
	return a.writeContext(ctx, t)
}

func (a *App) rollback(ctx context.Context, t Task, created []createdBranch) {
	a.warnf("rolling back %s", t.Dir)
	wts, err := a.worktrees(ctx, t)
	if err != nil {
		a.warnf("%v", err)
	}
	for _, r := range wts {
		src, err := a.Git.Open(filepath.Join(t.Base, r))
		if err == nil {
			err = a.discardWorktree(ctx, src, filepath.Join(t.Dir, r), true)
		}
		if err != nil {
			a.warnf("%v", err)
		}
	}
	if err := a.Trash.Empty(); err != nil {
		a.warnf("%v", err)
	}
	for _, c := range created {
		if err := c.repo.DeleteBranch(ctx, c.branch); err != nil {
			a.warnf("%v", err)
		}
	}
	if wts, err := a.worktrees(ctx, t); err == nil && len(wts) == 0 {
		if err := a.Tasks.Remove(ctx, t); err != nil {
			a.warnf("%v", err)
		} else {
			a.emit(ctx, t, EventTaskRemoved, SourceCLI, map[string]any{"cause": "rollback"})
		}
	}
}

func (a *App) Add(ctx context.Context, topic string, repos []string) error {
	t, err := a.resolveTask(ctx, topic)
	if err != nil {
		return err
	}
	if err := a.checkRepos(t.Base, repos); err != nil {
		return err
	}
	for _, r := range repos {
		if err := a.addRepo(ctx, t, r, nil); err != nil {
			return err
		}
		a.emit(ctx, t, EventRepoAdded, SourceCLI, map[string]any{"repo": r})
	}
	return a.writeContext(ctx, t)
}

type OpenOptions struct {
	Topic  string
	Prompt string
	Detach bool
}

func (a *App) Open(ctx context.Context, o OpenOptions) error {
	t, err := a.resolveTask(ctx, o.Topic)
	if err != nil {
		return err
	}
	if o.Prompt == "" {
		if o.Detach {
			return a.ensureSession(ctx, t, a.agentCommand(t, false))
		}
		return a.open(ctx, t)
	}
	live, err := a.Mux.HasSession(ctx, t.Session)
	if err != nil {
		return err
	}
	if live {
		return fmt.Errorf("session %s is already running; close it before passing a prompt", t.Session)
	}
	t.Prompt = o.Prompt
	if err := a.Tasks.SetPrompt(ctx, t, t.Prompt); err != nil {
		return err
	}
	if err := a.writeContext(ctx, t); err != nil {
		return err
	}
	if err := a.ensureSession(ctx, t, a.agentCommand(t, true)); err != nil {
		return err
	}
	a.recordStatus(ctx, t, StateRunning, "")
	if o.Detach {
		return nil
	}
	return a.Mux.Attach(ctx, t.Session)
}
