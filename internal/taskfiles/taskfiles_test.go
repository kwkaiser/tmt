package taskfiles_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/taskfiles"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func newAgent(warn *strings.Builder) *taskfiles.Agent {
	return &taskfiles.Agent{Cmd: "ccp", Warn: warn}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCommand(t *testing.T) {
	dir := t.TempDir()
	a := newAgent(nil)
	if got := a.Command(dir, ""); got != "ccp" {
		t.Fatalf("Command = %q; want ccp", got)
	}
	if got, want := a.Command(dir, "/t/it's/.tmt-prompt"), `ccp "$(cat '/t/it'\''s/.tmt-prompt')"`; got != want {
		t.Fatalf("Command = %q; want %q", got, want)
	}
	writeFile(t, filepath.Join(dir, ".env.mcp"), "A=1\n")
	if got := a.Command(dir, ""); got != "ccp" {
		t.Fatalf("Command with .env.mcp = %q; want ccp", got)
	}
}

func TestCommandPromptRunsInShell(t *testing.T) {
	dir := t.TempDir()
	prompt := "fix the \"login\" bug\nthen run $HOME `tests` 'now'"
	path := filepath.Join(dir, ".tmt-prompt")
	writeFile(t, path, prompt)
	out, err := exec.Command("sh", "-c", taskfiles.Command("printf %s", path)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != prompt {
		t.Fatalf("agent got %q; want %q", out, prompt)
	}
}

func TestWriteContext(t *testing.T) {
	dir := t.TempDir()
	task := tmt.Task{Dir: dir, Topic: "foo", Base: "/src", Branch: "u/me/foo-1"}
	if err := newAgent(nil).WriteContext(context.Background(), task, []string{"api", "web"}); err != nil {
		t.Fatal(err)
	}
	want := "# Task: foo\n" +
		"\n" +
		"This directory mirrors /src.\n" +
		"These repos are git worktrees on branch `u/me/foo-1` and are the only ones you may modify:\n" +
		"\n" +
		"- api\n" +
		"- web\n" +
		"\n" +
		"Every other directory is a symlink to the shared main checkout and is read-only.\n" +
		"To modify one, first run `tmt add -t foo <repo>`, which converts it into a worktree for this task.\n"
	if got := read(t, filepath.Join(dir, "AGENTS.md")); got != want {
		t.Fatalf("AGENTS.md =\n%s\nwant\n%s", got, want)
	}
	if got, err := os.Readlink(filepath.Join(dir, "CLAUDE.md")); err != nil || got != "AGENTS.md" {
		t.Fatalf("CLAUDE.md -> %q, %v; want symlink to AGENTS.md", got, err)
	}
}

func TestWriteContextRecordsPrompt(t *testing.T) {
	dir := t.TempDir()
	task := tmt.Task{Dir: dir, Topic: "foo", Base: "/src", Branch: "b", Prompt: "  fix the login bug\nand add tests\n"}
	if err := newAgent(nil).WriteContext(context.Background(), task, []string{"api"}); err != nil {
		t.Fatal(err)
	}
	got := read(t, filepath.Join(dir, "AGENTS.md"))
	if want := "this task.\n\n## Initial prompt\n\nfix the login bug\nand add tests\n"; !strings.HasSuffix(got, want) {
		t.Fatalf("AGENTS.md =\n%s\nwant suffix\n%s", got, want)
	}
}

func TestWriteContextMergesMCP(t *testing.T) {
	dir := t.TempDir()
	shared := t.TempDir()
	writeFile(t, filepath.Join(dir, "a", ".mcp.json"), `{"mcpServers":{"x":{"command":"a-x"},"y":{"command":"a-y"}}}`)
	writeFile(t, filepath.Join(dir, "b", ".mcp.json"), `{"other":true}`)
	writeFile(t, filepath.Join(shared, "c", ".mcp.json"), `{"mcpServers":{"y":{"command":"c-y"},"z":{"command":"c-z","port":12345678901234567890}}}`)
	if err := os.Symlink(filepath.Join(shared, "c"), filepath.Join(dir, "c")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, ".hidden", ".mcp.json"), `{"mcpServers":{"x":{"command":"hidden"}}}`)
	if err := os.MkdirAll(filepath.Join(dir, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	task := tmt.Task{Dir: dir, Topic: "foo"}
	if err := newAgent(nil).WriteContext(context.Background(), task, nil); err != nil {
		t.Fatal(err)
	}
	want := `{
  "mcpServers": {
    "x": {
      "command": "a-x"
    },
    "y": {
      "command": "c-y"
    },
    "z": {
      "command": "c-z",
      "port": 12345678901234567890
    }
  }
}
`
	if got := read(t, filepath.Join(dir, ".mcp.json")); got != want {
		t.Fatalf(".mcp.json =\n%s\nwant\n%s", got, want)
	}
}

func TestWriteContextRemovesMCP(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".mcp.json"), `{"mcpServers":{}}`)
	if err := os.MkdirAll(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newAgent(nil)
	task := tmt.Task{Dir: dir, Topic: "foo"}
	if err := a.WriteContext(context.Background(), task, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".mcp.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat .mcp.json: %v; want not exist", err)
	}
	if err := a.WriteContext(context.Background(), task, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWriteContextInvalidMCP(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "b", ".mcp.json")
	writeFile(t, filepath.Join(dir, "a", ".mcp.json"), `{"mcpServers":{}}`)
	writeFile(t, bad, `{"mcpServers":`)
	err := newAgent(nil).WriteContext(context.Background(), tmt.Task{Dir: dir, Topic: "foo"}, nil)
	if err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("err = %v; want error naming %s", err, bad)
	}
}

