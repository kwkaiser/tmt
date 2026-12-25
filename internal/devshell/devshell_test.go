package devshell

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

const shellFlake = `{ outputs = _: { devShells = { }; }; }`

func lock(modified string) string {
	return `{"root":"root","nodes":{"root":{"inputs":{"nixpkgs":"nixpkgs_2"}},"nixpkgs_2":{"locked":{"lastModified":` + modified + `}}}}`
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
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

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestWriteMergesFlakes(t *testing.T) {
	task := t.TempDir()
	shared := t.TempDir()

	write(t, filepath.Join(task, "api", "flake.nix"), shellFlake)
	write(t, filepath.Join(task, "api", "flake.lock"), lock("100"))

	write(t, filepath.Join(shared, "web", "flake.nix"), shellFlake)
	write(t, filepath.Join(shared, "web", "flake.lock"), lock("200"))
	if err := os.Symlink(filepath.Join(shared, "web"), filepath.Join(task, "web")); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(task, "nolock", "flake.nix"), shellFlake)
	write(t, filepath.Join(task, "cfg", "flake.nix"), `{ outputs = _: { nixosConfigurations = { }; }; }`)
	write(t, filepath.Join(task, "cfg", ".envrc"), "use flake\ndotenv_if_exists .env\n")
	write(t, filepath.Join(task, "plain", ".envrc"), "dotenv\ndotenv_if_exists conf/dev.env\n")
	write(t, filepath.Join(task, ".hidden", "flake.nix"), shellFlake)

	if err := New().Write(t.Context(), tmt.Task{Dir: task}); err != nil {
		t.Fatal(err)
	}

	realTask, err := filepath.EvalSymlinks(task)
	if err != nil {
		t.Fatal(err)
	}
	flake := read(t, filepath.Join(task, FlakeDir, "flake.nix"))
	for _, want := range []string{
		`"api" = {` + "\n      url = \"git+file://" + realTask + "/api\";\n    };",
		`"nolock" = {` + "\n      url = \"git+file://" + realTask + "/nolock\";\n    };",
		`nixpkgs = inputs."api".inputs.nixpkgs;`,
	} {
		if !strings.Contains(flake, want) {
			t.Errorf("flake.nix missing %q:\n%s", want, flake)
		}
	}
	for _, unwanted := range []string{`"web"`, `"cfg"`, `"plain"`, `".hidden"`} {
		if strings.Contains(flake, unwanted) {
			t.Errorf("flake.nix contains %s:\n%s", unwanted, flake)
		}
	}

	want := strings.Join([]string{
		"watch_file api/flake.nix api/flake.lock",
		"watch_file nolock/flake.nix nolock/flake.lock",
		"for f in .envrc .tmt-flake/flake.nix api/flake.nix api/flake.lock nolock/flake.nix nolock/flake.lock; do",
		"  if [[ ! -e .tmt-flake/flake.lock || $f -nt .tmt-flake/flake.lock ]]; then",
		"    if [[ ! -e .tmt-flake/flake.lock || .tmt-flake/flake.nix -nt .tmt-flake/flake.lock || $f -nt .tmt-flake/flake.lock ]]; then",
		"      nix flake update --flake ./.tmt-flake && touch .tmt-flake/flake.lock",
		"      if [[ -f .tmt-flake/lock-cache ]]; then",
		"        cache=$(cat .tmt-flake/lock-cache)",
		"        mkdir -p \"$(dirname \"$cache\")\" && cp .tmt-flake/flake.lock \"$cache\"",
		"      fi",
		"    fi",
		"    break",
		"  fi",
		"done",
		"use flake ./" + FlakeDir,
		"dotenv_if_exists cfg/.env",
		"dotenv_if_exists plain/.env",
		"dotenv_if_exists plain/conf/dev.env",
	}, "\n") + "\n"
	if got := read(t, filepath.Join(task, ".envrc")); got != want {
		t.Fatalf(".envrc = %q; want %q", got, want)
	}
}

func TestWriteWithoutNixpkgsSkipsFlake(t *testing.T) {
	task := t.TempDir()
	write(t, filepath.Join(task, "api", "flake.nix"), shellFlake)
	write(t, filepath.Join(task, "api", ".envrc"), "dotenv_if_exists\n")
	write(t, filepath.Join(task, FlakeDir, "flake.nix"), "stale")

	if err := New().Write(t.Context(), tmt.Task{Dir: task}); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(task, FlakeDir)) {
		t.Fatal("stale flake dir was kept")
	}
	if got := read(t, filepath.Join(task, ".envrc")); got != "dotenv_if_exists api/.env\n" {
		t.Fatalf(".envrc = %q", got)
	}
}

func TestWriteRemovesStaleFiles(t *testing.T) {
	task := t.TempDir()
	write(t, filepath.Join(task, FlakeDir, "flake.nix"), "stale")
	write(t, filepath.Join(task, ".envrc"), "stale")
	write(t, filepath.Join(task, "api", "main.go"), "package main")

	if err := New().Write(t.Context(), tmt.Task{Dir: task}); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(task, FlakeDir)) || exists(filepath.Join(task, ".envrc")) {
		t.Fatal("stale files were kept")
	}
}

