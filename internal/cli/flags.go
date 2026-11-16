package cli

import (
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func runFlags(cmd *cobra.Command) {
	fs := cmd.Flags()
	fs.String("rootfs", "", "root filesystem directory")
	fs.String("name", "", "container name")
	fs.String("hostname", "", "container hostname")
	fs.String("memory", "", "memory limit")
	fs.String("memory-swap", "", "memory+swap limit")
	fs.Float64("cpus", 0, "CPU quota")
	fs.Int64("cpu-shares", 0, "CPU shares")
	fs.Int64("pids-limit", 0, "process limit")
	fs.StringArray("mount", nil, "bind mount source:destination[:ro]")
	fs.StringArrayP("volume", "v", nil, "volume or bind mount source:destination[:ro]")
	fs.String("network", "", "user-defined network")
	fs.String("restart", "no", "restart policy")
	fs.String("health-cmd", "", "health check command")
	fs.Int("health-interval", 30, "health check interval seconds")
	fs.Int("health-timeout", 30, "health check timeout seconds")
	fs.Int("health-retries", 3, "health check retries")
	fs.Int("health-start-period", 0, "health check start period seconds")
	fs.Bool("no-healthcheck", false, "disable the health check")
	fs.StringArrayP("env", "e", nil, "environment variable")
	fs.String("user", "", "numeric uid[:gid]")
	fs.StringArray("cap-add", nil, "add capability")
	fs.StringArray("cap-drop", nil, "drop capability")
	fs.StringArray("security-opt", nil, "security option")
	fs.Int("oom-score-adj", 0, "OOM score adjustment")
	fs.StringArray("uidmap", nil, "uid mapping containerID:hostID:size")
	fs.StringArray("gidmap", nil, "gid mapping containerID:hostID:size")
	fs.String("cgroup-manager", "auto", "cgroup manager: auto, cgroupfs, systemd")
	fs.String("net", "none", "network mode: none, host, bridge")
	fs.StringArrayP("publish", "p", nil, "publish port [hostIP:]hostPort:containerPort[/udp]")
	fs.StringArray("dns", nil, "nameserver")
	fs.Bool("rootless", false, "use a user namespace")
	fs.BoolP("tty", "t", false, "allocate a pty")
	fs.BoolP("interactive", "i", false, "attach stdin")
	fs.BoolP("detach", "d", false, "run in background")
	fs.Bool("rm", false, "remove the foreground container when it exits")
	fs.Bool("read-only", false, "read-only rootfs")
	fs.Int("stop-timeout", 10, "graceful stop seconds")
	hiddenAliases(fs, "volume", "env", "publish", "tty", "interactive", "detach")
}

func psFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("all", "a", false, "show stopped containers")
	hiddenAliases(cmd.Flags(), "all")
}

func logsFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("follow", "f", false, "follow output")
	hiddenAliases(cmd.Flags(), "follow")
}

func inspectFlags(cmd *cobra.Command) {
	cmd.Flags().StringP("format", "f", "", "Go template for selected output")
	hiddenAliases(cmd.Flags(), "format")
}

func stopFlags(cmd *cobra.Command) {
	cmd.Flags().IntP("time", "t", 0, "seconds to wait before killing")
	hiddenAliases(cmd.Flags(), "time")
}

func killFlags(cmd *cobra.Command) {
	cmd.Flags().StringP("signal", "s", "KILL", "signal")
	hiddenAliases(cmd.Flags(), "signal")
}

func rmFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("force", "f", false, "stop a running container first")
	hiddenAliases(cmd.Flags(), "force")
}

func attachFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("stdin", "i", false, "forward stdin")
	hiddenAliases(cmd.Flags(), "stdin")
}

func execFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("interactive", "i", false, "attach stdin")
	cmd.Flags().BoolP("tty", "t", false, "allocate a pty")
	hiddenAliases(cmd.Flags(), "interactive", "tty")
}

func pullFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("force", "f", false, "force re-pull")
	hiddenAliases(cmd.Flags(), "force")
}

func rmiFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("force", "f", false, "ignore missing images")
	hiddenAliases(cmd.Flags(), "force")
}

func imagePruneFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("all", "a", false, "remove unused images as well")
	hiddenAliases(cmd.Flags(), "all")
}

func volumeRmFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("force", "f", false, "ignore missing volumes")
	hiddenAliases(cmd.Flags(), "force")
}

func networkCreateFlags(cmd *cobra.Command) {
	cmd.Flags().StringArray("dns", nil, "DNS server")
}

func networkRmFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP("force", "f", false, "ignore missing networks")
	hiddenAliases(cmd.Flags(), "force")
}

func statsFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("no-stream", false, "print one sample and exit")
}

func eventsFlags(cmd *cobra.Command) {
	cmd.Flags().String("since", "", "show events after this duration or timestamp")
	cmd.Flags().String("until", "", "show events before this duration or timestamp")
	cmd.Flags().BoolP("follow", "f", false, "follow events")
	hiddenAliases(cmd.Flags(), "follow")
}

func generateSystemdFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("name", false, "use the container name in ExecStart")
	cmd.Flags().Bool("files", false, "write unit files instead of printing them")
}

// hiddenAliases keeps the old stdlib-flag spellings such as --i and --f working
// while the public flags use Cobra's long-name/shorthand pairs.
func hiddenAliases(fs *pflag.FlagSet, names ...string) {
	for _, name := range names {
		main := fs.Lookup(name)
		if main == nil || main.Shorthand == "" {
			continue
		}
		short := main.Shorthand
		if fs.Lookup(short) != nil {
			continue
		}
		switch main.Value.Type() {
		case "bool":
			fs.Bool(short, false, "")
		case "int":
			fs.Int(short, 0, "")
		case "int64":
			fs.Int64(short, 0, "")
		case "float64":
			fs.Float64(short, 0, "")
		case "stringArray":
			fs.StringArray(short, nil, "")
		default:
			fs.String(short, "", "")
		}
		_ = fs.MarkHidden(short)
	}
}
