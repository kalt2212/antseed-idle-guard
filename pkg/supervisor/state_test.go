package supervisor

import (
	"errors"
	"sync"
	"testing"
)

func drive(t *testing.T, m *StateMachine, events ...Event) {
	t.Helper()
	for _, e := range events {
		must(t, m.Apply(e))
	}
}

func TestNewStartsSleeping(t *testing.T) {
	m := NewStateMachine()
	if got := m.State(); got != StateSleeping {
		t.Fatalf("initial state = %v, want %v", got, StateSleeping)
	}
}

func TestValidTransitionsEmitEvents(t *testing.T) {
	m := NewStateMachine()
	events, cancel := m.Subscribe()
	defer cancel()

	steps := []struct {
		event Event
		want  State
	}{
		{EventIdleDetected, StateEvaluating},
		{EventEvaluatePassed, StateRunning},
		{EventActivityDetected, StateDraining},
		{EventDrainComplete, StateSleeping},
	}
	for _, s := range steps {
		if err := m.Apply(s.event); err != nil {
			t.Fatalf("Apply(%v) error: %v", s.event, err)
		}
		if got := m.State(); got != s.want {
			t.Fatalf("after %v state = %v, want %v", s.event, got, s.want)
		}
		got := <-events
		if got.Event != s.event || got.To != s.want {
			t.Fatalf("event = %+v, want event %v to %v", got, s.event, s.want)
		}
	}
}

func TestEvaluatingActivityReturnsToSleeping(t *testing.T) {
	m := NewStateMachine()
	drive(t, m, EventIdleDetected, EventActivityDetected)
	if got := m.State(); got != StateSleeping {
		t.Fatalf("state = %v, want %v", got, StateSleeping)
	}
}

func TestRunningIdleStaysRunning(t *testing.T) {
	m := NewStateMachine()
	drive(t, m, EventIdleDetected, EventEvaluatePassed, EventIdleDetected)
	if got := m.State(); got != StateRunning {
		t.Fatalf("state = %v, want %v", got, StateRunning)
	}
}

func TestRunningActivityStartsDrain(t *testing.T) {
	m := NewStateMachine()
	drive(t, m, EventIdleDetected, EventEvaluatePassed, EventActivityDetected)
	if got := m.State(); got != StateDraining {
		t.Fatalf("state = %v, want %v", got, StateDraining)
	}
}

func TestDrainTimeoutSuspends(t *testing.T) {
	m := NewStateMachine()
	drive(t, m, EventIdleDetected, EventEvaluatePassed, EventActivityDetected, EventDrainTimeout)
	if got := m.State(); got != StateSuspended {
		t.Fatalf("state = %v, want %v", got, StateSuspended)
	}
}

func TestResumeReturnsToSleeping(t *testing.T) {
	m := NewStateMachine()
	drive(t, m, EventIdleDetected, EventEvaluatePassed, EventActivityDetected, EventDrainTimeout, EventResume)
	if got := m.State(); got != StateSleeping {
		t.Fatalf("state = %v, want %v", got, StateSleeping)
	}
}

func TestInvalidTransitionsReturnInvalidParams(t *testing.T) {
	for _, e := range []Event{EventActivityDetected, EventEvaluatePassed, EventDrainComplete, EventDrainTimeout, EventResume} {
		m := NewStateMachine()
		err := m.Apply(e)
		if !errors.Is(err, ERR.InvalidParams) {
			t.Fatalf("Apply(%v) from Sleeping error = %v, want ERR.InvalidParams", e, err)
		}
		if got := m.State(); got != StateSleeping {
			t.Fatalf("state changed on invalid transition: %v", got)
		}
	}
}

func TestConcurrentApplyKeepsStateConsistent(t *testing.T) {
	m := NewStateMachine()
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = m.Apply(EventIdleDetected)
			_ = m.Apply(EventActivityDetected)
			_ = m.State()
		}()
	}
	wg.Wait()
	switch m.State() {
	case StateSleeping, StateEvaluating:
	default:
		t.Fatalf("unexpected state after concurrent use: %v", m.State())
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
