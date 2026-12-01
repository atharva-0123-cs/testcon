package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type exitCodeError struct {
	code int
}

func (e *exitCodeError) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

func runCLI(args []string) int {
	root := newRootCommand()
	root.SetArgs(args)
	root.SetIn(os.Stdin)
	root.SetOut(os.Stdout)
	root.SetErr(os.Stderr)

	err := root.Execute()
	if err == nil {
		return 0
	}
	var exit *exitCodeError
	if errors.As(err, &exit) {
		return exit.code
	}
	fmt.Fprintf(os.Stderr, "pika: %v\n", err)
	if strings.Contains(err.Error(), "unknown command") {
		fmt.Fprintln(os.Stderr)
		usage(os.Stderr)
	}
	return 2
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "pika",
		Short:         "a small container engine",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			usage(cmd.ErrOrStderr())
			return &exitCodeError{code: 2}
		},
	}
	root.CompletionOptions.DisableDefaultCmd = true

	root.AddCommand(
		flagCommand("run", "Run a command in a new container", runFlags, cmdRun),
		flagCommand("create", "Create but do not start a container", runFlags, cmdCreate),
		leafCommand("start", "Start one or more containers", cmdStart),
		leafCommand("restart", "Restart one or more containers", cmdRestart),
		flagCommand("ps", "List containers", psFlags, cmdPS, "list"),
		flagCommand("logs", "Fetch the logs of one or more containers", logsFlags, cmdLogs),
		flagCommand("attach", "Attach to a running container", attachFlags, cmdAttach),
		flagCommand("inspect", "Display the configuration of a container", inspectFlags, cmdInspect),
		flagCommand("stop", "Stop one or more containers", stopFlags, cmdStop),
		flagCommand("kill", "Kill one or more running containers with a specific signal", killFlags, cmdKill),
		flagCommand("rm", "Remove one or more containers", rmFlags, cmdRm, "remove"),
		flagCommand("exec", "Run a process in a running container", execFlags, cmdExec),
		flagCommand("pull", "Pull an image from a registry", pullFlags, cmdPull),
		leafCommand("images", "List images in local storage", cmdImages),
		flagCommand("rmi", "Remove one or more images from local storage", rmiFlags, cmdRmi),
		leafCommand("import", "Import a tarball to create a filesystem image", cmdImport),
		flagCommand("stats", "Display a live stream of container resource usage statistics", statsFlags, cmdStats),
		flagCommand("events", "Read container events", eventsFlags, cmdEvents),
		containerCommand(),
		imageCommand(),
		volumeCommand(),
		networkCommand(),
		generateCommand(),
		superviseCommand(),
		versionCommand(),
	)
	return root
}

func leafCommand(use, short string, fn func([]string) int, aliases ...string) *cobra.Command {
	return flagCommand(use, short, nil, fn, aliases...)
}

func flagCommand(use, short string, register func(*cobra.Command), fn func([]string) int, aliases ...string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Aliases: aliases,
		Args:    cobra.ArbitraryArgs,
	}
	if register != nil {
		register(cmd)
	}
	cmd.Flags().SetInterspersed(false)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return commandRunE(fn)(cmd, append(flagArgs(cmd), args...))
	}
	return cmd
}

func flagArgs(cmd *cobra.Command) []string {
	var out []string
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if slice, ok := f.Value.(pflag.SliceValue); ok {
			for _, value := range slice.GetSlice() {
				out = append(out, "--"+f.Name+"="+value)
			}
			return
		}
		out = append(out, "--"+f.Name+"="+f.Value.String())
	})
	if len(out) == 0 {
		return nil
	}
	return append(out, "--")
}

func commandRunE(fn func([]string) int) func(*cobra.Command, []string) error {
	return func(_ *cobra.Command, args []string) error {
		if code := fn(args); code != 0 {
			return &exitCodeError{code: code}
		}
		return nil
	}
}

func containerCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "container",
		Short: "Manage containers",
		Args:  cobra.ArbitraryArgs,
		RunE:  commandRunE(cmdContainer),
	}
	cmd.AddCommand(
		flagCommand("run", "Run a command in a new container", runFlags, cmdRun),
		flagCommand("create", "Create but do not start a container", runFlags, cmdCreate),
		flagCommand("ps", "List containers", psFlags, cmdPS, "ls", "list"),
		flagCommand("inspect", "Display the configuration of a container", inspectFlags, cmdInspect),
		leafCommand("start", "Start one or more containers", cmdStart),
		leafCommand("restart", "Restart one or more containers", cmdRestart),
		flagCommand("stop", "Stop one or more containers", stopFlags, cmdStop),
		flagCommand("kill", "Kill one or more running containers with a specific signal", killFlags, cmdKill),
		flagCommand("rm", "Remove one or more containers", rmFlags, cmdRm, "remove"),
		flagCommand("logs", "Fetch the logs of one or more containers", logsFlags, cmdLogs),
		flagCommand("exec", "Run a process in a running container", execFlags, cmdExec),
		flagCommand("attach", "Attach to a running container", attachFlags, cmdAttach),
		flagCommand("stats", "Display a live stream of container resource usage statistics", statsFlags, cmdStats),
	)
	return cmd
}

func imageCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "image",
		Short: "Manage images",
		Args:  cobra.ArbitraryArgs,
		RunE:  commandRunE(cmdImage),
	}
	cmd.AddCommand(
		leafCommand("list", "List images in local storage", cmdImages, "ls"),
		leafCommand("inspect", "Display the configuration of an image", cmdImageInspect),
		flagCommand("pull", "Pull an image from a registry", pullFlags, cmdPull),
		flagCommand("rm", "Remove one or more images from local storage", rmiFlags, cmdRmi, "remove"),
		flagCommand("prune", "Remove unused images", imagePruneFlags, cmdImagePrune),
		leafCommand("import", "Import a tarball to create a filesystem image", cmdImport),
	)
	return cmd
}

func volumeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "volume",
		Short: "Manage volumes",
		Args:  cobra.ArbitraryArgs,
		RunE:  commandRunE(cmdVolume),
	}
	cmd.AddCommand(
		leafCommand("create", "Create a volume", cmdVolumeCreate),
		leafCommand("ls", "List volumes", cmdVolumeList, "list"),
		leafCommand("inspect", "Display the configuration of a volume", cmdVolumeInspect),
		flagCommand("rm", "Remove one or more volumes", volumeRmFlags, cmdVolumeRm, "remove"),
	)
	return cmd
}

func networkCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "network",
		Short: "Manage networks",
		Args:  cobra.ArbitraryArgs,
		RunE:  commandRunE(cmdNetwork),
	}
	cmd.AddCommand(
		flagCommand("create", "Create a network", networkCreateFlags, cmdNetworkCreate),
		leafCommand("ls", "List networks", cmdNetworkList, "list"),
		leafCommand("inspect", "Display the configuration of a network", cmdNetworkInspect),
		flagCommand("rm", "Remove one or more networks", networkRmFlags, cmdNetworkRm, "remove"),
	)
	return cmd
}

func generateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "generate",
		Short: "Generate structured data",
		Args:  cobra.ArbitraryArgs,
		RunE:  commandRunE(cmdGenerate),
	}
	cmd.AddCommand(
		flagCommand("systemd", "Generate systemd units for containers", generateSystemdFlags, cmdGenerateSystemd),
	)
	return cmd
}

func superviseCommand() *cobra.Command {
	cmd := leafCommand("__supervise", "", cmdSupervise)
	cmd.Hidden = true
	return cmd
}

func versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Display the Pika version",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), "pika version", Version)
			return nil
		},
	}
}
