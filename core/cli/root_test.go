package cli

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"
)

func TestRootCommandRoutesAliases(t *testing.T) {
	root := newRootCommand()
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "ps"},
		{[]string{"remove"}, "rm"},
		{[]string{"container", "ls"}, "ps"},
		{[]string{"container", "list"}, "ps"},
		{[]string{"container", "remove"}, "rm"},
		{[]string{"image", "ls"}, "list"},
		{[]string{"image", "remove"}, "rm"},
		{[]string{"volume", "list"}, "ls"},
		{[]string{"network", "list"}, "ls"},
	}
	for _, tt := range tests {
		t.Run(tt.args[0]+"/"+tt.args[len(tt.args)-1], func(t *testing.T) {
			cmd, _, err := root.Find(tt.args)
			if err != nil {
				t.Fatalf("find %v: %v", tt.args, err)
			}
			if cmd.Name() != tt.want {
				t.Fatalf("find %v = %q, want %q", tt.args, cmd.Name(), tt.want)
			}
		})
	}
}

func TestRootCommandIncludesImplementedCommands(t *testing.T) {
	root := newRootCommand()
	for _, name := range []string{
		"run", "create", "start", "restart", "ps", "logs", "attach", "inspect",
		"stop", "kill", "rm", "exec", "pull", "images", "rmi", "import",
		"volume", "network", "stats", "events", "generate", "image",
		"container", "version",
	} {
		if _, _, err := root.Find([]string{name}); err != nil {
			t.Errorf("missing command %q: %v", name, err)
		}
	}
}

func TestSuperviseCommandIsHidden(t *testing.T) {
	root := newRootCommand()
	cmd, _, err := root.Find([]string{"__supervise"})
	if err != nil {
		t.Fatalf("find __supervise: %v", err)
	}
	if !cmd.Hidden {
		t.Fatal("__supervise is not hidden")
	}
}

func TestCommandRunEPropagatesExitCode(t *testing.T) {
	err := commandRunE(func([]string) int { return 7 })(nil, nil)
	var exit *exitCodeError
	if !errors.As(err, &exit) {
		t.Fatalf("error = %v, want exitCodeError", err)
	}
	if exit.code != 7 {
		t.Fatalf("exit code = %d, want 7", exit.code)
	}
	if err := commandRunE(func([]string) int { return 0 })(nil, nil); err != nil {
		t.Fatalf("success returned error: %v", err)
	}
}

func TestHelpCommandAvailable(t *testing.T) {
	root := newRootCommand()
	root.InitDefaultHelpCmd()
	if _, _, err := root.Find([]string{"help"}); err != nil {
		t.Fatalf("help command missing: %v", err)
	}
	var found bool
	for _, cmd := range root.Commands() {
		if cmd == root {
			t.Fatal("root lists itself as a subcommand")
		}
		if cmd.Name() == "help" {
			found = true
		}
	}
	if !found {
		t.Fatal("help command not attached")
	}
}

func TestFlagArgsLeavesUnchangedFlagsAlone(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().BoolP("all", "a", false, "")
	cmd.Flags().SetInterspersed(false)
	if err := cmd.Flags().Parse([]string{"volume"}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := flagArgs(cmd); got != nil {
		t.Fatalf("flagArgs = %v, want nil", got)
	}
}

func TestFlagArgsCanonicalizesParsedFlags(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("name", "", "")
	cmd.Flags().StringArrayP("env", "e", nil, "")
	cmd.Flags().BoolP("tty", "t", false, "")
	cmd.Flags().BoolP("interactive", "i", false, "")
	cmd.Flags().SetInterspersed(false)
	args := []string{"-it", "--name", "demo", "-e", "A=1", "-e", "B=2", "image", "--", "echo", "-n"}
	if err := cmd.Flags().Parse(args); err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := flagArgs(cmd)
	for _, want := range []string{"--name=demo", "--env=A=1", "--env=B=2", "--tty=true", "--interactive=true", "--"} {
		if !containsString(got, want) {
			t.Errorf("flagArgs = %v, missing %q", got, want)
		}
	}
	for _, unexpected := range []string{"image", "echo", "-n"} {
		if containsString(got, unexpected) {
			t.Errorf("flagArgs = %v, unexpectedly contains positional %q", got, unexpected)
		}
	}
}

func TestFlagCommandPreservesPositionalArgs(t *testing.T) {
	var captured []string
	cmd := flagCommand("test", "", func(cmd *cobra.Command) {
		cmd.Flags().BoolP("interactive", "i", false, "")
		cmd.Flags().BoolP("tty", "t", false, "")
	}, func(args []string) int {
		captured = append([]string{}, args...)
		return 0
	})
	cmd.SetArgs([]string{"-it", "image", "--", "echo", "-n", "hi"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	for _, want := range []string{"--interactive=true", "--tty=true", "--", "image", "--", "echo", "-n", "hi"} {
		if !containsString(captured, want) {
			t.Errorf("captured = %v, missing %q", captured, want)
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
