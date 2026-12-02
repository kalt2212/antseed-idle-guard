package daemon

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kalt2212/antseed-idle-guard/pkg/platform"
	"github.com/kalt2212/antseed-idle-guard/pkg/policy"
	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

type fakeSensors struct {
	idle    float64
	ac      bool
	thermal policy.ThermalPressure
	battery float64
	err     error
}

var _ platform.Collector = (*fakeSensors)(nil)

func (f *fakeSensors) IdleSeconds() (float64, error)                    { return f.idle, f.err }
func (f *fakeSensors) OnACPower() (bool, error)                         { return f.ac, f.err }
func (f *fakeSensors) ThermalPressure() (policy.ThermalPressure, error) { return f.thermal, f.err }
func (f *fakeSensors) BatteryPercent() (float64, error)                 { return f.battery, f.err }

type fakeWorker struct {
	running    bool
	started    bool
	drainExits bool
	drainErr   error
	startErr   error
	stopErr    error
	calls      []string
}

var _ Worker = (*fakeWorker)(nil)

func (w *fakeWorker) Start(ctx context.Context) error {
	w.calls = append(w.calls, "start")
	if w.startErr != nil {
		return w.startErr
	}
	w.running, w.started = true, true
	return nil
}

func (w *fakeWorker) TryDrain(timeout time.Duration) (bool, error) {
	w.calls = append(w.calls, "drain")
	if w.drainErr != nil {
		return false, w.drainErr
	}
	if w.drainExits {
		w.running = false
		return true, nil
	}
	return false, nil
}

func (w *fakeWorker) Suspend() error {
	w.calls = append(w.calls, "suspend")
	return nil
}

func (w *fakeWorker) Stop() error {
	w.calls = append(w.calls, "stop")
	w.running = false
	return w.stopErr
}

func (w *fakeWorker) Exited() bool { return w.started && !w.running }

type harness struct {
	sensors *fakeSensors
	worker  *fakeWorker
	d       *Daemon
	errs    []error
}

func newHarness(t *testing.T, s *fakeSensors, w *fakeWorker) *harness {
	t.Helper()
	eval, err := policy.NewEvaluator(policy.PolicyConfig{MinIdleSeconds: 300, RequireAC: true, MaxThermalPressure: policy.ThermalModerate})
	must(t, err)
	h := &harness{sensors: s, worker: w}
	d, err := New(Config{
		PollInterval:   time.Hour,
		DrainTimeout:   time.Second,
		MinIdleSeconds: 300,
		OnError:        func(err error) { h.errs = append(h.errs, err) },
	}, s, eval, w)
	must(t, err)
	h.d = d
	return h
}

func awaySensors() *fakeSensors {
	return &fakeSensors{idle: 600, ac: true, thermal: policy.ThermalNominal, battery: 90}
}

func step(t *testing.T, d *Daemon) {
	t.Helper()
	if err := d.Step(); err != nil {
		t.Fatalf("Step error: %v", err)
	}
}

func expectState(t *testing.T, d *Daemon, want supervisor.State) {
	t.Helper()
	if got := d.State(); got != want {
		t.Fatalf("state = %v, want %v", got, want)
	}
}

func assertCalls(t *testing.T, w *fakeWorker, want ...string) {
	t.Helper()
	if len(w.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", w.calls, want)
	}
	for i := range want {
		if w.calls[i] != want[i] {
			t.Fatalf("calls = %v, want %v", w.calls, want)
		}
	}
}

func TestStepSleepingToEvaluatingWhenIdle(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{})
	step(t, h.d)
	expectState(t, h.d, supervisor.StateEvaluating)
	assertCalls(t, h.worker)
}

func TestStepStartsWorkerAfterPolicyPasses(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{})
	step(t, h.d)
	step(t, h.d)
	expectState(t, h.d, supervisor.StateRunning)
	assertCalls(t, h.worker, "start")
}

func TestEvaluatingReturnsToSleepOnActivity(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{})
	step(t, h.d)
	h.sensors.idle = 5
	step(t, h.d)
	expectState(t, h.d, supervisor.StateSleeping)
	assertCalls(t, h.worker)
}

func TestEvaluatingRequiresACWhenConfigured(t *testing.T) {
	s := awaySensors()
	s.ac = false
	h := newHarness(t, s, &fakeWorker{})
	step(t, h.d)
	step(t, h.d)
	expectState(t, h.d, supervisor.StateSleeping)
	assertCalls(t, h.worker)
}

