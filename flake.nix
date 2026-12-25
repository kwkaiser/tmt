{
  description = "tmt cli";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs, ... }:
    let
      lib = nixpkgs.lib;
      eachSystem = lib.genAttrs lib.systems.flakeExposed;
      pkgsFor = system: nixpkgs.legacyPackages.${system};

      envOr =
        name: fallback:
        let
          value = builtins.getEnv name;
        in
        if value == "" then fallback else value;

      version = envOr "VERSION" (self.shortRev or self.dirtyShortRev or "dev");
    in
    {
      packages = eachSystem (
        system:
        let
          pkgs = pkgsFor system;
        in
        {
          tmt = pkgs.callPackage ./nix/tmt.nix {
            src = ./.;
            inherit version;
          };

          default = self.packages.${system}.tmt;
        }
      );

      devShells = eachSystem (
        system:
        let
          pkgs = pkgsFor system;
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              go
              gopls
              golangci-lint
              go-task
              git
            ];
          };
        }
      );
    }
    // {
      overlays.default = final: _: {
        tmt = final.callPackage ./nix/tmt.nix {
          src = self;
          inherit version;
        };
      };

      homeModules.default = import ./nix/hm-module.nix self;
      homeManagerModules.default = self.homeModules.default;
    };
}
