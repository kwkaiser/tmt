package taskfiles

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	skillsDir = ".claude/skills"
	skillFile = "SKILL.md"
)

type skillLink struct {
	repo   string
	target string
}

func writeSkills(dir string, warn io.Writer) error {
	want, err := repoSkills(dir, warn)
	if err != nil {
		return err
	}
	out := filepath.Join(dir, skillsDir)
	existing, err := os.ReadDir(out)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range existing {
		path := filepath.Join(out, e.Name())
		target, ok := ownedLink(path)
		if !ok {
			continue
		}
		if l, keep := want[e.Name()]; keep && l.target == target {
			continue
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	if len(want) == 0 {
		if err := os.Remove(out); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for name, l := range want {
		path := filepath.Join(out, name)
		if target, err := os.Readlink(path); err == nil && target == l.target {
			continue
		}
		if _, err := os.Lstat(path); err == nil {
			fmt.Fprintf(warn, "tmt: not linking skill %s from %s: %s already exists\n", name, l.repo, path)
			continue
		}
		if err := os.Symlink(l.target, path); err != nil {
			return err
		}
	}
	return nil
}

func repoSkills(dir string, warn io.Writer) (map[string]skillLink, error) {
	repos, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	want := map[string]skillLink{}
	for _, r := range repos {
		if strings.HasPrefix(r.Name(), ".") {
			continue
		}
		skills, err := os.ReadDir(filepath.Join(dir, r.Name(), skillsDir))
		if err != nil {
			continue
		}
		for _, s := range skills {
			if strings.HasPrefix(s.Name(), ".") {
				continue
			}
			info, err := os.Stat(filepath.Join(dir, r.Name(), skillsDir, s.Name(), skillFile))
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if prev, dup := want[s.Name()]; dup {
				fmt.Fprintf(warn, "tmt: skill %s from %s shadowed by %s\n", s.Name(), r.Name(), prev.repo)
				continue
			}
			want[s.Name()] = skillLink{repo: r.Name(), target: linkTarget(r.Name(), s.Name())}
		}
	}
	return want, nil
}

func linkTarget(repo, skill string) string {
	return filepath.Join("..", "..", repo, skillsDir, skill)
}

func ownedLink(path string) (string, bool) {
	target, err := os.Readlink(path)
	if err != nil {
		return "", false
	}
	parts := strings.Split(filepath.ToSlash(target), "/")
	if len(parts) != 6 || parts[0] != ".." || parts[1] != ".." || parts[3] != ".claude" || parts[4] != "skills" {
		return "", false
	}
	if linkTarget(parts[2], parts[5]) != target {
		return "", false
	}
	return target, true
}
