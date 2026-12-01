package runtime

import (
	"context"
	"io"
)

// RunOptions controls a foreground or detached OCI run.
type RunOptions struct {
	Detach  bool
	Keep    bool
	TTY     bool
	PidFile string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
}

// State is the OCI runtime state returned by crun.
type State struct {
	OCIVersion  string            `json:"ociVersion"`
	ID          string            `json:"id"`
	Status      string            `json:"status"`
	PID         int               `json:"pid"`
	Bundle      string            `json:"bundle"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// ExecOptions controls a process executed inside a running container.
type ExecOptions struct {
	TTY         bool
	Interactive bool
	Env         []string
	User        string
	Cwd         string
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
}

// Backend is the low-level OCI runtime interface. Pika currently ships only
// the crun implementation.
type Backend interface {
	Run(ctx context.Context, bundle, id string, opts RunOptions) error
	Create(ctx context.Context, bundle, id string, opts RunOptions) error
	Start(ctx context.Context, id string) error
	State(ctx context.Context, id string) (*State, error)
	Kill(ctx context.Context, id, signal string) error
	Delete(ctx context.Context, id string, force bool) error
	Exec(ctx context.Context, id string, args []string, opts ExecOptions) error
}
