package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/atharva/pika/internal/runtime"
	"github.com/atharva/pika/internal/runtime/crun"
	"github.com/atharva/pika/internal/spec"
	"github.com/atharva/pika/internal/state"
)

// ensureSupervisor starts the per-container restart/health helper when needed.
func ensureSupervisor(root, id string, noRestart bool) {
	if os.Getenv("PIKA_SUPERVISOR_ID") == id {
		return
	}
	st, err := state.Load(root, id)
	if err != nil {
		return
	}
	c, err := spec.Load(state.Dir(root, id))
	if err != nil || c.Remove {
		return
	}
	needsRestart := !noRestart && c.RestartPolicy != "" && c.RestartPolicy != "no"
	if !needsRestart && c.Healthcheck == nil {
		return
	}
	if state.Alive(st.SupervisorPid) {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := state.Dir(root, id)
	logFile, err := os.OpenFile(state.SupervisorLogPath(dir), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		logFile.Close()
		return
	}
	defer devnull.Close()
	cmd := exec.Command(exe, "__supervise", id)
	cmd.Env = append(os.Environ(), "PIKA_ROOT="+root, "PIKA_SUPERVISOR_ID="+id)
	if noRestart {
		cmd.Env = append(cmd.Env, "PIKA_SUPERVISOR_NO_RESTART=1")
	}
	cmd.Stdin = devnull
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	logFile.Close()
	_ = state.Update(root, id, func(s *state.State) error {
		s.SupervisorPid = pid
		return nil
	})
}

// cmdSupervise is the per-container restart/health manager.
func cmdSupervise(args []string) int {
	if len(args) != 1 {
		return 2
	}
	root := state.DefaultRoot()
	id := args[0]
	noRestart := os.Getenv("PIKA_SUPERVISOR_NO_RESTART") == "1"
	for {
		st, err := state.Load(root, id)
		if err != nil {
			return 0
		}
		c, err := spec.Load(state.Dir(root, id))
		if err != nil {
			return 1
		}
		running := st.Status == state.StatusRunning && (state.Alive(st.InitPid) || state.Alive(st.MonitorPid))
		if st.Status == state.StatusCreated && state.Alive(st.MonitorPid) {
			running = true
		}
		if running {
			if st.Status == state.StatusRunning && c.Healthcheck != nil {
				runHealthCheck(root, st, c)
			}
			time.Sleep(500 * time.Millisecond)
			continue
		}
		if st.Status == state.StatusCreated {
			time.Sleep(500 * time.Millisecond)
			continue
		}
		if st.Status == state.StatusRunning {
			code, haveCode := readExitCode(root, st)
			_ = state.Update(root, id, func(s *state.State) error {
				s.Status = state.StatusStopped
				s.Finished = time.Now()
				if haveCode {
					s.ExitCode = code
				}
				return nil
			})
			if haveCode {
				recordEvent(root, "die", st, &code)
			} else {
				recordEvent(root, "die", st, nil)
			}
			st, _ = state.Load(root, id)
			if st != nil {
				c, _ = spec.Load(state.Dir(root, id))
			}
		}
		if st == nil || c == nil || noRestart || c.Remove {
			return 0
		}
		if _, err := os.Stat(state.NoRestartPath(state.Dir(root, id))); err == nil {
			return 0
		}
		code := st.ExitCode
		if !shouldRestart(c, code) {
			return 0
		}
		c.RestartCount++
		_ = c.Save(state.Dir(root, id))
		recordEvent(root, "restart", st, nil)
		time.Sleep(time.Second)
		if err := restartContainer(root, id); err != nil {
			recordEvent(root, "restart-failed", st, nil)
			time.Sleep(time.Second)
		}
	}
}

func shouldRestart(c *spec.Config, code int) bool {
	switch c.RestartPolicy {
	case "always", "unless-stopped":
		return true
	case "on-failure":
		if code == 0 {
			return false
		}
		return c.RestartMax == 0 || c.RestartCount < c.RestartMax
	default:
		return false
	}
}

// prepareRestart removes stale runtime and network state before a new start.
func prepareRestart(root, id string) error {
	dir := state.Dir(root, id)
	st, _ := state.Load(root, id)
	cleanupNetwork(st, dir)
	if rt, err := crun.New(root); err == nil {
		_ = rt.Delete(context.Background(), id, true)
	}
	_ = os.Remove(filepath.Join(state.ExitDir(dir), id))
	_ = os.Remove(state.PIDPath(dir))
	return nil
}

// restartContainer recreates the monitor for an exited container while
// preserving its rootfs and volumes.
func restartContainer(root, id string) error {
	dir := state.Dir(root, id)
	if err := prepareRestart(root, id); err != nil {
		return err
	}
	code, err := startContainer(root, id, false, true)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("restart exited with %d", code)
	}
	_ = state.Update(root, id, func(s *state.State) error {
		if c, err := spec.Load(dir); err == nil && c.Healthcheck != nil {
			s.Health = "starting"
			s.HealthFailing = 0
			s.HealthLast = time.Time{}
		}
		return nil
	})
	return nil
}

