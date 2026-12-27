// Command neoharness works with many agent sessions at once, in the terminal:
// a workspace per folder and its sessions.
package main

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"
)

func main() {
	// An invalid invocation exits 2. Once a handler runs, its errors exit 1.
	exitCode := 2
	root := cliCommand("neoharness", "Work with many agent sessions in the terminal", cmdTUI)
	root.Long = `Run neoharness with no arguments to open this folder's project.
It starts the server if needed.

Projects and their sessions live in ~/.neoharness/. The server log is ~/.neoharness/server.log.`
	root.Args = cobra.NoArgs
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentPreRun = func(*cobra.Command, []string) { exitCode = 1 }

	do := &cobra.Command{
		Use:   "do <action> [KEY=VALUE...]",
		Short: "Run an action from this folder's project",
		RunE:  func(_ *cobra.Command, args []string) error { return cmdDo(args) },
	}
	// Once the action name is given, pass its arguments through to the action parser.
	do.Flags().SetInterspersed(false)

	var asJSON bool
	events := cliCommand("events", "Stream session and turn events, one per line", func() error {
		return cmdEvents(asJSON)
	})
	events.Flags().BoolVar(&asJSON, "json", false, "Write each event as JSON")

	server := &cobra.Command{
		Use:   "server",
		Short: "Manage the background server",
		Long: `Manage the background server.

Set NEOHARNESS_LOG_LEVEL to debug, info, warn or error before starting or
restarting the server. The default is error.`,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errors.New("choose a server command; run neoharness server --help")
			}
			return fmt.Errorf("unknown server command %q; run neoharness server --help", args[0])
		},
	}
	server.AddCommand(
		cliCommand("start", "Start the server in the background", cmdServerStart),
		cliCommand("stop", "Stop the running turns and the server", cmdServerStop),
		cliCommand("restart", "Stop the server and start a new one", cmdServerRestart),
		cliCommand("status", "Show the process ID, uptime, running turns and version", cmdServerStatus),
		cliCommand("serve", "Run the server in this terminal", serveServer),
	)
	root.AddCommand(
		cliCommand("ls", "List all projects and sessions without starting the server", cmdLs),
		do,
		cliCommand("actions", "List the actions and their arguments", cmdActions),
		events,
		server,
		&cobra.Command{
			Use:   "version",
			Short: "Show the commit neoharness was built from",
			Run: func(cmd *cobra.Command, _ []string) {
				fmt.Fprintln(cmd.OutOrStdout(), cmp.Or(version(), "unknown"))
			},
		},
	)
	if cmd, err := root.ExecuteC(); err != nil {
		if cmd.Name() == "serve" && exitCode == 1 {
			slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil)).Error("server did not start", "error", err)
		} else {
			fmt.Fprintln(cmd.ErrOrStderr(), "neoharness: "+err.Error())
		}
		if exitCode == 2 {
			fmt.Fprint(cmd.ErrOrStderr(), cmd.UsageString())
		}
		os.Exit(exitCode)
	}
}

func cliCommand(use, short string, run func() error) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE:  func(*cobra.Command, []string) error { return run() },
	}
}
