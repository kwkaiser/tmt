package tmt

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

func (a *App) previewArgs(args ...string) []string {
	return append([]string{a.Config.Self, "__preview"}, args...)
}

func (a *App) header(pairs ...string) string {
	parts := make([]string, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, paint(a.Config.Theme.Accent, pairs[i])+" "+pairs[i+1])
	}
	return ":: " + strings.Join(parts, "  ")
}

func (a *App) Switch(ctx context.Context) error {
	return a.browse(ctx, false)
}

func (a *App) Pick(ctx context.Context) error {
	return a.browse(ctx, true)
}

func (a *App) browse(ctx context.Context, repos bool) error {
	if !a.muxEnabled() {
		return ErrMuxDisabled
	}
	cur, err := a.currentTask(ctx)
	inTask := err == nil
	if err != nil && !errors.Is(err, ErrTaskNotFound) {
		return err
	}
	repos = repos && inTask
	for {
		var toggle bool
		if repos {
			toggle, err = a.pickRepo(ctx, cur)
		} else {
			toggle, err = a.pickTask(ctx, cur, inTask)
		}
		if err != nil || !toggle {
			return err
		}
		repos = !repos
	}
}

func (a *App) pickTask(ctx context.Context, cur Task, inTask bool) (bool, error) {
	tasks, err := a.Tasks.List(ctx)
	if err != nil {
		return false, err
	}
	if len(tasks) == 0 {
		return false, fmt.Errorf("no tasks under %s; run tmt create", a.Config.Root)
	}
	w, bw := 0, 0
	for _, t := range tasks {
		w = max(w, len(t.Topic))
		bw = max(bw, len(filepath.Base(t.Base)))
	}

	live, err := a.liveSessions(ctx)
	if err != nil {
		return false, err
	}

	th := a.Config.Theme
	byDir := make(map[string]Task, len(tasks))
	items := make([]PickItem, 0, len(tasks))
	for _, t := range tasks {
		state := paint(th.Main, "closed")
		if live[t.Session] {
			state = paint(th.Worktree, "running")
		}
		byDir[t.Dir] = t
		items = append(items, PickItem{
			Key: t.Dir,
			Display: fmt.Sprintf("%s %-*s  %s  %s", paint(th.Root, iconRoot), w, t.Topic,
				paint(th.Dim, fmt.Sprintf("%-*s", bw, filepath.Base(t.Base))), state),
		})
	}

	keys := []string{"<enter>", "open task", "<tab>", "select", "<ctrl-x>", "done"}
	expect := []string{"ctrl-x"}
	if inTask {
		keys = append(keys, "<ctrl-t>", "repos")
		expect = append(expect, "ctrl-t")
	}
	picked, ok, err := a.Picker.Pick(ctx, Pick{
		Label:   "Tasks",
		Header:  a.header(keys...),
		Preview: a.previewArgs("task", PickKey, ""),
		Items:   items,
		Multi:   true,
		Expect:  expect,
	})
	if err != nil || !ok {
		return false, err
	}
	if picked.Key == "ctrl-t" {
		return true, nil
	}
	if len(picked.Items) == 0 {
		return false, nil
	}
	if picked.Key == "ctrl-x" {
		selected := make([]Task, len(picked.Items))
		for i, it := range picked.Items {
			selected[i] = byDir[it.Key]
		}
		return false, a.doneTasks(ctx, selected, cur, inTask)
	}
	return false, a.open(ctx, byDir[picked.Items[0].Key])
}

func (a *App) doneTasks(ctx context.Context, tasks []Task, cur Task, inTask bool) error {
	var last *Task
	var errs []error
	for _, t := range tasks {
		if inTask && t.Dir == cur.Dir {
			last = &t
			continue
		}
		errs = append(errs, a.removeTask(ctx, t, removeOptions{promptForce: true}))
	}
	if last != nil {
		errs = append(errs, a.removeTask(ctx, *last, removeOptions{promptForce: true}))
	}
	return errors.Join(errs...)
}

