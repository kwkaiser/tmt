package tmt

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
)

type LsOptions struct {
	JSON bool
}

type repoState struct {
	Branch   string
	Dirty    int
	Own      int
	Unpushed int
	Orphaned bool
}

func (s repoState) safe() bool {
	return !s.Orphaned && s.Dirty == 0 && s.Unpushed == 0
}

func (a *App) orphaned(t Task, name string) bool {
	return !a.Git.IsRepo(filepath.Join(t.Base, name)) || !a.Git.IsRepo(filepath.Join(t.Dir, name))
}

func (a *App) repoStatus(ctx context.Context, t Task, name string) (repoState, error) {
	if a.orphaned(t, name) {
		return repoState{Orphaned: true}, nil
	}
	wt, err := a.Git.Open(filepath.Join(t.Dir, name))
	if err != nil {
		return repoState{}, err
	}
	src, err := a.Git.Open(filepath.Join(t.Base, name))
	if err != nil {
		return repoState{}, err
	}
	st, err := wt.Status(ctx, true)
	if err != nil {
		return repoState{}, err
	}
	start, err := src.DefaultRef(ctx)
	if err != nil {
		return repoState{}, err
	}
	own, err := wt.CountCommits(ctx, start, "HEAD")
	if err != nil {
		return repoState{}, err
	}
	unpushed := own
	remote, err := wt.HasRemoteBranch(ctx, st.Branch)
	if err != nil {
		return repoState{}, err
	}
	if remote {
		if unpushed, err = wt.CountCommits(ctx, "origin/"+st.Branch, "HEAD"); err != nil {
			return repoState{}, err
		}
	}
	return repoState{Branch: st.Branch, Dirty: st.Dirty, Own: own, Unpushed: unpushed}, nil
}

type lsRepo struct {
	Name  string
	State repoState
	err   error
}

type lsTask struct {
	Task  Task
	Repos []*lsRepo
}

func (a *App) Ls(ctx context.Context, o LsOptions) error {
	tasks, err := a.listTasks(ctx)
	if err != nil {
		return err
	}
	if o.JSON {
		return a.lsJSON(tasks)
	}
	return a.lsTable(tasks)
}

func (a *App) listTasks(ctx context.Context) ([]*lsTask, error) {
	tasks, err := a.Tasks.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*lsTask, len(tasks))
	for i, t := range tasks {
		wts, err := a.worktrees(ctx, t)
		if err != nil {
			return nil, err
		}
		lt := &lsTask{Task: t}
		for _, r := range wts {
			lt.Repos = append(lt.Repos, &lsRepo{Name: r})
		}
		out[i] = lt
	}

	var wg sync.WaitGroup
	for _, lt := range out {
		for _, r := range lt.Repos {
			wg.Go(func() {
				r.State, r.err = a.repoStatus(ctx, lt.Task, r.Name)
			})
		}
	}
	wg.Wait()
	for _, lt := range out {
		for _, r := range lt.Repos {
			if r.err != nil {
				return nil, r.err
			}
		}
	}
	return out, nil
}

func (a *App) lsTable(tasks []*lsTask) error {
	header := []string{"TASK", "BASE", "REPO", "BRANCH", "DIRTY", "COMMITS", "UNPUSHED"}
	table := [][]string{header}
	for _, lt := range tasks {
		lead := []string{lt.Task.Topic, filepath.Base(lt.Task.Base)}
		if len(lt.Repos) == 0 {
			table = append(table, slices.Concat(lead, []string{"-", "-", "-", "-", "-"}))
		}
		for i, r := range lt.Repos {
			cells := []string{"", ""}
			if i == 0 {
				cells = lead
			}
			if r.State.Orphaned {
				cells = append(cells, r.Name, "(orphaned)", "-", "-", "-")
			} else {
				s := r.State
				cells = append(cells, r.Name, s.Branch, strconv.Itoa(s.Dirty), strconv.Itoa(s.Own), strconv.Itoa(s.Unpushed))
			}
			table = append(table, cells)
		}
	}
	return a.table(table)
}

type jsonTask struct {
	Topic  string     `json:"topic"`
	Base   string     `json:"base"`
	Dir    string     `json:"dir"`
	Branch string     `json:"branch"`
	Repos  []jsonRepo `json:"repos"`
}

type jsonRepo struct {
	Name     string `json:"name"`
	Branch   string `json:"branch,omitempty"`
	Dirty    int    `json:"dirty"`
	Commits  int    `json:"commits"`
	Unpushed int    `json:"unpushed"`
	Orphaned bool   `json:"orphaned"`
}

func (a *App) lsJSON(tasks []*lsTask) error {
	out := make([]jsonTask, len(tasks))
	for i, lt := range tasks {
		jt := jsonTask{
			Topic:  lt.Task.Topic,
			Base:   lt.Task.Base,
			Dir:    lt.Task.Dir,
			Branch: lt.Task.Branch,
			Repos:  make([]jsonRepo, len(lt.Repos)),
		}
		for j, r := range lt.Repos {
			jr := jsonRepo{Name: r.Name, Orphaned: r.State.Orphaned}
			if !r.State.Orphaned {
				jr.Branch = r.State.Branch
				jr.Dirty = r.State.Dirty
				jr.Commits = r.State.Own
				jr.Unpushed = r.State.Unpushed
			}
			jt.Repos[j] = jr
		}
		out[i] = jt
	}
	enc := json.NewEncoder(a.Out)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}
