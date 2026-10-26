package conmon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/atharva/pika/internal/network"
)

const (
	attachStdout = 2
	attachStderr = 3
)

// Options configures a conmon monitor.
type Options struct {
	Binary        string
	Runtime       string
	RuntimeRoot   string
	Bundle        string
	ID            string
	Name          string
	PIDFile       string
	ConmonPIDFile string
	LogPath       string
	SocketDir     string
	ExitDir       string
	TTY           bool
	Stdin         bool
	Network       *NetworkOptions
	UserNamespace bool
	SystemdCgroup bool
}

// NetworkOptions configures a rootless netns and pasta before conmon starts.
type NetworkOptions struct {
	NetNSPath    string
	PastaPIDFile string
	PastaLogPath string
	Ports        []string
}

// Monitor is a running conmon process.
type Monitor struct {
	cmd       *exec.Cmd
	PID       int
	ConmonPID int
	Bundle    string
	ExitDir   string
	ID        string
}

// FindBinary locates conmon.
func FindBinary() (string, error) {
	if p := os.Getenv("PIKA_CONMON"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
		return "", fmt.Errorf("PIKA_CONMON=%s is not a file", p)
	}
	if p, err := exec.LookPath("conmon"); err == nil {
		return p, nil
	}
	for _, p := range []string{"/usr/bin/conmon", "/usr/sbin/conmon", "/usr/local/bin/conmon"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("conmon not found in PATH or standard locations")
}

// Start runs conmon, completes the create handshake, and returns once the
// container runtime has created the container. The caller must either Wait or
// Release the monitor.
func Start(ctx context.Context, opts Options) (*Monitor, error) {
	if opts.Binary == "" {
		bin, err := FindBinary()
		if err != nil {
			return nil, err
		}
		opts.Binary = bin
	}
	if opts.ID == "" {
		return nil, errors.New("conmon: empty container ID")
	}
	if opts.Name == "" {
		opts.Name = opts.ID
	}
	if opts.Runtime == "" {
		return nil, errors.New("conmon: empty runtime path")
	}
	dirs := []string{opts.SocketDir, opts.ExitDir, filepath.Dir(opts.LogPath), filepath.Dir(opts.ConmonPIDFile), filepath.Dir(opts.PIDFile)}
	if opts.Network != nil {
		dirs = append(dirs, filepath.Dir(opts.Network.NetNSPath), filepath.Dir(opts.Network.PastaPIDFile), filepath.Dir(opts.Network.PastaLogPath))
	}
	for _, dir := range dirs {
		if dir != "" {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
		}
	}

	syncPair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("create sync socket: %w", err)
	}
	syncParent, syncChild := syncPair[0], syncPair[1]
	defer func() {
		if syncParent >= 0 {
			_ = unix.Close(syncParent)
		}
		if syncChild >= 0 {
			_ = unix.Close(syncChild)
		}
	}()

	startPair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("create start socket: %w", err)
	}
	startParent, startChild := startPair[0], startPair[1]
	defer func() {
		if startParent >= 0 {
			_ = unix.Close(startParent)
		}
		if startChild >= 0 {
			_ = unix.Close(startChild)
		}
	}()

	args := []string{
		"--api-version", "1",
		"--cid", opts.ID,
		"--cuuid", opts.ID,
		"--name", opts.Name,
		"--runtime", opts.Runtime,
		"--bundle", opts.Bundle,
		"--pidfile", opts.PIDFile,
		"--conmon-pidfile", opts.ConmonPIDFile,
		"--log-path", opts.LogPath,
		"--socket-dir-path", opts.SocketDir,
		"--exit-dir", opts.ExitDir,
		"--sync",
	}
	if opts.SystemdCgroup {
		args = append(args, "--systemd-cgroup")
	}
	if opts.RuntimeRoot != "" {
		args = append(args, "--runtime-arg", "--root="+opts.RuntimeRoot)
	}
	if opts.SystemdCgroup {
		args = append(args, "--runtime-arg", "--systemd-cgroup")
	}
	if opts.TTY {
		args = append(args, "--terminal")
	}
	if opts.Stdin {
		args = append(args, "--stdin")
	}

	binary := opts.Binary
	if opts.Network != nil || opts.UserNamespace {
		if _, err := exec.LookPath("newuidmap"); err != nil {
			return nil, errors.New("rootless user namespaces require newuidmap")
		}
		if _, err := exec.LookPath("newgidmap"); err != nil {
			return nil, errors.New("rootless user namespaces require newgidmap")
		}
		unshare, err := exec.LookPath("unshare")
		if err != nil {
			return nil, fmt.Errorf("rootless user namespaces require unshare: %w", err)
		}
		if opts.Network != nil {
			for _, tool := range []string{"nsenter", "ip", "mount"} {
				if _, err := exec.LookPath(tool); err != nil {
					return nil, fmt.Errorf("rootless networking requires %s: %w", tool, err)
				}
			}
			pastaCmd, err := network.PastaCommand(opts.Network.PastaPIDFile, opts.Network.PastaLogPath, opts.Network.Ports)
			if err != nil {
				return nil, err
			}
			wrapped := []string{
				"--user", "--map-root-user", "--map-auto", "--mount", "--propagation", "private", "--",
				"/bin/sh", "-c", network.RootlessNetNSScript, "pika-netns",
				pastaCmd, opts.Network.NetNSPath, opts.Network.PastaPIDFile, opts.Network.PastaLogPath,
				opts.Binary,
			}
			wrapped = append(wrapped, args...)
			binary, args = unshare, wrapped
		} else {
			wrapped := []string{
				"--user", "--map-root-user", "--map-auto", "--mount", "--propagation", "private", "--",
				opts.Binary,
			}
			wrapped = append(wrapped, args...)
			binary, args = unshare, wrapped
		}
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = append(os.Environ(), "_OCI_SYNCPIPE=3", "_OCI_STARTPIPE=4")
	syncFile := os.NewFile(uintptr(syncChild), "sync")
	startFile := os.NewFile(uintptr(startChild), "start")
	cmd.ExtraFiles = []*os.File{syncFile, startFile}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer devnull.Close()
	cmd.Stdin = devnull
	cmd.Stdout = devnull
	cmd.Stderr = devnull
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start conmon: %w", err)
	}

	// The child owns the duplicated descriptors now.
	_ = syncFile.Close()
	_ = startFile.Close()
	syncChild = -1
	startChild = -1

	if _, err := unix.Write(startParent, []byte{0}); err != nil {
		kill(cmd)
		return nil, fmt.Errorf("signal conmon start: %w", err)
	}
	_ = unix.Close(startParent)
	startParent = -1

	pid, err := readSync(syncParent)
	_ = unix.Close(syncParent)
	syncParent = -1
	if err != nil {
		kill(cmd)
		if opts.Network != nil {
			if data, readErr := os.ReadFile(opts.Network.PastaLogPath); readErr == nil && len(data) > 0 {
				msg := strings.TrimSpace(string(data))
				if len(msg) > 800 {
					msg = msg[len(msg)-800:]
				}
				return nil, fmt.Errorf("%w (network helper log: %s): %s", err, opts.Network.PastaLogPath, msg)
			}
			return nil, fmt.Errorf("%w (network helper log: %s)", err, opts.Network.PastaLogPath)
		}
		return nil, err
	}
	m := &Monitor{
		cmd:       cmd,
		PID:       pid,
		Bundle:    opts.Bundle,
		ExitDir:   opts.ExitDir,
		ID:        opts.ID,
		ConmonPID: readPID(opts.ConmonPIDFile),
	}
	if m.ConmonPID == 0 {
		m.ConmonPID = cmd.Process.Pid
	}
	return m, nil
}

