package tmt

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/flock"
)

const (
	reconcileEvery   = 5 * time.Second
	reconcilePREvery = time.Minute
	reconcilerLock   = "reconciler.lock"
	reconcilerState  = "reconciler.json"
)

type reconcileState struct {
	Seq   uint64                   `json:"seq"`
	PRAt  time.Time                `json:"pr_at"`
	Tasks map[string]reconcileTask `json:"tasks"`
}

type reconcileTask struct {
	Dir     string                   `json:"dir"`
	Parent  string                   `json:"parent,omitempty"`
	Session bool                     `json:"session"`
	Repos   map[string]reconcileRepo `json:"repos"`
}

type reconcileRepo struct {
	Branch string  `json:"branch"`
	Remote string  `json:"remote,omitempty"`
	PR     PRState `json:"pr,omitempty"`
}

func (a *App) stateDir() string {
	return filepath.Join(a.Config.Root, ".tmt")
}

func (a *App) startReconciler(ctx context.Context) func() {
	if a.Events == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.lead(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func (a *App) lead(ctx context.Context) {
	t := time.NewTicker(reconcileEvery)
	defer t.Stop()
	var lock *flock.Lock
	defer func() {
		if lock != nil {
			lock.Release()
		}
	}()
	for {
		if lock == nil {
			if l, ok, err := flock.TryAcquire(filepath.Join(a.stateDir(), reconcilerLock)); err == nil && ok {
				lock = l
			}
		}
		if lock != nil {
			_ = a.ReconcileOnce(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *App) loadReconcileState() (reconcileState, bool) {
	var st reconcileState
	data, err := os.ReadFile(filepath.Join(a.stateDir(), reconcilerState))
	if err != nil || json.Unmarshal(data, &st) != nil {
		return reconcileState{}, false
	}
	return st, st.Tasks != nil
}

func (a *App) saveReconcileState(st reconcileState) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.stateDir(), 0o755); err != nil {
		return err
	}
	path := filepath.Join(a.stateDir(), reconcilerState)
	tmp, err := os.CreateTemp(a.stateDir(), reconcilerState+".*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

type seenEvents map[string]map[EventType]bool

func (s seenEvents) has(topic string, typ EventType) bool {
	return s[topic][typ]
}

func (a *App) eventsSince(ctx context.Context, since uint64) (seenEvents, uint64, error) {
	seen := seenEvents{}
	last, err := a.Events.Read(ctx, since, func(e Event) error {
		if seen[e.Topic] == nil {
			seen[e.Topic] = map[EventType]bool{}
		}
		seen[e.Topic][e.Type] = true
		return nil
	})
	return seen, last, err
}

func (a *App) ReconcileOnce(ctx context.Context) error {
	if a.Events == nil {
		return ErrEventsOff
	}
	prev, havePrev := a.loadReconcileState()
	next, err := a.snapshot(ctx, prev)
	if err != nil {
		return err
	}
	if havePrev {
		seen, _, err := a.eventsSince(ctx, prev.Seq)
		if err != nil {
			return err
		}
		a.diff(ctx, prev, next, seen)
	}
	if next.Seq, err = a.Events.Last(ctx); err != nil {
		return err
	}
	return a.saveReconcileState(next)
}

func (a *App) snapshot(ctx context.Context, prev reconcileState) (reconcileState, error) {
	tasks, err := a.Tasks.List(ctx)
	if err != nil {
		return reconcileState{}, err
	}
	live, err := a.liveSessions(ctx)
	if err != nil {
		return reconcileState{}, err
	}
	next := reconcileState{PRAt: prev.PRAt, Tasks: map[string]reconcileTask{}}
	fetchPRs := a.now().Sub(prev.PRAt) >= reconcilePREvery
	var refs []branchRef
	for _, t := range tasks {
		rt := reconcileTask{Dir: t.Dir, Parent: t.Parent, Session: live[t.Session], Repos: map[string]reconcileRepo{}}
		wts, err := a.worktrees(ctx, t)
		if err != nil {
			continue
		}
		for _, name := range wts {
			if a.orphaned(t, name) {
				continue
			}
			repo, err := a.Git.Open(filepath.Join(t.Dir, name))
			if err != nil {
				continue
			}
			branch, err := repo.Branch(ctx)
			if err != nil || branch == "" {
				continue
			}
			rr := reconcileRepo{Branch: branch, PR: prev.Tasks[t.Topic].Repos[name].PR}
			if sha, ok, err := repo.RevParse(ctx, "origin/"+branch); err == nil && ok {
				rr.Remote = sha
				if fetchPRs {
					refs = append(refs, branchRef{Src: filepath.Join(t.Base, name), Branch: branch})
				}
			}
			rt.Repos[name] = rr
		}
		next.Tasks[t.Topic] = rt
	}
	if fetchPRs {
		next.PRAt = a.now()
		if len(refs) > 0 {
			prs := a.newPRCache()
			prs.prefetch(ctx, refs)
			for _, t := range tasks {
				rt := next.Tasks[t.Topic]
				for name, rr := range rt.Repos {
					if rr.Remote != "" {
						rr.PR = prs.state(ctx, filepath.Join(t.Base, name), rr.Branch)
						rt.Repos[name] = rr
					}
				}
			}
		}
	}
	return next, nil
}

func (a *App) diff(ctx context.Context, prev, next reconcileState, seen seenEvents) {
	for topic, old := range prev.Tasks {
		cur, ok := next.Tasks[topic]
		t := Task{Topic: topic, Dir: old.Dir, Parent: old.Parent}
		if !ok {
			if !seen.has(topic, EventTaskRemoved) {
				a.emit(ctx, t, EventTaskRemoved, SourceReconciler, map[string]any{"cause": "vanished"})
			}
			continue
		}
		switch {
		case old.Session && !cur.Session && !seen.has(topic, EventSessionClosed):
			a.emit(ctx, t, EventSessionClosed, SourceReconciler, map[string]any{"cause": "vanished"})
		case !old.Session && cur.Session && !seen.has(topic, EventSessionOpened):
			a.emit(ctx, t, EventSessionOpened, SourceReconciler, map[string]any{"cause": "external"})
		}
		for name, r := range cur.Repos {
			o, ok := old.Repos[name]
			if !ok || o.Branch != r.Branch {
				continue
			}
			if r.Remote != "" && r.Remote != o.Remote {
				data := map[string]any{"repo": name, "branch": r.Branch, "sha": r.Remote}
				if o.Remote != "" {
					if n, err := a.countCommits(ctx, Task{Dir: cur.Dir}, name, o.Remote, r.Remote); err == nil {
						data["commits"] = n
					}
				} else {
					data["first"] = true
				}
				a.emit(ctx, t, EventCommitsPushed, SourceReconciler, data)
			}
			if o.PR != "" && r.PR != "" && o.PR != r.PR {
				a.emit(ctx, t, EventPRChanged, SourceReconciler, map[string]any{"repo": name, "branch": r.Branch, "state": r.PR, "prev": o.PR})
			}
		}
	}
	for topic, cur := range next.Tasks {
		if _, ok := prev.Tasks[topic]; !ok && cur.Session && !seen.has(topic, EventSessionOpened) && !seen.has(topic, EventTaskCreated) {
			a.emit(ctx, Task{Topic: topic, Dir: cur.Dir, Parent: cur.Parent}, EventSessionOpened, SourceReconciler, map[string]any{"cause": "external"})
		}
	}
}

func (a *App) countCommits(ctx context.Context, t Task, name, from, to string) (int, error) {
	repo, err := a.Git.Open(filepath.Join(t.Dir, name))
	if err != nil {
		return 0, err
	}
	return repo.CountCommits(ctx, from, to)
}
