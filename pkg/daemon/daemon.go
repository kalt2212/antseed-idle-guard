// Package daemon connects host metrics, the policy evaluator, the idle-guard state machine,
// and the worker controller into one polling loop.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/kalt2212/antseed-idle-guard/pkg/platform"
	"github.com/kalt2212/antseed-idle-guard/pkg/policy"
	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

const (
	defaultPollInterval = 2 * time.Second
	defaultDrainTimeout = 2500 * time.Millisecond
	// maxSuspendFailures is how many consecutive failed Suspend calls are tolerated before the
	// worker is stopped instead.
	maxSuspendFailures = 3
)

// Policy decides whether the host may run the worker right now.
type Policy interface {
	Evaluate(m policy.SystemMetrics) (bool, error)
}

// Worker is the process controller surface the daemon actuates.
type Worker interface {
	Start(ctx context.Context) error
	TryDrain(timeout time.Duration) (bool, error)
	Suspend() error
	Stop() error
	Exited() bool
}

// Config holds timing and idle settings. A zero PollInterval or DrainTimeout selects the default.
type Config struct {
	PollInterval   time.Duration // default 2s
	DrainTimeout   time.Duration // default 2.5s
	MinIdleSeconds float64       // idle time that counts as the user being away
	OnError        func(error)  // receives non-fatal step errors; defaults to the log package
}

// Daemon runs one poll per tick. Run owns it; Step must not be called concurrently with Run.
type Daemon struct {
	cfg           Config
	sensors       platform.Collector
	policy        Policy
	worker        Worker
	fsm           *supervisor.StateMachine
	suspendFailed int // consecutive failed Suspend calls during Draining
}

// New validates cfg and wires the components. Invalid config wraps supervisor.ERR.InvalidParams.
func New(cfg Config, sensors platform.Collector, p Policy, w Worker) (*Daemon, error) {
	if sensors == nil || p == nil || w == nil {
		return nil, fmt.Errorf("%w: collector, policy, and worker are required", supervisor.ERR.InvalidParams)
	}
	if cfg.PollInterval < 0 || cfg.DrainTimeout < 0 {
		return nil, fmt.Errorf("%w: PollInterval and DrainTimeout must be >= 0", supervisor.ERR.InvalidParams)
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = defaultPollInterval
	}
	if cfg.DrainTimeout == 0 {
		cfg.DrainTimeout = defaultDrainTimeout
	}
	if !(cfg.MinIdleSeconds >= 0) {
		return nil, fmt.Errorf("%w: MinIdleSeconds must be >= 0, got %v", supervisor.ERR.InvalidParams, cfg.MinIdleSeconds)
	}
	if cfg.OnError == nil {
		cfg.OnError = func(err error) { log.Printf("antseed-idle-guard: %v", err) }
	}
	return &Daemon{cfg: cfg, sensors: sensors, policy: p, worker: w, fsm: supervisor.NewStateMachine()}, nil
}

// State returns the current state machine state.
func (d *Daemon) State() supervisor.State {
	return d.fsm.State()
}

// observation is one reading of the host. When a reading fails, err is set and idle and eligible
// stay false, so the daemon fails closed: it treats the user as active and the policy as not met.
type observation struct {
	idle     bool
	eligible bool
	err      error
}

func (d *Daemon) observe() observation {
	idle, err := d.sensors.IdleSeconds()
	if err != nil {
		return observation{err: fmt.Errorf("read idle time: %w", err)}
	}
	ac, err := d.sensors.OnACPower()
	if err != nil {
		return observation{err: fmt.Errorf("read power source: %w", err)}
	}
	thermal, err := d.sensors.ThermalPressure()
	if err != nil {
		return observation{err: fmt.Errorf("read thermal pressure: %w", err)}
	}
	// Battery is informational and not part of the policy, so a missing reading is not fatal.
	battery, err := d.sensors.BatteryPercent()
	if err != nil {
		battery = 0
	}
	eligible, err := d.policy.Evaluate(policy.SystemMetrics{
		IdleSeconds:     idle,
		OnACPower:       ac,
		ThermalPressure: thermal,
		BatteryPercent:  battery,
	})
	if err != nil {
		return observation{err: fmt.Errorf("evaluate policy: %w", err)}
	}
	return observation{idle: idle >= d.cfg.MinIdleSeconds, eligible: eligible}
}

// Step runs one poll: it reads the host and moves the state machine, starting, draining, or
// suspending the worker as needed. Read errors are returned after the transition for the poll.
func (d *Daemon) Step() error {
	obs := d.observe()
	var err error
	switch d.fsm.State() {
	case supervisor.StateSleeping:
		if obs.idle {
			err = d.apply(supervisor.EventIdleDetected)
		}
	case supervisor.StateEvaluating:
		err = d.evaluating(obs)
	case supervisor.StateRunning:
		err = d.running(obs)
	case supervisor.StateDraining:
		err = d.drain()
	case supervisor.StateSuspended:
		err = d.suspended(obs)
	}
	return errors.Join(obs.err, err)
}