func runHealthCheck(root string, st *state.State, c *spec.Config) {
	hc := c.Healthcheck
	if hc == nil {
		return
	}
	now := time.Now()
	if !st.HealthLast.IsZero() {
		interval := time.Duration(hc.Interval) * time.Second
		if interval <= 0 {
			interval = 30 * time.Second
		}
		if now.Sub(st.HealthLast) < interval {
			return
		}
	}
	timeout := time.Duration(hc.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var output bytes.Buffer
	rt, err := crun.New(root)
	if err != nil {
		return
	}
	err = rt.Exec(ctx, st.ID, []string{"/bin/sh", "-c", hc.Command}, runtimeExecOutput(&output))
	success := err == nil
	_ = state.Update(root, st.ID, func(s *state.State) error {
		s.HealthLast = now
		s.HealthLog = truncate(output.String(), 512)
		if success {
			s.Health = "healthy"
			s.HealthFailing = 0
			return nil
		}
		s.HealthFailing++
		grace := time.Duration(hc.StartPeriod) * time.Second
		if grace > 0 && now.Before(s.Started.Add(grace)) {
			s.Health = "starting"
			return nil
		}
		if s.HealthFailing >= hc.Retries {
			s.Health = "unhealthy"
			s.HealthFailing = hc.Retries
		} else {
			s.Health = "starting"
		}
		return nil
	})
}

func cmdRestart(args []string) int {
	fs := newFlagSet("restart")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	st, err := state.Find(root, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	dir := state.Dir(root, st.ID)
	c, err := spec.Load(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	_ = os.WriteFile(state.NoRestartPath(dir), []byte("restart\n"), 0o600)
	if st.Status == state.StatusRunning {
		if rt, err := crun.New(root); err == nil {
			_ = rt.Kill(context.Background(), st.ID, "SIGTERM")
		}
		deadline := time.Now().Add(time.Duration(c.StopTimeout) * time.Second)
		if c.StopTimeout <= 0 {
			deadline = time.Now().Add(10 * time.Second)
		}
		for state.Alive(st.MonitorPid) && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		if state.Alive(st.MonitorPid) {
			if rt, err := crun.New(root); err == nil {
				_ = rt.Kill(context.Background(), st.ID, "SIGKILL")
			}
		}
	}
	stopSupervisor(root, st.ID)
	if err := prepareRestart(root, st.ID); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	c.RestartCount = 0
	_ = c.Save(dir)
	_ = os.Remove(state.NoRestartPath(dir))
	recordEvent(root, "restart", st, nil)
	if _, err := startContainer(root, st.ID, false, true); err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	return 0
}

func stopSupervisor(root, id string) {
	st, err := state.Load(root, id)
	if err != nil || st.SupervisorPid <= 0 || st.SupervisorPid == os.Getpid() {
		return
	}
	pid := st.SupervisorPid
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 20 && state.Alive(pid); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if state.Alive(pid) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	_ = state.Update(root, id, func(s *state.State) error {
		if s.SupervisorPid == pid {
			s.SupervisorPid = 0
		}
		return nil
	})
}

func runtimeExecOutput(buf *bytes.Buffer) runtime.ExecOptions {
	return runtime.ExecOptions{Stdout: buf, Stderr: buf}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
