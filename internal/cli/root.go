package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"git.kwkaiser.io/kwkaiser/tmt/internal/tmt"
)

var version = "dev"

const usage = `usage:
  tmt new [-B branch] <base> <topic> [repo...]
  tmt init [-f] [--description text] [dir]
  tmt add [-t topic] <repo...>
  tmt ls [--json]
  tmt fresh [base]
  tmt rm [-f] [-y] [topic]

base is a directory or zoxide query; tasks live under $TMT_ROOT/<base name>/<base name>-<topic>
`

var errUsage = errors.New("usage")

type app interface {
	New(ctx context.Context, o tmt.NewOptions) error
	Init(ctx context.Context, o tmt.InitOptions) error
	Refresh(ctx context.Context, topic string) error
	Add(ctx context.Context, topic string, repos []string) error
	Ls(ctx context.Context, o tmt.LsOptions) error
	Fresh(ctx context.Context, query string) error
	Rm(ctx context.Context, o tmt.RmOptions) error
	Complete(ctx context.Context, kind, arg string) error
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

	var branch string
	newCmd := sub("new [-B branch] <base> <topic> [repo...]", "create a task with worktrees for the given repos", 2, -1,
		func(ctx context.Context, a app, args []string) error {
			return a.New(ctx, tmt.NewOptions{Base: args[0], Topic: args[1], Branch: branch, Repos: args[2:]})
		})
	newCmd.Flags().StringVarP(&branch, "branch", "B", "", "branch name")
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

	var ls tmt.LsOptions
	lsCmd := sub("ls [--json]", "list tasks, worktrees and git state", 0, 0,
		func(ctx context.Context, a app, _ []string) error { return a.Ls(ctx, ls) })
	lsCmd.Flags().BoolVar(&ls.JSON, "json", false, "print tasks as JSON")
	root.AddCommand(lsCmd)

	root.AddCommand(sub("fresh [base]", "fetch and fast-forward the default branch of every repo in a base", 0, 1,
		func(ctx context.Context, a app, args []string) error { return a.Fresh(ctx, arg(args, 0)) }))

	var rm tmt.RmOptions
	rmCmd := sub("rm [-f] [-y] [topic]", "remove a task and its worktrees", 0, 1,
		func(ctx context.Context, a app, args []string) error {
			o := rm
			o.Topic = arg(args, 0)
			return a.Rm(ctx, o)
		})
	rmCmd.Flags().BoolVarP(&rm.Force, "force", "f", false, "remove even with uncommitted or unpushed work")
	rmCmd.Flags().BoolVarP(&rm.Yes, "yes", "y", false, "never prompt; refuse instead of offering to force")
	root.AddCommand(rmCmd)

	devshellCmd := sub("__devshell [topic]", "", 0, 1,
		func(ctx context.Context, a app, args []string) error { return a.Refresh(ctx, arg(args, 0)) })
	devshellCmd.Hidden = true
	root.AddCommand(devshellCmd)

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