func TestWriteUnchangedKeepsMtime(t *testing.T) {
	task := t.TempDir()
	write(t, filepath.Join(task, "api", "flake.nix"), shellFlake)
	write(t, filepath.Join(task, "api", "flake.lock"), lock("1"))
	if err := New().Write(t.Context(), tmt.Task{Dir: task}); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1, 0)
	paths := []string{filepath.Join(task, FlakeDir, "flake.nix"), filepath.Join(task, ".envrc")}
	for _, p := range paths {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := New().Write(t.Context(), tmt.Task{Dir: task}); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(old) {
			t.Errorf("%s was rewritten", p)
		}
	}
}

func TestNixString(t *testing.T) {
	if got, want := nixString(`a"b\c${d}`), `"a\"b\\c\${d}"`; got != want {
		t.Fatalf("nixString = %s; want %s", got, want)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"api/.env":  "api/.env",
		"my repo":   "'my repo'",
		"it's/.env": `'it'\''s/.env'`,
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q; want %q", in, got, want)
		}
	}
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestWriteUsesStableBaseRevisionAndLockCache(t *testing.T) {
	cache := t.TempDir()
	orig := userCacheDir
	userCacheDir = func() (string, error) { return cache, nil }
	t.Cleanup(func() { userCacheDir = orig })

	base := t.TempDir()
	repo := filepath.Join(base, "api")
	write(t, filepath.Join(repo, "flake.nix"), shellFlake)
	write(t, filepath.Join(repo, "flake.lock"), lock("100"))
	gitRun(t, repo, "init", "-q")
	gitRun(t, repo, "config", "user.email", "test@example.com")
	gitRun(t, repo, "config", "user.name", "test")
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-qm", "init")
	rev := gitRun(t, repo, "rev-parse", "HEAD")

	task := filepath.Join(t.TempDir(), "task")
	if err := os.MkdirAll(task, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "worktree", "add", "-qb", "u/me/test", filepath.Join(task, "api"))
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	realTask, err := filepath.EvalSymlinks(task)
	if err != nil {
		t.Fatal(err)
	}

	tk := tmt.Task{Dir: realTask, Base: realBase, Topic: "work-test", Self: "/bin/tmt"}
	if err := New().Write(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	flake := read(t, filepath.Join(realTask, FlakeDir, "flake.nix"))
	wantURL := `"api" = {` + "\n      url = \"git+file://" + realBase + "/api?rev=" + rev + "\";\n    };"
	if !strings.Contains(flake, wantURL) {
		t.Fatalf("flake.nix missing stable URL %q:\n%s", wantURL, flake)
	}
	envrc := read(t, filepath.Join(realTask, ".envrc"))
	if !strings.Contains(envrc, "/bin/tmt __devshell work-test") {
		t.Errorf(".envrc missing refresh command:\n%s", envrc)
	}
	cachePathBytes, err := os.ReadFile(filepath.Join(realTask, FlakeDir, cacheFile))
	if err != nil {
		t.Fatal(err)
	}
	cachePath := strings.TrimSpace(string(cachePathBytes))
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, []byte(`{"cached":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(realTask, FlakeDir, lockFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := New().Write(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(realTask, FlakeDir, lockFile)); got != `{"cached":true}` {
		t.Fatalf("flake.lock = %q; want cached lock", got)
	}
	flakeDir := filepath.Join(realTask, FlakeDir)
	if status := gitRun(t, flakeDir, "status", "--porcelain"); status != "" {
		t.Fatalf("generated flake repo is dirty: %s", status)
	}
	commit1 := gitRun(t, flakeDir, "rev-parse", "HEAD")
	if err := New().Write(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	if commit2 := gitRun(t, flakeDir, "rev-parse", "HEAD"); commit2 != commit1 {
		t.Fatalf("repeat Write changed commit: %s -> %s", commit1, commit2)
	}

	task2 := filepath.Join(t.TempDir(), "task2")
	if err := os.MkdirAll(task2, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "worktree", "add", "-qb", "u/me/test2", filepath.Join(task2, "api"))
	realTask2, err := filepath.EvalSymlinks(task2)
	if err != nil {
		t.Fatal(err)
	}
	tk2 := tmt.Task{Dir: realTask2, Base: realBase, Topic: "work-test2", Self: "/bin/tmt"}
	if err := New().Write(t.Context(), tk2); err != nil {
		t.Fatal(err)
	}
	if commit3 := gitRun(t, filepath.Join(realTask2, FlakeDir), "rev-parse", "HEAD"); commit3 != commit1 {
		t.Fatalf("second task commit = %s; want %s", commit3, commit1)
	}

	write(t, filepath.Join(realTask, "api", "dirty"), "x")
	if err := New().Write(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	flake = read(t, filepath.Join(realTask, FlakeDir, "flake.nix"))
	wantDirty := `"api" = {` + "\n      url = \"git+file://" + realTask + "/api\";\n    };"
	if !strings.Contains(flake, wantDirty) {
		t.Fatalf("dirty flake.nix missing worktree URL %q:\n%s", wantDirty, flake)
	}
	if exists(filepath.Join(realTask, FlakeDir, cacheFile)) {
		t.Fatal("lock-cache file kept for dirty worktree")
	}
}
