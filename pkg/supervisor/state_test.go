package supervisor

import (
	"errors"
	"sync"
	"testing"
)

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
		{EventEvaluatePassed, StateDraining},
		{EventDrainComplete, StateSuspended},
		{EventResume, StateSleeping},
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

func TestActivityDuringEvaluationReturnsToRunning(t *testing.T) {
	m := NewStateMachine()
	must(t, m.Apply(EventIdleDetected))
	must(t, m.Apply(EventActivityDetected))
	if got := m.State(); got != StateRunning {
		t.Fatalf("state = %v, want %v", got, StateRunning)
	}
}

func TestDrainTimeoutSuspends(t *testing.T) {
	m := NewStateMachine()
	must(t, m.Apply(EventIdleDetected))
	must(t, m.Apply(EventEvaluatePassed))
	must(t, m.Apply(EventDrainTimeout))
	if got := m.State(); got != StateSuspended {
		t.Fatalf("state = %v, want %v", got, StateSuspended)
	}
}

func TestInvalidTransitionReturnsInvalidParams(t *testing.T) {
	m := NewStateMachine()
	err := m.Apply(EventResume)
	if !errors.Is(err, ERR.InvalidParams) {
		t.Fatalf("error = %v, want ERR.InvalidParams", err)
	}
	if got := m.State(); got != StateSleeping {
		t.Fatalf("state changed on invalid transition: %v", got)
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
	case StateSleeping, StateEvaluating, StateRunning:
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
