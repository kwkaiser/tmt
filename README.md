# tmt

Multi-repo worktree tool: creates and removes task worktrees across a directory of repos, manages their secrets and combines their dev flakes/shells. It runs below the agent: it does not start, configure, or hand work to agent harnesses.

## Usage

A *base* is a directory of repos (path or zoxide query). A *task* is a topic within a base: chosen repos get worktrees on a fresh branch, the rest are symlinked in.

```sh
# worktrees for api + web on branch u/kwkaiser/auth-1
tmt new work auth api web
tmt new -B fix/login work login api   # explicit branch

# inside or outside a task
tmt add -t work-auth infra            # promote another repo to a worktree
tmt ls                                # list tasks, worktrees and git state
tmt ls --json                         # machine-readable tasks and repos
tmt fresh work                        # fetch + fast-forward default branches
tmt rm work-auth                      # remove task and worktrees (-f to force, -y to refuse)
```

## Task dev shell

Repos whose `flake.nix` defines a `devShell` are combined into `<task>/.tmt-flake`, with every repo following the primary repo's `nixpkgs` and any matching non-nixpkgs inputs. For clean worktrees the generated flake points at the base repo's object database with the worktree's HEAD revision (`git+file://<base>/<repo>?rev=<sha>`) so the generated flake is identical across tasks; dirty worktrees fall back to their worktree path. The guarding lock for a stable flake is cached under `$XDG_CACHE_HOME/tmt/locks` (or the platform cache directory) keyed by the generated flake, and `tmt __devshell` refreshes the generated flake from `.envrc` when a watched repo file changes. `.tmt-flake` is committed as a small git repository with a deterministic root commit so identical generated flakes share the same Nix eval cache fingerprint across tasks.

The task `.envrc` loads it via `use flake`, refreshing `.tmt-flake/flake.lock` only when a repo's `flake.nix`/`flake.lock` is newer than it, repeats each repo's `dotenv`/`dotenv_if_exists` lines, and is `direnv allow`ed. Allowed repo `.envrc`s are not pre-warmed separately; the task root `.envrc` is warmed with a detached `direnv exec <dir> true` so the combined dev shell is cached before a shell opens. Conflicting tools resolve to a single version; open a repo directly for its exact toolchain.

## Task files

Names in `TMT_CLONE` are copied from each repo into its new worktrees. Each repo's `.env` and `.env.mcp` are combined into `<task>/.env` and `<task>/.env.mcp` with mode `0600`. Harness configuration and agent context are left to the harness.

## Standard flake template

`tmt init [dir]` writes a standard `flake.nix` using `lib.genAttrs lib.systems.flakeExposed` and `nixpkgs.legacyPackages.${system}`, with no `flake-utils` input:

```sh
tmt init --description "my repo dev shell" ~/src/repo
```

Pass `-f` to overwrite an existing `flake.nix`.

## Home Manager

The flake exports `homeModules.default` (also `homeManagerModules.default`), which installs tmt with zsh completions:

```nix
{
  inputs.tmt.url = "git+https://git.kwkaiser.io/kwkaiser/tmt";

  # in a home-manager module
  imports = [ inputs.tmt.homeModules.default ];

  programs.tmt = {
    enable = true;
    environment.TMT_BRANCH_PREFIX = "me/";
  };
}
```

`environment` is baked into the binary and applies only to variables unset at runtime.

## Configuration

| Variable            | Default                               |
| ------------------- | ------------------------------------- |
| `TMT_ROOT`          | `~/tasks`                             |
| `TMT_BRANCH_PREFIX` | `u/kwkaiser/`                         |
| `TMT_CLONE`         | `node_modules .env .env.local .env.mcp` (copied into new worktrees) |