func (a *App) pickRepo(ctx context.Context, t Task) (bool, error) {
	entries, err := a.Tasks.Entries(ctx, t)
	if err != nil {
		return false, err
	}
	w := len(rootWindow)
	for _, e := range entries {
		w = max(w, len(e.Name))
	}

	branches := make([]string, len(entries))
	errs := make([]error, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		if e.Kind != EntryWorktree || a.orphaned(t, e.Name) {
			continue
		}
		wg.Go(func() {
			repo, err := a.Git.Open(filepath.Join(t.Dir, e.Name))
			if err != nil {
				errs[i] = err
				return
			}
			branches[i], errs[i] = repo.Branch(ctx)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return false, err
	}

	th := a.Config.Theme
	items := []PickItem{{
		Key:     rootWindow,
		Display: fmt.Sprintf("%s %-*s  %s", paint(th.Root, iconRoot), w, rootWindow, paint(th.Dim, "task root")),
	}}
	for i, e := range entries {
		switch e.Kind {
		case EntryLink:
			items = append(items, PickItem{
				Key:     e.Name,
				Display: fmt.Sprintf("%s %-*s  %s", paint(th.Main, iconMain), w, e.Name, paint(th.Dim, "main checkout")),
			})
		case EntryWorktree:
			label := paint(th.Worktree, branches[i])
			if a.orphaned(t, e.Name) {
				label = paint(th.Dim, "orphaned")
			}
			items = append(items, PickItem{
				Key:     e.Name,
				Display: fmt.Sprintf("%s %-*s  %s", paint(th.Worktree, iconWorktree), w, e.Name, label),
			})
		}
	}

	picked, ok, err := a.Picker.Pick(ctx, Pick{
		Label:   t.Topic,
		Header:  a.header("<enter>", "jump", "<ctrl-w>", "make worktree", "<ctrl-t>", "tasks"),
		Preview: a.previewArgs("entry", t.Dir, PickKey),
		Items:   items,
		Expect:  []string{"ctrl-w", "ctrl-t"},
	})
	if err != nil || !ok {
		return false, err
	}
	if picked.Key == "ctrl-t" {
		return true, nil
	}
	if len(picked.Items) == 0 {
		return false, nil
	}
	name := picked.Items[0].Key

	if picked.Key == "ctrl-w" && name != rootWindow {
		live, err := a.Mux.HasSession(ctx, t.Session)
		if err != nil {
			return false, err
		}
		if live {
			return false, a.addInBackground(ctx, t, name)
		}
		if err := a.addRepo(ctx, t, name, nil, ""); err != nil {
			return false, err
		}
		if err := a.writeContext(ctx, t); err != nil {
			return false, err
		}
	}

	dir := t.Dir
	if name != rootWindow {
		dir = filepath.Join(t.Dir, name)
	}
	return false, a.Window(ctx, WindowOptions{Session: t.Session, Name: name, Dir: dir})
}

func (a *App) addInBackground(ctx context.Context, t Task, name string) error {
	id, found, err := a.Mux.FindWindow(ctx, t.Session, name)
	if err != nil {
		return err
	}
	if !found {
		if id, err = a.Mux.NewWindow(ctx, t.Session, Window{Name: name, Dir: t.Dir}); err != nil {
			return err
		}
	}
	pane, _, err := a.commandPane(ctx, id, found, t.Dir)
	if err != nil {
		return err
	}
	add := shellCommand([]string{a.Config.Self, "add", "-t", t.Topic, name})
	command := exportPrefix(a.forwardedEnv()) + add + " && cd " + shellWord(filepath.Join(t.Dir, name))
	if err := a.Mux.RunInPane(ctx, pane, command); err != nil {
		return err
	}
	a.logf("adding %s in the background", name)
	return nil
}

func (a *App) Preview(ctx context.Context, kind, dir, name string) error {
	th := a.Config.Theme
	switch kind {
	case "task":
		t, err := a.Tasks.Containing(ctx, dir)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "%s  %s\n\n", paint(th.Accent, t.Topic), paint(th.Dim, t.Base))
		wts, err := a.worktrees(ctx, t)
		if err != nil {
			return err
		}
		statuses := make([]string, len(wts))
		errs := make([]error, len(wts))
		var wg sync.WaitGroup
		for i, r := range wts {
			if a.orphaned(t, r) {
				continue
			}
			wg.Go(func() {
				repo, err := a.Git.Open(filepath.Join(t.Dir, r))
				if err != nil {
					errs[i] = err
					return
				}
				statuses[i], errs[i] = repo.RenderStatus(ctx)
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			return err
		}
		for i, r := range wts {
			if a.orphaned(t, r) {
				fmt.Fprintf(a.Out, "%s %s\n  %s\n\n", paint(th.Worktree, iconWorktree), r, paint(th.Dim, "orphaned from source repo"))
				continue
			}
			fmt.Fprintf(a.Out, "%s %s\n", paint(th.Worktree, iconWorktree), r)
			for line := range strings.SplitSeq(strings.TrimRight(statuses[i], "\n"), "\n") {
				fmt.Fprintf(a.Out, "  %s\n", line)
			}
			fmt.Fprintln(a.Out)
		}
		return nil
	case "entry":
		if name != rootWindow {
			return a.Preview(ctx, "repo", dir, name)
		}
		t, err := a.Tasks.Containing(ctx, dir)
		if err != nil {
			return err
		}
		text, err := a.Agent.ReadContext(ctx, t)
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(a.Out, text)
		return err
	case "repo":
		repo, err := a.Git.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		status, err := repo.RenderStatus(ctx)
		if err != nil {
			return err
		}
		log, err := repo.RenderLog(ctx, 40)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(a.Out, "%s\n%s", status, log)
		return err
	default:
		return fmt.Errorf("unknown preview %q", kind)
	}
}
