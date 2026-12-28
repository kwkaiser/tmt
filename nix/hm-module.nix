self:
{ config, lib, pkgs, ... }:

let
  cfg = config.programs.tmt;
in
{
  options.programs.tmt = {
    enable = lib.mkEnableOption "tmt, a multi-repo worktree tool";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.tmt;
      defaultText = lib.literalExpression "tmt.packages.\${pkgs.stdenv.hostPlatform.system}.tmt";
      description = "The tmt package to use.";
    };

    finalPackage = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      description = "The tmt package with environment applied.";
    };

    environment = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      example = lib.literalExpression ''
        {
          TMT_ROOT = "/home/me/tasks";
          TMT_BRANCH_PREFIX = "me/";
        }
      '';
      description = ''
        Default environment baked into the tmt binary. Each variable applies
        only when it is unset in the calling environment.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    programs.tmt.finalPackage = cfg.package.override {
      wrapperEnv = cfg.environment;
    };

    home.packages = [ cfg.finalPackage ];
  };
}
