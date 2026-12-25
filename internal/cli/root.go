package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

var version = "dev"

const usage = `usage:
  tmt create
  tmt new [-d] [-B branch] [--agent-args args] [--prompt text | --prompt-file path] <base> <topic> [repo...]
  tmt init [-f] [--description text] [dir]
  tmt add [-t topic] <repo...>
  tmt open [-d] [--agent-args args] [--prompt text | --prompt-file path] [topic]
  tmt ls [-p] [--json]
  tmt fresh [base]
  tmt done [-f] [-y] [topic]
  tmt close [-y]
  tmt gc [-y]
  tmt pick
  tmt switch
  tmt window [-s session] [-C dir] <name> [-- command...]

base is a directory or zoxide query; tasks live under $TMT_ROOT/<base name>/<base name>-<topic>
--agent-args are appended to the agent command for this run
`

var errUsage = errors.New("usage")

type app interface {
	New(ctx context.Context, o tmt.NewOptions) error
	Init(ctx context.Context, o tmt.InitOptions) error
	Refresh(ctx context.Context, topic string) error
	Add(ctx context.Context, topic string, repos []string) error
	Open(ctx context.Context, o tmt.OpenOptions) error
	Ls(ctx context.Context, o tmt.LsOptions) error
	Fresh(ctx context.Context, query string) error
	Done(ctx context.Context, o tmt.DoneOptions) error
	Fork(ctx context.Context, o tmt.ForkOptions) (tmt.Task, error)
	Close(ctx context.Context, yes bool) error
	GC(ctx context.Context, yes bool) error
	Pick(ctx context.Context) error
	Switch(ctx context.Context) error
	Window(ctx context.Context, o tmt.WindowOptions) error
	Create(ctx context.Context) error
	Fill(ctx context.Context, topic string, repos []string) (string, error)
	AgentWorktree(ctx context.Context, in io.Reader, out io.Writer) error
	AgentStart(ctx context.Context, in io.Reader, out io.Writer) error
	AgentStop(ctx context.Context, in io.Reader) error
	Follow(ctx context.Context, path string) error
	Preview(ctx context.Context, kind, dir, name string) error
	Complete(ctx context.Context, kind, arg string) error
}

var execShell = func(command string) error {
	return syscall.Exec("/bin/sh", []string{"sh", "-c", "clear && " + command}, os.Environ())
}

type factory func() (app, func() error, error)

type action func(ctx context.Context, a app, args []string) error

func argsBetween(min, max int, use string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) < min || (max >= 0 && len(args) > max) {
			return fmt.Errorf("usage: tmt %s", use)
		}
		return nil
	}
}

func arg(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}

var setenv = os.Setenv

type agentFlags struct {
	args string
}

func (f *agentFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.args, "agent-args", "", "extra arguments appended to the agent command for this run")
	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("agent-args") {
			if err := setenv("TMT_AGENT_ARGS", f.args); err != nil {
				return err
			}
		}
		return run(cmd, args)
	}
}

type promptFlags struct {
	text  string
	file  string
	stdin io.Reader
}

func (p *promptFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&p.text, "prompt", "", "initial instruction for the task agent")
	cmd.Flags().StringVar(&p.file, "prompt-file", "", "read the initial instruction from a file, or - for stdin")
	cmd.MarkFlagsMutuallyExclusive("prompt", "prompt-file")
	cmd.PreRun = func(cmd *cobra.Command, _ []string) { p.stdin = cmd.InOrStdin() }
}

