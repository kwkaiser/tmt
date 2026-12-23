package tmt

import (
	"context"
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
	if err != nil {
		return Task{}, err
	}
	repos, err := a.worktrees(ctx, parent)
	if err != nil {
		return Task{}, err
	}
	if len(repos) == 0 {
		return Task{}, fmt.Errorf("task %s has no worktrees", parent.Topic)
	}
	baseName := filepath.Base(parent.Base)
	suffix := strings.TrimPrefix(parent.Topic, baseName+"-")
	if suffix == parent.Topic {
		suffix = parent.Topic
	}
	branch := ""
	topic := o.Topic
	root, iter, matched := splitBranch(parent.Branch, a.Config.BranchPrefix)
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
		Base:     parent.Base,
		Topic:    topic,
		Branch:   branch,
		Repos:    repos,
		Headless: true,
		Start:    parent.Branch,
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
