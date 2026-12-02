//go:build unix

// Package process manages the lifecycle of a worker process, such as an Antseed or llama-server CLI.
package process

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

// defaultStopTimeout bounds how long Stop waits for a graceful exit before killing.
const defaultStopTimeout = 10 * time.Second

// Config describes the worker command. Env entries are appended to the parent environment.
type Config struct {
	Command string
	Args    []string
	Env     []string
}

// Controller owns at most one worker process at a time. It is safe for concurrent use.
type Controller struct {
	cfg     Config
	mu      sync.Mutex
	cmd     *exec.Cmd
	done    chan struct{}
	exitErr error
}

// New validates cfg and returns a Controller that has not started a process yet.
// An empty command wraps supervisor.ERR.InvalidParams.
func New(cfg Config) (*Controller, error) {
	if strings.TrimSpace(cfg.Command) == "" {
		return nil, fmt.Errorf("%w: Command must not be empty", supervisor.ERR.InvalidParams)
	}
	return &Controller{cfg: cfg}, nil
}

// Start launches the worker in its own process group. The process is killed if ctx is cancelled
// before it exits. Starting while a worker is already running wraps supervisor.ERR.InvalidParams.
func (c *Controller) Start(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("%w: context must not be nil", supervisor.ERR.InvalidParams)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alive() {
		return fmt.Errorf("%w: process already running", supervisor.ERR.InvalidParams)
	}
	cmd := exec.CommandContext(ctx, c.cfg.Command, c.cfg.Args...)
	if len(c.cfg.Env) > 0 {
		cmd.Env = append(os.Environ(), c.cfg.Env...)
	}
	// A new process group lets group signals reach the worker's children too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", c.cfg.Command, err)
	}
	done := make(chan struct{})
	c.cmd = cmd
	c.done = done
	c.exitErr = nil
	go func() {
		err := cmd.Wait()
		c.mu.Lock()
		c.exitErr = err
		c.mu.Unlock()
		close(done)
	}()
	return nil
}

// Suspend pauses the worker and its process group with SIGSTOP.
func (c *Controller) Suspend() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.signalLocked(syscall.SIGSTOP)
}

// Resume continues a suspended worker and its process group with SIGCONT.
func (c *Controller) Resume() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.signalLocked(syscall.SIGCONT)
}

// Drain asks the worker to exit with SIGTERM and waits up to timeout. If it is still running
// after that, the worker's process group is killed with SIGKILL and Drain returns once the
// process has been reaped. A negative timeout wraps supervisor.ERR.InvalidParams. Draining with
// no running worker returns nil.
func (c *Controller) Drain(timeout time.Duration) error {
	if timeout < 0 {
		return fmt.Errorf("%w: timeout must be >= 0, got %v", supervisor.ERR.InvalidParams, timeout)
	}
	c.mu.Lock()
	if !c.alive() {
		c.mu.Unlock()
		return nil
	}
	done := c.done
	// A stopped process cannot act on SIGTERM until it is continued, so resume it first.
	if err := c.signalLocked(syscall.SIGCONT); err != nil {
		c.mu.Unlock()
		return err
	}
	if err := c.signalLocked(syscall.SIGTERM); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
	}

	c.mu.Lock()
	var err error
	// Only kill the worker we were waiting for. If it exited and a replacement was started,
	// done no longer matches c.done and the replacement must be left alone.
	if c.done == done && c.alive() {
		err = c.signalLocked(syscall.SIGKILL)
	}
	c.mu.Unlock()
	<-done
	return err
}

// TryDrain asks the worker to exit with SIGTERM and waits up to timeout. It returns true if the
// worker exited in time. If it is still running, it returns false and leaves the process running,
// so the caller can Suspend it instead of killing it. A negative timeout wraps
// supervisor.ERR.InvalidParams. With no running worker it returns true.
func (c *Controller) TryDrain(timeout time.Duration) (bool, error) {
	if timeout < 0 {
		return false, fmt.Errorf("%w: timeout must be >= 0, got %v", supervisor.ERR.InvalidParams, timeout)
	}
	c.mu.Lock()
	if !c.alive() {
		c.mu.Unlock()
		return true, nil
	}
	done := c.done
	if err := c.signalLocked(syscall.SIGCONT); err != nil {
		c.mu.Unlock()
		return false, err
	}
	if err := c.signalLocked(syscall.SIGTERM); err != nil {
		c.mu.Unlock()
		return false, err
	}
	c.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true, nil
	case <-timer.C:
		return false, nil
	}
}

// Stop terminates the worker cleanly, escalating to SIGKILL after a default grace period.
func (c *Controller) Stop() error {
	return c.Drain(defaultStopTimeout)
}

// PID returns the worker's process ID, or 0 if no worker is running.
func (c *Controller) PID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.alive() {
		return 0
	}
	return c.cmd.Process.Pid
}

// Exited reports whether a started worker has terminated.
func (c *Controller) Exited() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.done != nil && !c.alive()
}

// ExitErr returns the error from the most recent worker exit: nil for a clean exit,
// or the wait error (for example a signal) otherwise. It is nil while the worker is running.
func (c *Controller) ExitErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.alive() {
		return nil
	}
	return c.exitErr
}

// alive must be called with c.mu held.
func (c *Controller) alive() bool {
	if c.done == nil {
		return false
	}
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// signalLocked must be called with c.mu held. It refuses to signal a process that has exited,
// so a reaped PID is never targeted. The signal goes to the worker's process group (-pgid), so
// its children are affected too. If the group ID cannot be read, it signals the PID alone.
func (c *Controller) signalLocked(sig syscall.Signal) error {
	if !c.alive() {
		return fmt.Errorf("%w: no running process", supervisor.ERR.InvalidParams)
	}
	pid := c.cmd.Process.Pid
	pgid, err := syscall.Getpgid(pid)
	if err != nil || pgid <= 0 {
		return syscall.Kill(pid, sig)
	}
	return syscall.Kill(-pgid, sig)
}