func (p *promptFlags) read() (string, error) {
	var data []byte
	var err error
	switch p.file {
	case "":
		return strings.TrimSpace(p.text), nil
	case "-":
		data, err = io.ReadAll(p.stdin)
	default:
		data, err = os.ReadFile(p.file)
	}
	if err != nil {
		return "", fmt.Errorf("read prompt: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

func newRootCmd(build factory) *cobra.Command {
	with := func(f action) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) (err error) {
			a, cleanup, err := build()
			if err != nil {
				return err
			}
			if cleanup != nil {
				defer func() {
					if cerr := cleanup(); err == nil {
						err = cerr
					}
				}()
			}
			return f(cmd.Context(), a, args)
		}
	}

	sub := func(use, short string, min, max int, f action) *cobra.Command {
		return &cobra.Command{
			Use:   use,
			Short: short,
			Args:  argsBetween(min, max, use),
			RunE:  with(f),
		}
	}

	root := &cobra.Command{
		Use:               "tmt",
		Short:             "manage multi-repo worktree tasks",
		Version:           version,
		SilenceUsage:      true,
		SilenceErrors:     true,
		Args:              cobra.ArbitraryArgs,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprint(cmd.ErrOrStderr(), usage)
			return errUsage
		},
	}
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		fmt.Fprint(cmd.OutOrStdout(), usage)
	})

	root.AddCommand(sub("create", "interactively pick a base, topic and repos for a new task", 0, 0,
		func(ctx context.Context, a app, _ []string) error { return a.Create(ctx) }))

	var branch string
	var newDetach bool
	var newPrompt promptFlags
	var newAgent agentFlags
	newCmd := sub("new [-d] [-B branch] [--agent-args args] [--prompt text | --prompt-file path] <base> <topic> [repo...]", "create a task with worktrees for the given repos", 2, -1,
		func(ctx context.Context, a app, args []string) error {
			prompt, err := newPrompt.read()
			if err != nil {
				return err
			}
			return a.New(ctx, tmt.NewOptions{Base: args[0], Topic: args[1], Branch: branch, Repos: args[2:], Prompt: prompt, Detach: newDetach})
		})
	newCmd.Flags().StringVarP(&branch, "branch", "B", "", "branch name")
	newCmd.Flags().BoolVarP(&newDetach, "detach", "d", false, "create the session without attaching to it")
	newPrompt.register(newCmd)
	newAgent.register(newCmd)
	root.AddCommand(newCmd)

	var initForce bool
	var initDescription string
	initCmd := sub("init [-f] [--description text] [dir]", "write the standard flake.nix template into a directory", 0, 1,
		func(ctx context.Context, a app, args []string) error {
			return a.Init(ctx, tmt.InitOptions{Dir: arg(args, 0), Description: initDescription, Force: initForce})
		})
	initCmd.Flags().StringVar(&initDescription, "description", "", "flake description")
	initCmd.Flags().BoolVarP(&initForce, "force", "f", false, "overwrite an existing flake.nix")
	root.AddCommand(initCmd)

	var addTopic string
	addCmd := sub("add [-t topic] <repo...>", "turn repos in a task into worktrees", 1, -1,
		func(ctx context.Context, a app, args []string) error { return a.Add(ctx, addTopic, args) })
	addCmd.Flags().StringVarP(&addTopic, "topic", "t", "", "task topic")
	root.AddCommand(addCmd)

	var openDetach bool
	var openPrompt promptFlags
	var openAgent agentFlags
	openCmd := sub("open [-d] [--agent-args args] [--prompt text | --prompt-file path] [topic]", "open the session for a task", 0, 1,
		func(ctx context.Context, a app, args []string) error {
			prompt, err := openPrompt.read()
			if err != nil {
				return err
			}
			return a.Open(ctx, tmt.OpenOptions{Topic: arg(args, 0), Prompt: prompt, Detach: openDetach})
		})
	openCmd.Flags().BoolVarP(&openDetach, "detach", "d", false, "start the session without attaching to it")
	openPrompt.register(openCmd)
	openAgent.register(openCmd)
	root.AddCommand(openCmd)

	var ls tmt.LsOptions
	lsCmd := sub("ls [-p] [--json]", "list tasks and worktree status", 0, 0,
		func(ctx context.Context, a app, _ []string) error { return a.Ls(ctx, ls) })
	lsCmd.Flags().BoolVarP(&ls.PR, "pr", "p", false, "include PR state")
	lsCmd.Flags().BoolVar(&ls.JSON, "json", false, "print tasks as JSON")
	root.AddCommand(lsCmd)

	root.AddCommand(sub("fresh [base]", "fetch and fast-forward the default branch of every repo in a base", 0, 1,
		func(ctx context.Context, a app, args []string) error { return a.Fresh(ctx, arg(args, 0)) }))

	var done tmt.DoneOptions
	doneCmd := sub("done [-f] [-y] [topic]", "remove a task and its worktrees", 0, 1,
		func(ctx context.Context, a app, args []string) error {
			o := done
			o.Topic = arg(args, 0)
			return a.Done(ctx, o)
		})
	doneCmd.Flags().BoolVarP(&done.Force, "force", "f", false, "remove even with uncommitted or unpushed work")
	doneCmd.Flags().BoolVarP(&done.Yes, "yes", "y", false, "never prompt; refuse instead of offering to force")
	root.AddCommand(doneCmd)

	var closeYes bool
	closeCmd := sub("close [-y]", "close the current session, running tmt done if it belongs to a task", 0, 0,
		func(ctx context.Context, a app, _ []string) error { return a.Close(ctx, closeYes) })
	closeCmd.Flags().BoolVarP(&closeYes, "yes", "y", false, "never prompt; refuse instead of offering to force")
	root.AddCommand(closeCmd)

	var gcYes bool
	gcCmd := sub("gc [-y]", "remove tasks whose PRs are merged or closed", 0, 0,
		func(ctx context.Context, a app, _ []string) error { return a.GC(ctx, gcYes) })
	gcCmd.Flags().BoolVarP(&gcYes, "yes", "y", false, "remove without confirming")
	root.AddCommand(gcCmd)
	root.AddCommand(sub("pick", "pick a repo in the current task, or a task", 0, 0,
		func(ctx context.Context, a app, _ []string) error { return a.Pick(ctx) }))
	root.AddCommand(sub("switch", "pick any task and open its session", 0, 0,
		func(ctx context.Context, a app, _ []string) error { return a.Switch(ctx) }))

	var window tmt.WindowOptions
	windowCmd := sub("window [-s session] [-C dir] <name> [-- command...]", "focus or open a named window, optionally running a command in it", 1, -1,
		func(ctx context.Context, a app, args []string) error {
			o := window
			o.Name = args[0]
			o.Command = args[1:]
			return a.Window(ctx, o)
		})
	windowCmd.Flags().StringVarP(&window.Session, "session", "s", "", "session name or herdr workspace id (default: current)")
	windowCmd.Flags().StringVarP(&window.Dir, "dir", "C", "", "directory for a new window or pane (default: working directory)")
	root.AddCommand(windowCmd)

	fillCmd := sub("__fill <topic> [repo...]", "", 1, -1,
		func(ctx context.Context, a app, args []string) error {
			command, err := a.Fill(ctx, args[0], args[1:])
			if err != nil {
				return err
			}
			return execShell(command)
		})
	fillCmd.Hidden = true
	fillCmd.Aliases = []string{"_fill"}
	fillCmd.DisableFlagParsing = true
	root.AddCommand(fillCmd)

	devshellCmd := sub("__devshell [topic]", "", 0, 1,
		func(ctx context.Context, a app, args []string) error { return a.Refresh(ctx, arg(args, 0)) })
	devshellCmd.Hidden = true
	root.AddCommand(devshellCmd)

	worktreeCmd := &cobra.Command{
		Use:    "__worktree",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return with(func(ctx context.Context, a app, _ []string) error {
				return a.AgentWorktree(ctx, cmd.InOrStdin(), cmd.OutOrStdout())
			})(cmd, args)
		},
	}
	root.AddCommand(worktreeCmd)

	subagentCmd := &cobra.Command{
		Use:       "__subagent <start|stop>",
		Hidden:    true,
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{"start", "stop"},
		RunE: func(cmd *cobra.Command, args []string) error {
			err := with(func(ctx context.Context, a app, args []string) error {
				if args[0] == "start" {
					return a.AgentStart(ctx, cmd.InOrStdin(), cmd.OutOrStdout())
				}
				return a.AgentStop(ctx, cmd.InOrStdin())
			})(cmd, args)
			if err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "tmt: %v\n", err)
			}
			return nil
		},
	}
	root.AddCommand(subagentCmd)

	followCmd := sub("__follow <transcript>", "", 1, 1,
		func(ctx context.Context, a app, args []string) error { return a.Follow(ctx, args[0]) })
	followCmd.Hidden = true
	root.AddCommand(followCmd)

	var forkDir string
	forkCmd := &cobra.Command{
		Use:    "__fork [--dir dir] [topic]",
		Hidden: true,
		Args:   argsBetween(0, 1, "__fork [topic]"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return with(func(ctx context.Context, a app, _ []string) error {
				t, err := a.Fork(ctx, tmt.ForkOptions{Dir: forkDir, Topic: arg(args, 0)})
				if err != nil {
					return err
				}
				out := struct {
					Dir   string `json:"dir"`
					Topic string `json:"topic"`
				}{Dir: t.Dir, Topic: t.Topic}
				return json.NewEncoder(cmd.OutOrStdout()).Encode(out)
			})(cmd, args)
		},
	}
	forkCmd.Flags().StringVar(&forkDir, "dir", "", "directory inside the task to fork")
	root.AddCommand(forkCmd)

	previewCmd := sub("__preview <kind> <dir> [name]", "", 2, 3,
		func(ctx context.Context, a app, args []string) error {
			return a.Preview(ctx, args[0], args[1], arg(args, 2))
		})
	previewCmd.Hidden = true
	previewCmd.Aliases = []string{"_preview"}
	previewCmd.DisableFlagParsing = true
	root.AddCommand(previewCmd)

	completeCmd := sub("__candidates <kind> [arg]", "", 1, 2,
		func(ctx context.Context, a app, args []string) error {
			return a.Complete(ctx, args[0], arg(args, 1))
		})
	completeCmd.Hidden = true
	completeCmd.Aliases = []string{"_complete"}
	completeCmd.DisableFlagParsing = true
	root.AddCommand(completeCmd)

	return root
}

func run(ctx context.Context, cmd *cobra.Command, args []string, stderr io.Writer) int {
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(ctx)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 1
	}
	fmt.Fprintf(stderr, "tmt: %v\n", err)
	if errors.Is(err, tmt.ErrUnsafe) {
		return 2
	}
	return 1
}

func Execute() int {
	if err := applyBundled(bundledPath, bundledEnv, os.Getenv, os.LookupEnv, os.Setenv); err != nil {
		fmt.Fprintf(os.Stderr, "tmt: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, newRootCmd(newApp), os.Args[1:], os.Stderr)
}
