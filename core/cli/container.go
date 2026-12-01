package cli

import (
	"fmt"
	"io"
	"os"
)

// cmdContainer dispatches the noun-first container command group.
func cmdContainer(args []string) int {
	if len(args) == 0 {
		containerUsage(os.Stdout)
		fmt.Fprintln(os.Stderr, "Error: missing command 'pika container COMMAND'")
		return 2
	}
	switch args[0] {
	case "run":
		return cmdRun(args[1:])
	case "create":
		return cmdCreate(args[1:])
	case "ps", "ls", "list":
		return cmdPS(args[1:])
	case "inspect":
		return cmdInspect(args[1:])
	case "start":
		return cmdStart(args[1:])
	case "restart":
		return cmdRestart(args[1:])
	case "stop":
		return cmdStop(args[1:])
	case "kill":
		return cmdKill(args[1:])
	case "rm", "remove":
		return cmdRm(args[1:])
	case "logs":
		return cmdLogs(args[1:])
	case "exec":
		return cmdExec(args[1:])
	case "attach":
		return cmdAttach(args[1:])
	case "stats":
		return cmdStats(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "pika: unknown container command %q\n\n", args[0])
		containerUsage(os.Stderr)
		return 2
	}
}

func containerUsage(w io.Writer) {
	fmt.Fprint(w, `Manage containers

Description:
  Manage containers

Usage:
  pika container [command]

Available Commands:
  attach      Attach to a running container
  create      Create but do not start a container
  exec        Run a process in a running container
  inspect     Display the configuration of a container
  kill        Kill one or more running containers with a specific signal
  list        List containers
  logs        Fetch the logs of one or more containers
  ps          List containers
  restart     Restart one or more containers
  rm          Remove one or more containers
  run         Run a command in a new container
  start       Start one or more containers
  stats       Display a live stream of container resource usage statistics
  stop        Stop one or more containers
`)
}
