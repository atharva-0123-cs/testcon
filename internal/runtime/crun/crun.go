package crun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/atharva/pika/internal/runtime"
)

// Runtime is a crun-backed OCI runtime.
type Runtime struct {
	binary string
	root   string
}

// New locates crun and prepares its runtime state directory.
func New(root string) (*Runtime, error) {
	bin, err := findBinary()
	if err != nil {
		return nil, err
	}
	root = filepath.Join(root, "crun")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	return &Runtime{binary: bin, root: root}, nil
}

// Binary returns the crun executable path.
func (r *Runtime) Binary() string { return r.binary }

func findBinary() (string, error) {
	if p := os.Getenv("PIKA_CRUN"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
		return "", fmt.Errorf("PIKA_CRUN=%s is not executable", p)
	}
	if p, err := exec.LookPath("crun"); err == nil {
		return p, nil
	}
	for _, p := range []string{"/usr/bin/crun", "/usr/sbin/crun", "/usr/local/bin/crun"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("crun not found in PATH or standard locations")
}

func (r *Runtime) command(ctx context.Context, args ...string) *exec.Cmd {
	full := append([]string{"--root", r.root}, args...)
	return exec.CommandContext(ctx, r.binary, full...)
}

func (r *Runtime) run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := r.command(ctx, args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return commandError("crun", err)
	}
	return nil
}

// Run executes a container from an OCI bundle.
func (r *Runtime) Run(ctx context.Context, bundle, id string, opts runtime.RunOptions) error {
	args := []string{"run", "--bundle", bundle}
	if opts.Detach {
		args = append(args, "--detach")
	}
	if opts.Keep {
		args = append(args, "--keep")
	}
	if opts.PidFile != "" {
		args = append(args, "--pid-file", opts.PidFile)
	}
	args = append(args, id)

	cmd := r.command(ctx, args...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	if err := cmd.Run(); err != nil {
		return commandError("crun run", err)
	}
	return nil
}

// Create creates a container without starting its workload.
func (r *Runtime) Create(ctx context.Context, bundle, id string, opts runtime.RunOptions) error {
	args := []string{"create", "--bundle", bundle}
	if opts.PidFile != "" {
		args = append(args, "--pid-file", opts.PidFile)
	}
	args = append(args, id)
	cmd := r.command(ctx, args...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	if err := cmd.Run(); err != nil {
		return commandError("crun create", err)
	}
	return nil
}

// Start starts a previously created container.
func (r *Runtime) Start(ctx context.Context, id string) error {
	return r.run(ctx, []string{"start", id}, nil, nil, nil)
}

// State returns the runtime state for a container.
func (r *Runtime) State(ctx context.Context, id string) (*runtime.State, error) {
	cmd := r.command(ctx, "state", id)
	out, err := cmd.Output()
	if err != nil {
		return nil, commandError("crun state", err)
	}
	var st runtime.State
	if err := json.Unmarshal(out, &st); err != nil {
		return nil, fmt.Errorf("parse crun state: %w", err)
	}
	return &st, nil
}

// Kill sends a signal to the container init process.
func (r *Runtime) Kill(ctx context.Context, id, signal string) error {
	if signal == "" {
		signal = "SIGTERM"
	}
	return r.run(ctx, []string{"kill", id, signal}, nil, nil, nil)
}

// Delete removes a container and its runtime state.
func (r *Runtime) Delete(ctx context.Context, id string, force bool) error {
	args := []string{"delete"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, id)
	return r.run(ctx, args, nil, nil, nil)
}

// Exec runs a process inside a running container.
func (r *Runtime) Exec(ctx context.Context, id string, args []string, opts runtime.ExecOptions) error {
	cmdArgs := []string{"exec"}
	if opts.TTY {
		cmdArgs = append(cmdArgs, "--tty")
	}
	if opts.User != "" {
		cmdArgs = append(cmdArgs, "--user", opts.User)
	}
	if opts.Cwd != "" {
		cmdArgs = append(cmdArgs, "--cwd", opts.Cwd)
	}
	for _, e := range opts.Env {
		cmdArgs = append(cmdArgs, "--env", e)
	}
	cmdArgs = append(cmdArgs, id)
	cmdArgs = append(cmdArgs, args...)

	cmd := r.command(ctx, cmdArgs...)
	if opts.Interactive {
		cmd.Stdin = opts.Stdin
	}
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	if err := cmd.Run(); err != nil {
		return commandError("crun exec", err)
	}
	return nil
}

func commandError(prefix string, err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}