// evaluating returns to rest unless the user is idle and the policy passes, then starts the worker.
func (d *Daemon) evaluating(obs observation) error {
	if !obs.idle || !obs.eligible {
		return d.apply(supervisor.EventActivityDetected)
	}
	if err := d.worker.Start(context.Background()); err != nil {
		startErr := fmt.Errorf("start worker: %w", err)
		if rerr := d.apply(supervisor.EventActivityDetected); rerr != nil {
			return errors.Join(startErr, rerr)
		}
		return startErr
	}
	return d.apply(supervisor.EventEvaluatePassed)
}

// running keeps the worker going while the user is idle and eligible. Otherwise it drains.
// A worker that exited on its own is reported as an error, then the drain completes at once.
func (d *Daemon) running(obs observation) error {
	if obs.idle && obs.eligible && !d.worker.Exited() {
		return nil
	}
	if err := d.apply(supervisor.EventActivityDetected); err != nil {
		return err
	}
	var crash error
	if d.worker.Exited() {
		crash = errors.New("worker exited unexpectedly")
	}
	return errors.Join(crash, d.drain())
}

// drain gives the worker DrainTimeout to exit. If it is still running, it is frozen with SIGSTOP
// and the state moves to Suspended. If the freeze fails, the state stays at Draining and the next
// poll retries. After maxSuspendFailures consecutive failures the worker is stopped instead.
func (d *Daemon) drain() error {
	if d.worker.Exited() {
		d.suspendFailed = 0
		return d.apply(supervisor.EventDrainComplete)
	}
	exited, err := d.worker.TryDrain(d.cfg.DrainTimeout)
	if err != nil {
		return fmt.Errorf("drain worker: %w", err)
	}
	if exited {
		d.suspendFailed = 0
		return d.apply(supervisor.EventDrainComplete)
	}
	if err := d.worker.Suspend(); err != nil {
		d.suspendFailed++
		if d.suspendFailed < maxSuspendFailures {
			return fmt.Errorf("suspend worker after drain timeout (failure %d of %d, retrying next poll): %w",
				d.suspendFailed, maxSuspendFailures, err)
		}
		if stopErr := d.worker.Stop(); stopErr != nil {
			// Keep the failure count at the limit so the next poll tries the stop again.
			return fmt.Errorf("stop worker after %d failed suspends: %w", d.suspendFailed, errors.Join(err, stopErr))
		}
		d.suspendFailed = 0
		return errors.Join(fmt.Errorf("stopped worker after %d failed suspends: %w", maxSuspendFailures, err),
			d.apply(supervisor.EventDrainComplete))
	}
	d.suspendFailed = 0
	return d.apply(supervisor.EventDrainTimeout)
}

// suspended stays frozen until the host is idle and eligible again. Then it stops the frozen
// worker, so the next start is clean.
func (d *Daemon) suspended(obs observation) error {
	if !obs.idle || !obs.eligible {
		return nil
	}
	if err := d.worker.Stop(); err != nil {
		return fmt.Errorf("stop suspended worker: %w", err)
	}
	return d.apply(supervisor.EventResume)
}

func (d *Daemon) apply(ev supervisor.Event) error {
	if err := d.fsm.Apply(ev); err != nil {
		return fmt.Errorf("state machine: %w", err)
	}
	return nil
}

// Run polls every PollInterval until ctx is cancelled. Step errors go to OnError and do not stop
// the loop. On cancellation it stops the worker and returns the state machine to Sleeping.
func (d *Daemon) Run(ctx context.Context) error {
	ticker := time.NewTicker(d.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return d.shutdown()
		case <-ticker.C:
			if err := d.Step(); err != nil {
				d.cfg.OnError(err)
			}
		}
	}
}

// shutdown kills any running worker, then walks the state machine back to Sleeping.
func (d *Daemon) shutdown() error {
	var errs []error
	if err := d.worker.Stop(); err != nil {
		errs = append(errs, fmt.Errorf("stop worker: %w", err))
	}
	var err error
	switch d.fsm.State() {
	case supervisor.StateEvaluating:
		err = d.apply(supervisor.EventActivityDetected)
	case supervisor.StateRunning:
		if err = d.apply(supervisor.EventActivityDetected); err == nil {
			err = d.apply(supervisor.EventDrainComplete)
		}
	case supervisor.StateDraining:
		err = d.apply(supervisor.EventDrainComplete)
	case supervisor.StateSuspended:
		err = d.apply(supervisor.EventResume)
	}
	if err != nil {
		errs = append(errs, err)
	}
	d.suspendFailed = 0
	return errors.Join(errs...)
}
