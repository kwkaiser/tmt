{ lib
, buildGoModule
, installShellFiles
, writeText
, git
, zoxide
, src
, version ? "dev"
, mainProgram ? "tmt"
, wrapperEnv ? { }
}:

let
  bundled = writeText "bundled_nix.go" ''
    package cli

    func init() {
    	bundledPath = ${builtins.toJSON (lib.makeBinPath [ git zoxide ])}
    	bundledEnv = map[string]string{
    ${lib.concatStrings (lib.mapAttrsToList (name: value: "\t\t${builtins.toJSON name}: ${builtins.toJSON value},\n") wrapperEnv)}	}
    }
  '';

  depsKey = builtins.substring 0 16 (builtins.hashString "sha256"
    (builtins.readFile (src + "/go.mod") + builtins.readFile (src + "/go.sum")));
in
buildGoModule {
  pname = if mainProgram == "tmt" then "tmt" else mainProgram;
  inherit version src;

  vendorHash = "sha256-/711S1t6a7nb60ZIEkxBhuSClKBWNIoCyFiNA2uzKa8=";
  proxyVendor = true;
  overrideModAttrs = _: { name = "tmt-go-modules-${depsKey}"; };

  subPackages = [ "cmd/tmt" ];
  env.CGO_ENABLED = 0;

  ldflags = [
    "-s"
    "-w"
    "-X git.kwkaiser.io/kwkaiser/tmt/internal/cli.version=${version}"
  ];

  preBuild = ''
    cp ${bundled} internal/cli/bundled_nix.go
  '';

  nativeBuildInputs = [ installShellFiles ];

  postInstall = ''
    sed 's/tmt/${mainProgram}/g' completions/_tmt > completion.zsh
    installShellCompletion --cmd ${mainProgram} --zsh completion.zsh
  '' + lib.optionalString (mainProgram != "tmt") ''
    mv $out/bin/tmt $out/bin/${mainProgram}
  '';

  doCheck = false;

  meta = { inherit mainProgram; };
}