func TestWriteContextMergesEnv(t *testing.T) {
	for _, name := range []string{".env.mcp", ".env"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			shared := t.TempDir()
			writeFile(t, filepath.Join(dir, "a", name), "A=1")
			writeFile(t, filepath.Join(shared, "c", name), "export C=3\n")
			if err := os.Symlink(filepath.Join(shared, "c"), filepath.Join(dir, "c")); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, ".hidden", name), "H=1\n")
			if err := os.MkdirAll(filepath.Join(dir, "b"), 0o755); err != nil {
				t.Fatal(err)
			}
			a := newAgent(nil)
			task := tmt.Task{Dir: dir, Topic: "foo"}
			if err := a.WriteContext(context.Background(), task, nil); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, name)
			if got, want := read(t, out), "A=1\nexport C=3\n"; got != want {
				t.Fatalf("%s = %q; want %q", name, got, want)
			}
			info, err := os.Stat(out)
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("%s mode = %o; want 600", name, perm)
			}
			for _, r := range []string{"a", "c"} {
				if err := os.RemoveAll(filepath.Join(dir, r)); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.WriteContext(context.Background(), task, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("stat %s: %v; want not exist", name, err)
			}
		})
	}
}

func TestReadContext(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "AGENTS.md"), "hello\n")
	got, err := newAgent(nil).ReadContext(context.Background(), tmt.Task{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello\n" {
		t.Fatalf("ReadContext = %q", got)
	}
}

func writeSkill(t *testing.T, root, repo, name string) {
	t.Helper()
	writeFile(t, filepath.Join(root, repo, ".agents", "skills", name, "SKILL.md"), repo+"/"+name)
}

func readSkill(t *testing.T, dir, name string) string {
	t.Helper()
	return read(t, filepath.Join(dir, ".claude", "skills", name, "SKILL.md"))
}

func TestWriteContextLinksSkills(t *testing.T) {
	dir := t.TempDir()
	shared := t.TempDir()
	writeSkill(t, dir, "a", "upkeep")
	writeSkill(t, shared, "b", "deploy")
	if err := os.Symlink(filepath.Join(shared, "b"), filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, dir, ".hidden", "secret")
	writeFile(t, filepath.Join(dir, "a", ".agents", "skills", "notes", "README.md"), "x")
	writeFile(t, filepath.Join(dir, "a", ".agents", "skills", "loose.md"), "x")
	if err := newAgent(nil).WriteContext(context.Background(), tmt.Task{Dir: dir, Topic: "foo"}, nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"upkeep": "../../a/.agents/skills/upkeep",
		"deploy": "../../b/.agents/skills/deploy",
	} {
		for _, outDir := range []string{".agents/skills", ".claude/skills"} {
			got, err := os.Readlink(filepath.Join(dir, outDir, name))
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("%s/%s -> %q; want %q", outDir, name, got, want)
			}
		}
	}
	if got := readSkill(t, dir, "deploy"); got != "b/deploy" {
		t.Fatalf("deploy SKILL.md = %q", got)
	}
	entries, err := os.ReadDir(filepath.Join(dir, ".agents", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("skills = %v; want deploy, upkeep", entries)
	}
	writeFile(t, filepath.Join(dir, "a", ".agents", "skills", "upkeep", "SKILL.md"), "edited")
	if got := readSkill(t, dir, "upkeep"); got != "edited" {
		t.Fatalf("upkeep SKILL.md = %q; want edit reflected", got)
	}
}

func TestWriteContextSkillCollisions(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "a", "dup")
	writeSkill(t, dir, "b", "dup")
	writeSkill(t, dir, "b", "mine")
	writeFile(t, filepath.Join(dir, ".claude", "skills", "mine", "SKILL.md"), "local")
	var warn strings.Builder
	if err := newAgent(&warn).WriteContext(context.Background(), tmt.Task{Dir: dir, Topic: "foo"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := readSkill(t, dir, "dup"); got != "a/dup" {
		t.Fatalf("dup SKILL.md = %q; want a/dup", got)
	}
	if got := readSkill(t, dir, "mine"); got != "local" {
		t.Fatalf("mine SKILL.md = %q; want local dir kept", got)
	}
	for _, want := range []string{"skill dup from b shadowed by a", "not linking skill mine from b"} {
		if !strings.Contains(warn.String(), want) {
			t.Fatalf("warnings = %q; want %q", warn.String(), want)
		}
	}
}

func TestWriteContextPrunesSkills(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "a", "keep")
	writeSkill(t, dir, "a", "gone")
	writeFile(t, filepath.Join(dir, ".claude", "settings.local.json"), "{}")
	a := newAgent(nil)
	task := tmt.Task{Dir: dir, Topic: "foo"}
	if err := a.WriteContext(context.Background(), task, nil); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, ".claude", "skills", "foreign")
	if err := os.Symlink("/nowhere", foreign); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "a", ".agents", "skills", "gone")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.WriteContext(context.Background(), task, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, outDir := range []string{".agents/skills", ".claude/skills"} {
		if _, err := os.Lstat(filepath.Join(dir, outDir, "gone")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("lstat %s/gone: %v; want not exist", outDir, err)
		}
	}
	if got := readSkill(t, dir, "keep"); got != "a/keep" {
		t.Fatalf("keep SKILL.md = %q", got)
	}
	if _, err := os.Lstat(foreign); err != nil {
		t.Fatalf("foreign link removed: %v", err)
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	if err := a.WriteContext(context.Background(), task, nil); err != nil {
		t.Fatal(err)
	}
	for _, outDir := range []string{".agents/skills", ".claude/skills"} {
		if _, err := os.Stat(filepath.Join(dir, outDir)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("stat %s: %v; want not exist", outDir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude", "settings.local.json")); err != nil {
		t.Fatalf("settings.local.json: %v", err)
	}
}
