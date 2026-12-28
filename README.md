# tmt

Multi-repo oriented worktree tool with some baked in multiplexer functionality 

## Usage

A *base* is a directory of repos (path or zoxide query). A *task* is a topic within a base: chosen repos get worktrees on a fresh branch, the rest are linked in, and a multiplexer session is opened.

```sh
# worktrees for api + web on branch u/kwkaiser/auth-1, opened in session work-auth
tmt new work auth api web
tmt new -B fix/login work login api   # explicit branch

tmt create                            # same, but pick base/topic/repos interactively

# inside a task
tmt add infra                         # promote another repo to a worktree
tmt pick                              # jump to a repo in this task
tmt close                             # close session, cleaning up the task

# across tasks
tmt ls -p                             # tasks, worktree status, PR state
tmt switch                            # fuzzy-pick any task and open it
tmt open work-auth
tmt fresh work                        # fetch + fast-forward default branches
tmt done work-auth                    # remove task (asks to force if work is unpushed; -f to force, -y to refuse)
tmt gc                                # remove tasks whose PRs are merged/closed

# any session
tmt window api                        # focus the window/tab named api, opening it in $PWD if missing
tmt window -s w1 -C ~/src/api api -- nvim +12 main.go
                                      # run in an idle shell pane of that window, else split it
```

### Without a multiplexer

Set `TMT_MUX=none` or `mux: false` in `config.yaml` to run tmt without tmux/herdr integration and without task status tracking. `tmt new` and `tmt create` still create the task and its worktrees (and write the task context and dev shell) but do not open a session or start the agent, `tmt done`/`gc` skip session cleanup, and `ls` reports every session as down. `open`, `window`, `pick`, `switch` and `close` return an error because they need a multiplexer. `TMT_MUX=none` takes precedence over `mux` in `config.yaml`; an explicit `TMT_MUX=tmux` or `TMT_MUX=herdr` enables the integration.

### Driving tmt from another agent

Every lifecycle command can run without a TTY:

```sh
tmt new -d --prompt-file plan.md work auth api web   # create without attaching; the agent starts with the prompt
tmt open -d --prompt "continue" work-auth            # restart a stopped session with a new prompt
tmt ls --json -p                                     # tasks, repos, session up/down, setup status
tmt done -y work-auth                                # exit 2 instead of prompting when work is unpushed
tmt gc -y                                            # clean up without confirming
tmt close -y
```

The prompt is passed to the agent command as its last argument and recorded under `## Initial prompt` in the task's `AGENTS.md`. Status starts as `creating`, becomes `running` once worktrees exist, or `blocked` with the error if that fails. The agent command runs with `TMT_TASK`, `TMT_DIR` and `TMT_BASE` set, plus the [runtime configuration](#configuration) of the tmt that started it.

tmt writes no agent lifecycle hooks; configure those in the agent's own settings.

### Claude Code subagents

Three hidden commands back Claude Code hooks, so subagents get tmt tasks and a window you can jump to:

| Hook | Command | Effect |
| --- | --- | --- |
| `WorktreeCreate` | `tmt __worktree` | for a subagent spawned with `isolation: "worktree"`, creates a headless task `<base>-agent-<id>` with the parent task's worktrees (or the repo containing `cwd`) and prints its directory |
| `SubagentStart` | `tmt __subagent start` | opens an unfocused window `agent-<id>` in the parent's mux session that follows the subagent's transcript; for its own task, adds the task context and a `direnv exec` hint as `additionalContext` |
| `SubagentStop` | `tmt __subagent stop` | closes that window and removes the subagent's task if it is safe to, keeping any with changes or commits |

`Explore` and `Plan` subagents are skipped. A kept task can be opened interactively with `tmt open`.

### OpenCode forks

The `tmt-fork` OpenCode plugin calls `tmt __fork --dir <location>` from the session fork hook. It creates a headless task whose worktrees branch from the parent task's branch (or, outside a task, from the repo containing the directory), moves the forked session to the new task directory, and opens that task's session with `agent --session <id>`. Forking a task branch increments its `-<n>` suffix (e.g. `login-1` to `login-2`); outside a task the topic is `<repo>-fork`. Passing a topic as `tmt __fork <topic>` overrides the topic.

## Task dev shell

