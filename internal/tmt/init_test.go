package tmt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

func TestInitWritesStandardFlake(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repo")
	e := newEnv(t)
	if err := e.app.Init(t.Context(), tmt.InitOptions{Dir: dir, Description: `my "repo" ${x}`}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "flake.nix"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		`description = "my \"repo\" \${x}";`,
		`inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";`,
		"eachSystem = lib.genAttrs lib.systems.flakeExposed;",
		"pkgsFor = system: nixpkgs.legacyPackages.${system};",
		"devShells = eachSystem",
		"default = pkgs.mkShell",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("flake.nix missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "flake-utils") {
		t.Errorf("standard flake should not use flake-utils:\n%s", got)
	}
}

func TestInitRefusesExistingUnlessForced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flake.nix")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	if err := e.app.Init(t.Context(), tmt.InitOptions{Dir: dir}); err == nil {
		t.Fatal("Init overwrote existing flake.nix")
	}
	if data, _ := os.ReadFile(path); string(data) != "old" {
		t.Fatalf("flake.nix changed to %q", data)
	}
	if err := e.app.Init(t.Context(), tmt.InitOptions{Dir: dir, Force: true}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "eachSystem") {
		t.Fatalf("flake.nix not overwritten:\n%s", data)
	}
}
