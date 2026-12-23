package tmt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type ForkOptions struct {
	Dir   string
	Topic string
}

func (a *App) Fork(ctx context.Context, o ForkOptions) (Task, error) {
	dir := o.Dir
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return Task{}, err
		}
	}
	parent, err := a.Tasks.Containing(ctx, dir)
	var base, start, suffix string
	var repos []string
	switch {
	case err == nil:
		repos, err = a.worktrees(ctx, parent)
		if err != nil {
			return Task{}, err
		}
		if len(repos) == 0 {
			return Task{}, fmt.Errorf("task %s has no worktrees", parent.Topic)
		}
		base = parent.Base
		start = parent.Branch
		baseName := filepath.Base(base)
		suffix = strings.TrimPrefix(parent.Topic, baseName+"-")
		if suffix == parent.Topic {
			suffix = parent.Topic
		}
	case errors.Is(err, ErrTaskNotFound):
		repo, ok, err := a.Git.Find(ctx, dir)
		if err != nil {
			return Task{}, err
		}
		if !ok {
			return Task{}, fmt.Errorf("%s is not inside a task or git repo", dir)
		}
		base = filepath.Dir(repo.Path())
		name := filepath.Base(repo.Path())
		repos = []string{name}
		suffix = name
		if branch, err := repo.Branch(ctx); err == nil {
			start = branch
		}
	default:
		return Task{}, err
	}
	baseName := filepath.Base(base)
	branch := ""
	topic := o.Topic
	root, iter, matched := splitBranch(start, a.Config.BranchPrefix)
	for n := iter + 1; ; n++ {
		candidate := suffix
		candidateBranch := ""
		if topic != "" {
			candidate = topic
			candidateBranch = branch
		} else if matched {
			candidate = fmt.Sprintf("%s-%d", root, n)
			candidateBranch = fmt.Sprintf("%s%s-%d", a.Config.BranchPrefix, root, n)
		} else if n > iter+1 {
			candidate = fmt.Sprintf("%s-fork-%d", suffix, n-iter)
		} else {
			candidate = suffix + "-fork"
		}
		if _, err := os.Lstat(filepath.Join(a.Config.Root, baseName, baseName+"-"+candidate)); err == nil {
			if topic != "" {
				return Task{}, fmt.Errorf("%s already exists", filepath.Join(a.Config.Root, baseName, baseName+"-"+candidate))
			}
			continue
		}
		topic = candidate
		branch = candidateBranch
		break
	}
	return a.create(ctx, NewOptions{
		Base:     base,
		Topic:    topic,
		Branch:   branch,
		Repos:    repos,
		Headless: true,
		Start:    start,
	})
}

func splitBranch(branch, prefix string) (string, int, bool) {
	if !strings.HasPrefix(branch, prefix) {
		return "", 0, false
	}
	rel := strings.TrimPrefix(branch, prefix)
	m := regexp.MustCompile(`^(.*)-(\d+)$`).FindStringSubmatch(rel)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return m[1], n, true
}
