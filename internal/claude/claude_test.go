package claude

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func newTestAgent(configDir, home string) *Agent {
	return &Agent{
		Cmd: "ccp",
		Getenv: func(k string) string {
			if k == "CLAUDE_CONFIG_DIR" {
				return configDir
			}
			return ""
		},
		HomeDir: func() (string, error) { return home, nil },
	}
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := decodeObject(data)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func trusted(m map[string]any, dir string) bool {
	projects, _ := m["projects"].(map[string]any)
	project, _ := projects[dir].(map[string]any)
	v, _ := project["hasTrustDialogAccepted"].(bool)
	return v
}

func TestCommand(t *testing.T) {
	dir := t.TempDir()
	if got := New("ccp").Command(dir, ""); got != "ccp" {
		t.Fatalf("Command = %q; want ccp", got)
	}
	if got, want := New("ccp").Command(dir, "/t/it's/.tmt-prompt"), `ccp "$(cat '/t/it'\''s/.tmt-prompt')"`; got != want {
		t.Fatalf("Command = %q; want %q", got, want)
	}
	writeFile(t, filepath.Join(dir, ".env.mcp"), "A=1\n")
	if got, want := New("ccp").Command(dir, ""), "(set -a && . ./.env.mcp && set +a && exec ccp)"; got != want {
		t.Fatalf("Command = %q; want %q", got, want)
	}
	if got, want := New("ccp").Command(dir, "/t/p"), `(set -a && . ./.env.mcp && set +a && exec ccp "$(cat '/t/p')")`; got != want {
		t.Fatalf("Command = %q; want %q", got, want)
	}
}

func TestCommandPromptRunsInShell(t *testing.T) {
	dir := t.TempDir()
	prompt := "fix the \"login\" bug\nthen run $HOME `tests` 'now'"
	path := filepath.Join(dir, ".tmt-prompt")
	writeFile(t, path, prompt)
	out, err := exec.Command("sh", "-c", New(`printf %s`).Command(dir, path)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != prompt {
		t.Fatalf("agent got %q; want %q", out, prompt)
	}
}

func TestConfigPath(t *testing.T) {
	a := newTestAgent("", "/home/u")
	if got, _ := a.configPath(); got != "/home/u/.claude.json" {
		t.Fatalf("configPath = %q", got)
	}
	a = newTestAgent("/cfg", "/home/u")
	if got, _ := a.configPath(); got != "/cfg/.claude.json" {
		t.Fatalf("configPath = %q", got)
	}
}

func TestTrustMissingFile(t *testing.T) {
	home := t.TempDir()
	a := newTestAgent("", home)
	if err := a.Trust(context.Background(), "/tasks/foo"); err != nil {
		t.Fatal(err)
	}
	if !trusted(readJSON(t, filepath.Join(home, ".claude.json")), "/tasks/foo") {
		t.Fatal("dir not trusted")
	}
}

func TestTrustAlreadyTrusted(t *testing.T) {
	cfgDir := t.TempDir()
	path := filepath.Join(cfgDir, ".claude.json")
	orig := `{"projects":{"/tasks/foo":{"hasTrustDialogAccepted":true}},"z":1}`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	a := newTestAgent(cfgDir, t.TempDir())
	if err := a.Trust(context.Background(), "/tasks/foo"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Fatalf("mtime changed: %v != %v", info.ModTime(), old)
	}
	data, _ := os.ReadFile(path)
	if string(data) != orig {
		t.Fatalf("content changed: %s", data)
	}
}

func TestTrustPreservesFields(t *testing.T) {
	cfgDir := t.TempDir()
	path := filepath.Join(cfgDir, ".claude.json")
	orig := `{"numStartups":12345678901234567890,"userID":"abc","projects":{"/other":{"hasTrustDialogAccepted":true,"x":[1,2]},"/tasks/foo":{"allowedTools":["a"],"hasTrustDialogAccepted":false}}}`
	if err := os.WriteFile(path, []byte(orig), 0o640); err != nil {
		t.Fatal(err)
	}
	a := newTestAgent(cfgDir, t.TempDir())
	if err := a.Trust(context.Background(), "/tasks/foo"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "12345678901234567890") {
		t.Fatalf("large number lost: %s", data)
	}
	m := readJSON(t, path)
	if !trusted(m, "/tasks/foo") || !trusted(m, "/other") {
		t.Fatalf("trust flags wrong: %s", data)
	}
	if m["userID"] != "abc" {
		t.Fatalf("userID lost: %s", data)
	}
	projects := m["projects"].(map[string]any)
	if tools, _ := projects["/tasks/foo"].(map[string]any)["allowedTools"].([]any); len(tools) != 1 || tools[0] != "a" {
		t.Fatalf("allowedTools lost: %s", data)
	}
	if x, _ := projects["/other"].(map[string]any)["x"].([]any); len(x) != 2 || x[1] != json.Number("2") {
		t.Fatalf("other project lost: %s", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v; want 0640", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(cfgDir)
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}
}

func TestWriteContextClaudeMD(t *testing.T) {
	dir := t.TempDir()
	task := tmt.Task{Dir: dir, Topic: "foo", Base: "/src", Branch: "u/me/foo-1"}
	if err := New("ccp").WriteContext(context.Background(), task, []string{"api", "web"}); err != nil {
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
	data, err := os.ReadFile(filepath.Join(dir, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("CLAUDE.md =\n%s\nwant\n%s", data, want)
	}
}

func TestWriteContextRecordsPrompt(t *testing.T) {
	dir := t.TempDir()
	task := tmt.Task{Dir: dir, Topic: "foo", Base: "/src", Branch: "b", Prompt: "  fix the login bug\nand add tests\n"}
	if err := New("ccp").WriteContext(context.Background(), task, []string{"api"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "this task.\n\n## Initial prompt\n\nfix the login bug\nand add tests\n"; !strings.HasSuffix(string(data), want) {
		t.Fatalf("CLAUDE.md =\n%s\nwant suffix\n%s", data, want)
	}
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
	if err := New("ccp").WriteContext(context.Background(), task, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if err != nil {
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
	if string(data) != want {
		t.Fatalf(".mcp.json =\n%s\nwant\n%s", data, want)
	}
}

func TestWriteContextRemovesMCP(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".mcp.json"), `{"mcpServers":{}}`)
	if err := os.MkdirAll(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := New("ccp")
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
	err := New("ccp").WriteContext(context.Background(), tmt.Task{Dir: dir, Topic: "foo"}, nil)
	if err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("err = %v; want error naming %s", err, bad)
	}
}

func TestWriteContextMergesEnv(t *testing.T) {
	for _, name := range []string{".env.mcp", ".env"} {
		t.Run(name, func(t *testing.T) {
			testWriteContextMergesEnv(t, name)
		})
	}
}

func testWriteContextMergesEnv(t *testing.T, name string) {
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
	a := New("ccp")
	task := tmt.Task{Dir: dir, Topic: "foo"}
	if err := a.WriteContext(context.Background(), task, nil); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, name)
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "A=1\nexport C=3\n"; string(data) != want {
		t.Fatalf("%s = %q; want %q", name, data, want)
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
}

func TestReadContext(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "CLAUDE.md"), "hello\n")
	got, err := New("ccp").ReadContext(context.Background(), tmt.Task{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello\n" {
		t.Fatalf("ReadContext = %q", got)
	}
}

func TestTrustAlternateConfigDirs(t *testing.T) {
	home := t.TempDir()
	personal := filepath.Join(home, ".claude-personal")
	if err := os.MkdirAll(personal, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(personal, ".claude.json"), `{"projects":{}}`)
	writeFile(t, filepath.Join(home, ".claude.json"), `{}`)
	if err := os.MkdirAll(filepath.Join(home, ".claude-empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newTestAgent("", home)
	if err := a.Trust(context.Background(), "/tasks/foo"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(home, ".claude.json"), filepath.Join(personal, ".claude.json")} {
		if !trusted(readJSON(t, p), "/tasks/foo") {
			t.Fatalf("%s not trusted", p)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude-empty", ".claude.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("created config in empty dir: %v", err)
	}
}

func TestTrustFromConfigDirAlsoTrustsHome(t *testing.T) {
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".claude-personal")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".claude.json"), `{}`)
	a := newTestAgent(cfgDir, home)
	if err := a.Trust(context.Background(), "/tasks/foo"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(home, ".claude.json"), filepath.Join(cfgDir, ".claude.json")} {
		if !trusted(readJSON(t, p), "/tasks/foo") {
			t.Fatalf("%s not trusted", p)
		}
	}
}

func writeSkill(t *testing.T, root, repo, name string) {
	t.Helper()
	writeFile(t, filepath.Join(root, repo, ".claude", "skills", name, "SKILL.md"), repo+"/"+name)
}

func readSkill(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".claude", "skills", name, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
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
	writeFile(t, filepath.Join(dir, "a", ".claude", "skills", "notes", "README.md"), "x")
	writeFile(t, filepath.Join(dir, "a", ".claude", "skills", "loose.md"), "x")
	if err := New("ccp").WriteContext(context.Background(), tmt.Task{Dir: dir, Topic: "foo"}, nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"upkeep": "../../a/.claude/skills/upkeep",
		"deploy": "../../b/.claude/skills/deploy",
	} {
		got, err := os.Readlink(filepath.Join(dir, ".claude", "skills", name))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s -> %q; want %q", name, got, want)
		}
	}
	if got := readSkill(t, dir, "deploy"); got != "b/deploy" {
		t.Fatalf("deploy SKILL.md = %q", got)
	}
	entries, err := os.ReadDir(filepath.Join(dir, ".claude", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("skills = %v; want deploy, upkeep", entries)
	}
	writeFile(t, filepath.Join(dir, "a", ".claude", "skills", "upkeep", "SKILL.md"), "edited")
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
	a := New("ccp")
	a.Warn = &warn
	if err := a.WriteContext(context.Background(), tmt.Task{Dir: dir, Topic: "foo"}, nil); err != nil {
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
	a := New("ccp")
	task := tmt.Task{Dir: dir, Topic: "foo"}
	if err := a.WriteContext(context.Background(), task, nil); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, ".claude", "skills", "foreign")
	if err := os.Symlink("/nowhere", foreign); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "a", ".claude", "skills", "gone")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.WriteContext(context.Background(), task, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, ".claude", "skills", "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("lstat gone: %v; want not exist", err)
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
	if _, err := os.Stat(filepath.Join(dir, ".claude", "skills")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat skills: %v; want not exist", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude", "settings.local.json")); err != nil {
		t.Fatalf("settings.local.json: %v", err)
	}
}
