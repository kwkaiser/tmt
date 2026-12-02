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

### Driving tmt from another agent

Every lifecycle command can run without a TTY:

```sh
tmt new -d --prompt-file plan.md work auth api web   # create without attaching; the agent starts with the prompt
tmt open -d --prompt "continue" work-auth            # restart a stopped session with a new prompt
tmt ls --json -p                                     # tasks, repos, session up/down, agent status
tmt status -t work-auth blocked "need API keys"      # record running|blocked|finished for ls --json
tmt events -f --children --json                      # stream lifecycle events for tasks this one spawned
tmt wait -t work-auth --until finished,blocked       # block until a child reports
tmt send -t work-auth "rebase on main first"         # message a running agent
tmt done -y work-auth                                # exit 2 instead of prompting when work is unpushed
tmt gc -y                                            # clean up without confirming
tmt close -y
```

The prompt is passed to the agent command as its first argument and recorded under `## Initial prompt` in `CLAUDE.md`/`AGENTS.md`. Agent status starts as `creating`, becomes `running` once worktrees exist (or `blocked` if that fails), and is otherwise set with `tmt status`. A task created from inside another task's session (or with `TMT_TASK` set) records it as its `parent`.

### Events

Every state change tmt makes is appended to `$TMT_ROOT/.tmt/events.jsonl` as one JSON object per line (`v`, `seq`, `ts`, `type`, `topic`, `parent`, `source`, `data`):

```sh
tmt events                                               # everything retained
tmt events -f --children --type status.changed --json    # stream a parent's children, e.g. under a Claude Code Monitor
tmt events -f --since 1040 -t work-auth                  # resume after a sequence number
tmt wait -t work-auth --until finished,blocked --timeout 30m   # prints the matching event; exit 124 on timeout, 3 if the task is removed
tmt wait -t work-auth --until idle,waiting,exited    # or wait on the agent's activity
```

| Type | Data |
| --- | --- |
| `task.created` | `base`, `branch`, `session`, `dir`, `repos`, `has_prompt` |
| `task.ready`, `task.failed` | `worktrees` or `error` once `__fill` finishes |
| `repo.added` | `repo` |
| `status.changed` | `state`, `prev`, `message`; `auto` when set from a permission prompt |
| `session.opened`, `session.closed` | `cause` (`external`, `vanished`) when observed rather than done by tmt |
| `agent.activity` | `activity` (`working`, `idle`, `waiting`, `exited`), `prev`, `reason` |
| `commits.pushed` | `repo`, `branch`, `sha`, and `commits` or `first` |
| `pr.changed` | `repo`, `branch`, `state`, `prev` |
| `message.sent`, `message.delivered` | `id`, `from`, `via` (`context`, `stop_hook`, `inbox`) |
| `task.removed` | `forced`, or `cause: rollback` |
| `log.gap` | `requested`, `oldest`: `--since` predates what is retained |

`-f` without `--since` starts at the end of the log.

Events tmt doesn't cause itself (a session killed by hand, a `git push`, a PR merging, a task directory deleted) come from a reconciler that runs inside one `tmt events -f` or `tmt wait` at a time, elected by a lock in `$TMT_ROOT/.tmt/`. It checks sessions and remote branches every 5s and PR state every minute, and skips anything tmt already logged. `--type` takes a comma-separated list and a trailing `*` matches a prefix.

The log rotates into sealed segments and deletes the oldest when they pass `max_size` or `max_age`, on rotation and on `tmt gc`. Current state lives in `.tmt-status`, so pruning never loses it.

```yaml
events:
  segment_size: 4MiB
  max_size: 32MiB   # 0 disables the log
  max_age: 30d
```

### Messages

```sh
tmt send -t work-auth "also cover the signup form"   # queue a message; prompts the agent if it is idle
tmt send -t work-auth --file notes.md --no-nudge     # queue only
tmt inbox [--peek] [--json]                          # inside a task: read and acknowledge messages
```

Messages are files under `<task>/.tmt-inbox/`, logged as `message.sent` and `message.delivered`. They reach the agent through lifecycle hooks tmt writes into the task root (`.claude/settings.local.json` for claude, `.codex/hooks.json` for codex, merged with anything already there):

| Hook | Effect |
| --- | --- |
| `SessionStart` | activity `idle`; pending messages are added as context |
| `UserPromptSubmit` | activity `working`; pending messages are added as context |
| `PostToolUse` | activity `working`; pending messages are added as context mid-turn |
| `Notification` (claude), `PermissionRequest` (codex) | activity `waiting` on a permission or question prompt |
| `Stop` | pending messages continue the turn; otherwise activity `idle` |
| `SessionEnd` | activity `exited` |