Repos whose `flake.nix` defines a `devShell` are combined into `<task>/.tmt-flake`, with every repo following the primary repo's `nixpkgs` and any matching non-nixpkgs inputs. For clean worktrees the generated flake points at the base repo's object database with the worktree's HEAD revision (`git+file://<base>/<repo>?rev=<sha>`) so the generated flake is identical across tasks; dirty worktrees fall back to their worktree path. The guarding lock for a stable flake is cached under `$XDG_CACHE_HOME/tmt/locks` (or the platform cache directory) keyed by the generated flake, and `tmt __devshell` refreshes the generated flake from `.envrc` when a watched repo file changes. `.tmt-flake` is committed as a small git repository with a deterministic root commit so identical generated flakes share the same Nix eval cache fingerprint across tasks.

The task `.envrc` loads it via `use flake`, refreshing `.tmt-flake/flake.lock` only when a repo's `flake.nix`/`flake.lock` is newer than it, repeats each repo's `dotenv`/`dotenv_if_exists` lines, and is `direnv allow`ed; the root agent window runs under `direnv exec`. Allowed repo `.envrc`s are not pre-warmed separately; the task root `.envrc` is warmed with a detached `direnv exec <dir> true` so the combined dev shell is cached before a shell opens. Conflicting tools resolve to a single version; open a repo's own window for its exact toolchain.

## Standard flake template

`tmt init [dir]` writes a standard `flake.nix` using `lib.genAttrs lib.systems.flakeExposed` and `nixpkgs.legacyPackages.${system}`, with no `flake-utils` input:

```sh
tmt init --description "my repo dev shell" ~/src/repo
```

Pass `-f` to overwrite an existing `flake.nix`.

## Home Manager

The flake exports `homeModules.default` (also `homeManagerModules.default`), which installs tmt with zsh completions and writes `config.yaml`:

```nix
{
  inputs.tmt.url = "git+https://git.kwkaiser.io/kwkaiser/tmt";

  # in a home-manager module
  imports = [ inputs.tmt.homeModules.default ];

  programs.tmt = {
    enable = true;
    environment.TMT_BRANCH_PREFIX = "me/";
    settings.agent = "claude --dangerously-skip-permissions";
  };
}
```

`environment` is baked into the binary and applies only to variables unset at runtime. `tmuxPackage` defaults to `programs.tmux.package`. When the stylix home-manager module is enabled, tmt's colors and fzf pickers follow its palette; set `programs.tmt.stylix.enable = false` to opt out.

## Configuration

| Variable            | Default                               |
| ------------------- | ------------------------------------- |
| `TMT_ROOT`          | `~/tasks`                             |
| `TMT_BRANCH_PREFIX` | `u/kwkaiser/`                         |
| `TMT_CLONE`         | `node_modules .env .env.local .env.mcp` (copied into new worktrees) |
| `TMT_AGENT_ARGS`    | appended to the agent command        |
| `TMT_MUX`           | multiplexer backend (`tmux`, `herdr`, or `none` to disable) |
| `TMT_CONFIG`        | `$XDG_CONFIG_HOME/tmt/config.yaml`    |

Commands tmt starts in a session (the `__fill` step, the agent, and `tmt window` commands) re-export whichever of `TMT_ROOT`, `TMT_CONFIG`, `TMT_BRANCH_PREFIX`, `TMT_CLONE` and `TMT_MUX` are set, with `TMT_ROOT` and `TMT_CONFIG` made absolute, so they behave the same as the tmt that started them even when the multiplexer server has a different environment. `TMT_AGENT_ARGS` reaches only the `__fill` step, which bakes it into the agent's command, so tasks started from inside the agent don't inherit it.

### Agents

The task root window runs the command from `agent` in `config.yaml` (default `agent`), with the initial prompt as its last argument. tmt does not know which harness it starts: the command decides the harness, profile and model, and loads `.env`/`.env.mcp` itself. Before starting a session, tmt writes the task context to `AGENTS.md` and symlinks `CLAUDE.md` to it, merges each repo's `.mcp.json` into `<task>/.mcp.json`, and links each repo's `.agents/skills/<name>` (falling back to a legacy `.claude/skills/<name>`) into both `<task>/.agents/skills/<name>` and `<task>/.claude/skills/<name>`. Skill links are relative (`../../<repo>/.agents/skills/<name>`) so edits in a worktree show up immediately; read-only symlinked repos contribute too. Repos are scanned alphabetically and the first skill of a name wins, with a warning for the rest; existing files, directories and other symlinks in either skills directory are left alone, and links tmt made are pruned when their skill disappears. The task root is not a git repo, so none of this affects dirty checks. `tmt new` and `tmt open` take `--agent-args <args>` to append arguments to the agent command for that run (e.g. `--agent-args '--harness opencode --model opencode/big-pickle'`), replacing any inherited `TMT_AGENT_ARGS`.

```yaml
agent: agent
mux: true
```

Set `mux: false` to disable multiplexer integration and task status tracking.