// Release detaches from the conmon process without waiting for it. The monitor
// keeps running after the current process exits.
func (m *Monitor) Release() {
	if m == nil || m.cmd == nil || m.cmd.Process == nil {
		return
	}
	_ = m.cmd.Process.Release()
	m.cmd = nil
}

// Wait waits for conmon and returns the container exit code.
func (m *Monitor) Wait() (int, error) {
	if m == nil || m.cmd == nil {
		return -1, errors.New("conmon monitor is released")
	}
	err := m.cmd.Wait()
	code, readErr := m.ExitCode()
	if readErr == nil {
		return code, nil
	}
	if m.cmd.ProcessState != nil {
		return m.cmd.ProcessState.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return -1, readErr
}

// ExitCode reads the container exit file written by conmon.
func (m *Monitor) ExitCode() (int, error) {
	if m == nil {
		return -1, errors.New("nil monitor")
	}
	raw, err := os.ReadFile(filepath.Join(m.ExitDir, m.ID))
	if err != nil {
		return -1, err
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return -1, fmt.Errorf("parse exit file: %w", err)
	}
	return code, nil
}

// Attach connects to the container attach socket and copies output to stdout
// and stderr. When interactive is true, stdin is forwarded to the container.
// Attach returns when the container closes the attach socket.
func (m *Monitor) Attach(interactive bool, stdin io.Reader, stdout, stderr io.Writer) error {
	if m == nil {
		return errors.New("nil monitor")
	}
	conn, err := DialAttach(m.Bundle)
	if err != nil {
		return err
	}
	return StreamAttach(conn, interactive, stdin, stdout, stderr)
}

// DialAttach connects to the attach socket in bundle. Callers can dial before
// starting the container so that no early output is lost.
func DialAttach(bundle string) (*net.UnixConn, error) {
	path := filepath.Join(bundle, "attach")
	conn, err := net.DialUnix("unixpacket", nil, &net.UnixAddr{Name: path, Net: "unixpacket"})
	if err != nil {
		return nil, fmt.Errorf("connect attach socket: %w", err)
	}
	return conn, nil
}

// AttachBundle opens bundle/attach and streams the container's output.
func AttachBundle(bundle string, interactive bool, stdin io.Reader, stdout, stderr io.Writer) error {
	conn, err := DialAttach(bundle)
	if err != nil {
		return err
	}
	return StreamAttach(conn, interactive, stdin, stdout, stderr)
}

// StreamAttach copies data between an attach connection and the given streams.
func StreamAttach(conn *net.UnixConn, interactive bool, stdin io.Reader, stdout, stderr io.Writer) error {
	defer conn.Close()

	if interactive && stdin != nil {
		go copyStdin(conn, stdin)
	} else {
		_ = conn.CloseWrite()
	}

	buf := make([]byte, 8193)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			data := buf[1:n]
			switch buf[0] {
			case attachStdout:
				if stdout != nil {
					_, _ = stdout.Write(data)
				}
			case attachStderr:
				if stderr != nil {
					_, _ = stderr.Write(data)
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
	}
}

func copyStdin(conn *net.UnixConn, stdin io.Reader) {
	defer conn.CloseWrite()
	buf := make([]byte, 8192)
	for {
		n, err := stdin.Read(buf)
		if n > 0 {
			if _, werr := conn.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func readSync(fd int) (int, error) {
	type syncInfo struct {
		Data    int    `json:"data"`
		Message string `json:"message,omitempty"`
	}

	ch := make(chan error, 1)
	var info syncInfo
	go func() {
		var line []byte
		buf := make([]byte, 4096)
		for {
			n, err := unix.Read(fd, buf)
			if n > 0 {
				line = append(line, buf[:n]...)
				if i := indexByte(line, '\n'); i >= 0 {
					line = line[:i+1]
					break
				}
			}
			if err != nil {
				ch <- err
				return
			}
			if n == 0 {
				break
			}
		}
		if len(line) == 0 {
			ch <- io.EOF
			return
		}
		if err := json.Unmarshal(line, &info); err != nil {
			ch <- fmt.Errorf("parse conmon sync data %q: %w", string(line), err)
			return
		}
		ch <- nil
	}()
	select {
	case err := <-ch:
		if err != nil {
			return -1, err
		}
	case <-time.After(30 * time.Second):
		return -1, errors.New("timed out waiting for conmon")
	}
	if info.Data < 0 {
		if info.Message != "" {
			return -1, errors.New(info.Message)
		}
		return -1, errors.New("conmon failed to create container")
	}
	return info.Data, nil
}

func indexByte(b []byte, c byte) int {
	for i := range b {
		if b[i] == c {
			return i
		}
	}
	return -1
}

func readPID(path string) int {
	if path == "" {
		return 0
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	return pid
}

func kill(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	_ = cmd.Process.Kill()
}