func TestEvaluatingRejectsHighThermalPressure(t *testing.T) {
	s := awaySensors()
	s.thermal = policy.ThermalHeavy
	h := newHarness(t, s, &fakeWorker{})
	step(t, h.d)
	step(t, h.d)
	expectState(t, h.d, supervisor.StateSleeping)
	assertCalls(t, h.worker)
}

func TestRunningDrainCompletesToSleeping(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{drainExits: true})
	step(t, h.d)
	step(t, h.d)
	h.sensors.idle = 5
	step(t, h.d)
	expectState(t, h.d, supervisor.StateSleeping)
	assertCalls(t, h.worker, "start", "drain")
}

func TestRunningDrainTimeoutSuspends(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{drainExits: false})
	step(t, h.d)
	step(t, h.d)
	h.sensors.idle = 5
	step(t, h.d)
	expectState(t, h.d, supervisor.StateSuspended)
	assertCalls(t, h.worker, "start", "drain", "suspend")
}

func TestRunningFailsClosedOnSensorError(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{drainExits: true})
	step(t, h.d)
	step(t, h.d)
	h.sensors.err = errors.New("ioreg failed")
	err := h.d.Step()
	if err == nil {
		t.Fatal("Step returned nil for a failed sensor read")
	}
	expectState(t, h.d, supervisor.StateSleeping)
	assertCalls(t, h.worker, "start", "drain")
}

func TestSleepingFailsClosedOnSensorError(t *testing.T) {
	s := awaySensors()
	s.err = errors.New("no sensor")
	h := newHarness(t, s, &fakeWorker{})
	if err := h.d.Step(); err == nil {
		t.Fatal("Step returned nil for a failed sensor read")
	}
	expectState(t, h.d, supervisor.StateSleeping)
	assertCalls(t, h.worker)
}

func TestSuspendedStaysFrozenUntilEligibleThenRestartsClean(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{drainExits: false})
	step(t, h.d)
	step(t, h.d)
	h.sensors.idle = 5
	step(t, h.d)
	expectState(t, h.d, supervisor.StateSuspended)
	step(t, h.d)
	expectState(t, h.d, supervisor.StateSuspended)

	h.sensors.idle = 600
	step(t, h.d)
	expectState(t, h.d, supervisor.StateSleeping)
	assertCalls(t, h.worker, "start", "drain", "suspend", "stop")
}

func TestStartFailureReturnsToSleeping(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{startErr: errors.New("exec failed")})
	step(t, h.d)
	if err := h.d.Step(); err == nil {
		t.Fatal("Step returned nil for a failed start")
	}
	expectState(t, h.d, supervisor.StateSleeping)
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	eval, err := policy.NewEvaluator(policy.PolicyConfig{MinIdleSeconds: 300, MaxThermalPressure: policy.ThermalNominal})
	must(t, err)
	w := &fakeWorker{}
	cases := map[string]struct {
		cfg     Config
		sensors platform.Collector
	}{
		"nil collector":        {Config{}, nil},
		"negative poll":        {Config{PollInterval: -time.Second}, awaySensors()},
		"negative drain":       {Config{DrainTimeout: -time.Second}, awaySensors()},
		"negative min idle":    {Config{MinIdleSeconds: -1}, awaySensors()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := New(c.cfg, c.sensors, eval, w)
			if !errors.Is(err, supervisor.ERR.InvalidParams) {
				t.Fatalf("error = %v, want ERR.InvalidParams", err)
			}
		})
	}
}

func TestRunStopsWorkerOnCancel(t *testing.T) {
	h := newHarness(t, awaySensors(), &fakeWorker{drainExits: true})
	step(t, h.d)
	step(t, h.d)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	must(t, h.d.Run(ctx))
	expectState(t, h.d, supervisor.StateSleeping)
	if h.worker.running {
		t.Fatal("worker still running after shutdown")
	}
	assertCalls(t, h.worker, "start", "stop")
}

func TestRunKeepsPollingAfterErrors(t *testing.T) {
	s := awaySensors()
	s.err = errors.New("sensor offline")
	h := newHarness(t, s, &fakeWorker{})
	h.d.cfg.PollInterval = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	must(t, h.d.Run(ctx))
	if len(h.errs) == 0 {
		t.Fatal("Run reported no step errors while sensors were failing")
	}
	expectState(t, h.d, supervisor.StateSleeping)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
