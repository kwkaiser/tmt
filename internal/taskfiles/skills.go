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
	skillsDir       = ".agents/skills"
	claudeSkillsDir = ".claude/skills"
	skillFile       = "SKILL.md"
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
	for _, outDir := range []string{skillsDir, claudeSkillsDir} {
		if err := pruneSkills(filepath.Join(dir, outDir), want); err != nil {
			return err
		}
	}
	for name, link := range want {
		for _, outDir := range []string{skillsDir, claudeSkillsDir} {
			path := filepath.Join(dir, outDir, name)
			if target, err := os.Readlink(path); err == nil && target == link.target {
				continue
			}
			if _, err := os.Lstat(path); err == nil {
				fmt.Fprintf(warn, "tmt: not linking skill %s from %s: %s already exists\n", name, link.repo, path)
				delete(want, name)
				break
			}
		}
	}
	for _, outDir := range []string{skillsDir, claudeSkillsDir} {
		out := filepath.Join(dir, outDir)
		if len(want) == 0 {
			if err := os.Remove(out); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
				return err
			}
			continue
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
		for name, link := range want {
			path := filepath.Join(out, name)
			if target, err := os.Readlink(path); err == nil && target == link.target {
				continue
			}
			if _, err := os.Lstat(path); err == nil {
				continue
			}
			if err := os.Symlink(link.target, path); err != nil {
				return err
			}
		}
	}
	return nil
}

func pruneSkills(out string, want map[string]skillLink) error {
	existing, err := os.ReadDir(out)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range existing {
		path := filepath.Join(out, e.Name())
		target, ok := ownedLink(path)
		if !ok {
			continue
		}
		if link, keep := want[e.Name()]; keep && link.target == target {
			continue
		}
		if err := os.Remove(path); err != nil {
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
		source := skillsDir
		if _, err := os.Stat(filepath.Join(dir, r.Name(), source)); err != nil {
			source = claudeSkillsDir
		}
		skills, err := os.ReadDir(filepath.Join(dir, r.Name(), source))
		if err != nil {
			continue
		}
		for _, s := range skills {
			if strings.HasPrefix(s.Name(), ".") {
				continue
			}
			info, err := os.Stat(filepath.Join(dir, r.Name(), source, s.Name(), skillFile))
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if prev, dup := want[s.Name()]; dup {
				fmt.Fprintf(warn, "tmt: skill %s from %s shadowed by %s\n", s.Name(), r.Name(), prev.repo)
				continue
			}
			want[s.Name()] = skillLink{repo: r.Name(), target: linkTarget(r.Name(), source, s.Name())}
		}
	}
	return want, nil
}

func linkTarget(repo, source, skill string) string {
	return filepath.Join("..", "..", repo, filepath.FromSlash(source), skill)
}

func ownedLink(path string) (string, bool) {
	target, err := os.Readlink(path)
	if err != nil {
		return "", false
	}
	parts := strings.Split(filepath.ToSlash(target), "/")
	if len(parts) != 6 || parts[0] != ".." || parts[1] != ".." {
		return "", false
	}
	source := parts[3] + "/" + parts[4]
	if source != skillsDir && source != claudeSkillsDir {
		return "", false
	}
	if parts[5] == "" || linkTarget(parts[2], source, parts[5]) != target {
		return "", false
	}
	return target, true
}
