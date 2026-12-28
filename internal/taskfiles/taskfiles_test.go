package taskfiles_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/taskfiles"
	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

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

func TestWriteMergesEnv(t *testing.T) {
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
			task := tmt.Task{Dir: dir, Topic: "foo"}
			if err := (taskfiles.Writer{}).Write(context.Background(), task); err != nil {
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
			if err := (taskfiles.Writer{}).Write(context.Background(), task); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("stat %s: %v; want not exist", name, err)
			}
		})
	}
}
