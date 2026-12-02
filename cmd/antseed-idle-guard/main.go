// Command antseed-idle-guard runs the idle guard. It starts a worker command while the host is idle,
// on AC power, and below the thermal limit, and drains it when the user returns.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kalt2212/antseed-idle-guard/pkg/daemon"
	"github.com/kalt2212/antseed-idle-guard/pkg/platform"
	"github.com/kalt2212/antseed-idle-guard/pkg/policy"
	"github.com/kalt2212/antseed-idle-guard/pkg/process"
	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

const (
	envIdleTimeout  = "IDLE_GUARD_IDLE_TIMEOUT"
	envRequireAC    = "IDLE_GUARD_REQUIRE_AC"
	envMaxThermal   = "IDLE_GUARD_MAX_THERMAL"
	envWorkerCmd    = "IDLE_GUARD_WORKER_CMD"
	envWorkerArgs   = "IDLE_GUARD_WORKER_ARGS"
	envPollInterval = "IDLE_GUARD_POLL_INTERVAL"
	envDrainTimeout = "IDLE_GUARD_DRAIN_TIMEOUT"
)

type runConfig struct {
	idleTimeout  time.Duration
	requireAC    bool
	maxThermal   policy.ThermalPressure
	workerCmd    string
	workerArgs   []string
	pollInterval time.Duration
	drainTimeout time.Duration
}

func main() {
	if err := run(os.Args[1:], os.Getenv); err != nil {
		log.Printf("antseed-idle-guard: %v", err)
		os.Exit(1)
	}
}

// run parses configuration, wires the components, and blocks until SIGINT or SIGTERM.
func run(args []string, getenv func(string) string) error {
	rc, err := parseConfig(args, getenv)
	if err != nil {
		return err
	}
	sensors, err := newCollector()
	if err != nil {
		return fmt.Errorf("collector: %w", err)
	}
	eval, err := policy.NewEvaluator(policy.PolicyConfig{
		MinIdleSeconds:     rc.idleTimeout.Seconds(),
		RequireAC:          rc.requireAC,
		MaxThermalPressure: rc.maxThermal,
	})
	if err != nil {
		return err
	}
	worker, err := process.New(process.Config{Command: rc.workerCmd, Args: rc.workerArgs})
	if err != nil {
		return err
	}
	d, err := daemon.New(daemon.Config{
		PollInterval:   rc.pollInterval,
		DrainTimeout:   rc.drainTimeout,
		MinIdleSeconds: rc.idleTimeout.Seconds(),
	}, sensors, eval, worker)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("antseed-idle-guard: worker %q; idle >= %v; require AC %v; max thermal %v", rc.workerCmd, rc.idleTimeout, rc.requireAC, rc.maxThermal)
	err = d.Run(ctx)
	log.Printf("antseed-idle-guard: stopped in state %v", d.State())
	return err
}

// parseConfig reads flags. Each flag defaults to its environment variable, and flags win over the environment.
func parseConfig(args []string, getenv func(string) string) (runConfig, error) {
	fs := flag.NewFlagSet("antseed-idle-guard", flag.ContinueOnError)
	idleStr := fs.String("idle-timeout", envOr(getenv, envIdleTimeout, "300s"), "idle time before the worker may run (for example 300s or 300)")
	acStr := fs.String("require-ac", envOr(getenv, envRequireAC, "true"), "run only on AC power (true or false)")
	thermalStr := fs.String("max-thermal", envOr(getenv, envMaxThermal, "Moderate"), "highest thermal pressure allowed: Nominal, Moderate, Heavy, or Trapping")
	cmdStr := fs.String("worker-cmd", getenv(envWorkerCmd), "worker executable (required)")
	argsStr := fs.String("worker-args", getenv(envWorkerArgs), "worker arguments, separated by spaces")
	pollStr := fs.String("poll-interval", envOr(getenv, envPollInterval, "2s"), "how often the host is checked")
	drainStr := fs.String("drain-timeout", envOr(getenv, envDrainTimeout, "2.5s"), "how long the worker has to exit after the user returns")
	if err := fs.Parse(args); err != nil {
		return runConfig{}, fmt.Errorf("%w: %v", supervisor.ERR.InvalidParams, err)
	}

	var rc runConfig
	var err error
	if rc.idleTimeout, err = parseSeconds(*idleStr); err != nil {
		return rc, invalid("idle-timeout", *idleStr, err)
	}
	if rc.requireAC, err = strconv.ParseBool(*acStr); err != nil {
		return rc, invalid("require-ac", *acStr, err)
	}
	if rc.maxThermal, err = platform.ParseThermalName(*thermalStr); err != nil {
		return rc, err
	}
	rc.workerCmd = strings.TrimSpace(*cmdStr)
	if rc.workerCmd == "" {
		return rc, fmt.Errorf("%w: worker-cmd is required (flag or %s)", supervisor.ERR.InvalidParams, envWorkerCmd)
	}
	rc.workerArgs = strings.Fields(*argsStr)
	if rc.pollInterval, err = parseSeconds(*pollStr); err != nil {
		return rc, invalid("poll-interval", *pollStr, err)
	}
	if rc.drainTimeout, err = parseSeconds(*drainStr); err != nil {
		return rc, invalid("drain-timeout", *drainStr, err)
	}
	if rc.idleTimeout < 0 || rc.drainTimeout < 0 {
		return rc, fmt.Errorf("%w: idle-timeout and drain-timeout must be >= 0", supervisor.ERR.InvalidParams)
	}
	if rc.pollInterval <= 0 {
		return rc, fmt.Errorf("%w: poll-interval must be > 0", supervisor.ERR.InvalidParams)
	}
	return rc, nil
}

func invalid(name, value string, err error) error {
	return fmt.Errorf("%w: %s=%q: %v", supervisor.ERR.InvalidParams, name, value, err)
}

func envOr(getenv func(string) string, key, def string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return def
}

// parseSeconds accepts a Go duration such as "2.5s" or a bare number of seconds such as "300".
func parseSeconds(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("not a finite number of seconds")
	}
	return time.Duration(f * float64(time.Second)), nil
}