Activity shows in `tmt ls --json` and as `agent.activity` events. A permission prompt also sets a `running` task to `blocked` with `auto: true` and restores it once the agent continues; a state set with `tmt status` is never overridden. `tmt send` only types into the terminal when the agent is `idle` and its session is up, and then only a fixed line that makes the next `UserPromptSubmit` hook deliver the message. A working agent gets it at its next tool call or when its turn ends; a waiting one once it continues; an exited one when its session starts again. The agent command runs with `TMT_TASK` and `TMT_DIR` set so hooks find the task from any directory, plus the [runtime configuration](#configuration) of the tmt that started it, and codex is started with `-c 'project_root_markers=[".tmt"]' --dangerously-bypass-hook-trust` so it loads the task root's hooks without a git repo or a `/hooks` review.

### User hooks

```yaml
hooks:
  - on: status.changed
    when: {state: [finished, blocked]}
    run: terminal-notifier -title "tmt $TMT_TOPIC" -message "$TMT_STATE: $TMT_MESSAGE"
  - on: [session.closed, task.failed]
    notify: true          # herdr notification, or a tmux message on every client
  - on: pr.changed
    when: {state: MERGED}
    run: tmt gc -y
```

`on` matches event types (a trailing `*` matches a prefix) and `when` matches `data` fields or `topic`/`parent`/`source`. The tmt process that records the event starts `run` detached with `sh -c` in the task directory, the event JSON on stdin and `TMT_EVENT`, `TMT_EVENT_TYPE`, `TMT_TOPIC`, `TMT_PARENT`, `TMT_STATE`, `TMT_ACTIVITY`, `TMT_MESSAGE`, `TMT_SEQ` and `TMT_DIR` in its environment. Output goes to `$TMT_ROOT/.tmt/hooks.log`. Events recorded from inside a hook don't trigger hooks again.

## Task dev shell

Repos whose `flake.nix` defines a `devShell` are combined into `<task>/.tmt-flake`, with every repo following the newest locked `nixpkgs`. The task `.envrc` loads it via `use flake`, refreshing `.tmt-flake/flake.lock` only when a repo's `flake.nix`/`flake.lock` is newer than it, repeats each repo's `dotenv`/`dotenv_if_exists` lines, and is `direnv allow`ed; the root agent window runs under `direnv exec`. Each allowed `.envrc` (task root and new worktrees) is warmed with a detached `direnv exec <dir> true` so the dev shell is cached before a shell opens. Conflicting tools resolve to a single version; open a repo's own window for its exact toolchain.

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
    settings = {
      agent = "claude";
      agents.claude = "ccpm";
      dirs."~/Documents/personal/website" = "codex";
    };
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
| `TMT_AGENT`         | `claude` (overrides `agent` in the config file) |
| `TMT_CLAUDE_COMMAND`| overrides `agents.claude` in the config file |
| `TMT_CONFIG`        | `$XDG_CONFIG_HOME/tmt/config.yaml`    |

Commands tmt starts in a session (the `__fill` step, the agent, and `tmt window` commands) re-export whichever of `TMT_ROOT`, `TMT_CONFIG`, `TMT_BRANCH_PREFIX`, `TMT_CLONE`, `TMT_AGENT`, `TMT_CLAUDE_COMMAND` and `TMT_MUX` are set, with `TMT_ROOT` and `TMT_CONFIG` made absolute, so they behave the same as the tmt that started them even when the multiplexer server has a different environment.

### Agents

The task root window runs a coding agent: `claude` (writes `CLAUDE.md` and `.mcp.json`, and links each repo's `.claude/skills/<name>` into `<task>/.claude/skills/<name>`) or `codex` (writes `AGENTS.md` and trusts the task in `$CODEX_HOME/config.toml`). Skill links are relative (`../../<repo>/.claude/skills/<name>`) so edits in a worktree show up immediately; read-only symlinked repos contribute too. Repos are scanned alphabetically and the first skill of a name wins, with a warning for the rest; existing files, directories and other symlinks in `<task>/.claude/skills` are left alone, and links tmt made are pruned when their skill disappears. The task root is not a git repo, so none of this affects dirty checks. Pick the default, override commands, and map bases to agents in `config.yaml`; the longest matching `dirs` prefix of a task's base wins.

```yaml
agent: claude
agents:
  claude: ccpm
  codex: codex --dangerously-bypass-approvals-and-sandbox
dirs:
  ~/Documents/personal/website: codex
```
