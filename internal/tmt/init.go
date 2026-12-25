package tmt

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type InitOptions struct {
	Dir         string
	Description string
	Force       bool
}

const standardFlake = `{
  description = __DESCRIPTION__;

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs, ... }:
    let
      lib = nixpkgs.lib;
      eachSystem = lib.genAttrs lib.systems.flakeExposed;
      pkgsFor = system: nixpkgs.legacyPackages.${system};
    in
    {
      devShells = eachSystem (
        system:
        let
          pkgs = pkgsFor system;
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [ ];
          };
        }
      );
    };
}
`

func (a *App) Init(ctx context.Context, o InitOptions) error {
	dir := o.Dir
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}
	path := filepath.Join(abs, "flake.nix")
	if _, err := os.Lstat(path); err == nil && !o.Force {
		return fmt.Errorf("%s already exists", path)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	description := o.Description
	if description == "" {
		description = filepath.Base(abs) + " dev shell"
	}
	data := strings.Replace(standardFlake, "__DESCRIPTION__", nixQuote(description), 1)
	return os.WriteFile(path, []byte(data), 0o644)
}

func nixQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `${`, `\${`)
	return `"` + r.Replace(s) + `"`
}

func (a *App) Refresh(ctx context.Context, topic string) error {
	t, err := a.resolveTask(ctx, topic)
	if err != nil {
		return err
	}
	t.Self = a.Config.Self
	return a.Shell.Write(ctx, t)
}
