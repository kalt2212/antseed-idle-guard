//go:build unix

package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

// TestHelperProcess is not a real test. The controller tests re-execute the test binary
// with this single test selected, and CONTROLLER_HELPER_MODE picks the worker behavior.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("CONTROLLER_HELPER_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "graceful":
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
		markReady()
		<-ch
		os.Exit(0)
	case "stubborn":
		signal.Ignore(syscall.SIGTERM)
		markReady()
		for {
			time.Sleep(time.Hour)
		}
	default:
		markReady()
		for {
			time.Sleep(time.Hour)
		}
	}
}

func markReady() {
	if path := os.Getenv("CONTROLLER_READY"); path != "" {
		_ = os.WriteFile(path, []byte("ready"), 0o644)
	}
}

// startHelper launches a helper worker in the given mode and waits until it has installed its signal handling.
func startHelper(t *testing.T, mode string) *Controller {
	t.Helper()
	ready := filepath.Join(t.TempDir(), "ready")
	c, err := New(Config{
		Command: os.Args[0],
		Args:    []string{"-test.run=^TestHelperProcess$"},
		Env:     []string{"CONTROLLER_HELPER_MODE=" + mode, "CONTROLLER_READY=" + ready},
	})
	must(t, err)
	must(t, c.Start(context.Background()))
	t.Cleanup(func() { _ = c.Stop() })
	waitFor(t, 10*time.Second, func() bool {
		_, err := os.Stat(ready)
		return err == nil
	})
	return c
}

// processState returns the ps stat field for pid, for example "S" or "T" when stopped.
func processState(t *testing.T, pid int) string {
	t.Helper()
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func waitFor(t *testing.T, limit time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", limit)
}

func TestStartLaunchesProcess(t *testing.T) {
	c := startHelper(t, "sleep")
	pid := c.PID()
	if pid <= 0 {
		t.Fatalf("PID() = %d, want a running process", pid)
	}
	if c.Exited() {
		t.Fatal("Exited() = true for a running process")
	}
	if st := processState(t, pid); st == "" {
		t.Fatalf("pid %d not visible to ps after Start", pid)
	}
}

func TestSuspendPausesProcess(t *testing.T) {
	c := startHelper(t, "sleep")
	pid := c.PID()
	must(t, c.Suspend())
	waitFor(t, 5*time.Second, func() bool {
		return strings.HasPrefix(processState(t, pid), "T")
	})
}

func TestResumeContinuesProcess(t *testing.T) {
	c := startHelper(t, "sleep")
	pid := c.PID()
	must(t, c.Suspend())
	waitFor(t, 5*time.Second, func() bool {
		return strings.HasPrefix(processState(t, pid), "T")
	})
	must(t, c.Resume())
	waitFor(t, 5*time.Second, func() bool {
		st := processState(t, pid)
		return st != "" && !strings.HasPrefix(st, "T")
	})
}

func TestDrainGracefulWithinDeadline(t *testing.T) {
	c := startHelper(t, "graceful")
	start := time.Now()
	if err := c.Drain(5 * time.Second); err != nil {
		t.Fatalf("Drain error: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 5*time.Second {
		t.Fatalf("Drain took %v, want less than the 5s deadline", elapsed)
	}
	if !c.Exited() {
		t.Fatal("worker still running after Drain")
	}
	if err := c.ExitErr(); err != nil {
		t.Fatalf("graceful exit error = %v, want nil", err)
	}
}

func TestDrainResumesSuspendedWorker(t *testing.T) {
	c := startHelper(t, "graceful")
	pid := c.PID()
	must(t, c.Suspend())
	waitFor(t, 5*time.Second, func() bool {
		return strings.HasPrefix(processState(t, pid), "T")
	})
	if err := c.Drain(5 * time.Second); err != nil {
		t.Fatalf("Drain of suspended worker error: %v", err)
	}
	if !c.Exited() {
		t.Fatal("suspended worker not exited after Drain")
	}
}

func TestDrainForcesKillOnTimeout(t *testing.T) {
	c := startHelper(t, "stubborn")
	start := time.Now()
	if err := c.Drain(300 * time.Millisecond); err != nil {
		t.Fatalf("Drain error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Drain took %v, want a prompt forced kill", elapsed)
	}
	if !c.Exited() {
		t.Fatal("worker still running after forced drain")
	}
	if c.ExitErr() == nil {
		t.Fatal("ExitErr() = nil, want a signal exit from SIGKILL")
	}
}

func TestTryDrainGracefulReturnsTrue(t *testing.T) {
	c := startHelper(t, "graceful")
	exited, err := c.TryDrain(5 * time.Second)
	must(t, err)
	if !exited {
		t.Fatal("TryDrain = false for a worker that handles SIGTERM")
	}
	if !c.Exited() {
		t.Fatal("worker still running after TryDrain returned true")
	}
}

func TestTryDrainTimeoutLeavesWorkerRunning(t *testing.T) {
	c := startHelper(t, "stubborn")
	exited, err := c.TryDrain(300 * time.Millisecond)
	must(t, err)
	if exited {
		t.Fatal("TryDrain = true for a worker that ignores SIGTERM")
	}
	if c.Exited() {
		t.Fatal("TryDrain killed the worker; it must leave it running so the caller can suspend it")
	}
	must(t, c.Drain(0))
}

func TestNewRejectsEmptyCommand(t *testing.T) {
	for _, cmd := range []string{"", "   "} {
		_, err := New(Config{Command: cmd})
		if !errors.Is(err, supervisor.ERR.InvalidParams) {
			t.Fatalf("New(%q) error = %v, want ERR.InvalidParams", cmd, err)
		}
	}
}

func TestInvalidParamsReturnInvalidParams(t *testing.T) {
	c, err := New(Config{Command: os.Args[0], Args: []string{"-test.run=^TestHelperProcess$"}})
	must(t, err)

	if err := c.Start(nil); !errors.Is(err, supervisor.ERR.InvalidParams) { //nolint:staticcheck
		t.Fatalf("Start(nil) error = %v, want ERR.InvalidParams", err)
	}
	if err := c.Drain(-time.Second); !errors.Is(err, supervisor.ERR.InvalidParams) {
		t.Fatalf("Drain(-1s) error = %v, want ERR.InvalidParams", err)
	}
	if _, err := c.TryDrain(-time.Second); !errors.Is(err, supervisor.ERR.InvalidParams) {
		t.Fatalf("TryDrain(-1s) error = %v, want ERR.InvalidParams", err)
	}
	if err := c.Suspend(); !errors.Is(err, supervisor.ERR.InvalidParams) {
		t.Fatalf("Suspend before Start error = %v, want ERR.InvalidParams", err)
	}
	if err := c.Resume(); !errors.Is(err, supervisor.ERR.InvalidParams) {
		t.Fatalf("Resume before Start error = %v, want ERR.InvalidParams", err)
	}
}

func TestStartTwiceRejected(t *testing.T) {
	c := startHelper(t, "sleep")
	if err := c.Start(context.Background()); !errors.Is(err, supervisor.ERR.InvalidParams) {
		t.Fatalf("second Start error = %v, want ERR.InvalidParams", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
