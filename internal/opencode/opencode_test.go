package opencode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTrustIsNoop(t *testing.T) {
	if err := New("opencode").Trust(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestWriteAndReadContext(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "api", ".env.mcp"), []byte("A=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	task := tmt.Task{Dir: dir, Topic: "work-x", Base: "/base", Branch: "u/k/x-1", Prompt: "ship it"}
	a := New("agent --harness opencode --model opencode/big-pickle")
	if err := a.WriteContext(context.Background(), task, []string{"api"}); err != nil {
		t.Fatal(err)
	}
	text, err := a.ReadContext(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "# Task: work-x\n") || !strings.Contains(text, "- api\n") || !strings.HasSuffix(text, "\n## Initial prompt\n\nship it\n") {
		t.Fatalf("context = %q", text)
	}
	if got := read(t, filepath.Join(dir, ".env.mcp")); got != "A=1\n" {
		t.Fatalf(".env.mcp = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("CLAUDE.md should not exist: %v", err)
	}
	want := `(set -a && . ./.env.mcp && set +a && exec agent --harness opencode --model opencode/big-pickle "$(cat '/t/p')")`
	if got := a.Command(dir, "/t/p"); got != want {
		t.Fatalf("Command = %q; want %q", got, want)
	}
}
