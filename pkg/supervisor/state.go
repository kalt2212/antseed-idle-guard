// Package supervisor implements the idle-guard state machine.
package supervisor

import (
	"errors"
	"fmt"
	"sync"
)

// ERR.InvalidParams is the sentinel for validation and transition failures.
var ERR = struct{ InvalidParams error }{InvalidParams: errors.New("ERR.InvalidParams")}

// State is the idle guard state. Sleeping means the user is active and the worker is off or suspended.
type State int

const (
	StateSleeping State = iota
	StateEvaluating
	StateRunning
	StateDraining
	StateSuspended
)

func (s State) String() string {
	switch s {
	case StateSleeping:
		return "Sleeping"
	case StateEvaluating:
		return "Evaluating"
	case StateRunning:
		return "Running"
	case StateDraining:
		return "Draining"
	case StateSuspended:
		return "Suspended"
	}
	return fmt.Sprintf("State(%d)", int(s))
}

// Event is an input to the state machine.
type Event int

const (
	EventIdleDetected Event = iota
	EventEvaluatePassed
	EventActivityDetected
	EventDrainTimeout
	EventDrainComplete
	EventResume
)

func (e Event) String() string {
	switch e {
	case EventIdleDetected:
		return "IdleDetected"
	case EventEvaluatePassed:
		return "EvaluatePassed"
	case EventActivityDetected:
		return "ActivityDetected"
	case EventDrainTimeout:
		return "DrainTimeout"
	case EventDrainComplete:
		return "DrainComplete"
	case EventResume:
		return "Resume"
	}
	return fmt.Sprintf("Event(%d)", int(e))
}

// Transition is emitted to subscribers after each successful state change.
type Transition struct {
	From  State
	Event Event
	To    State
}

type key struct {
	from  State
	event Event
}

// transitions is the canonical diagram:
//   Sleeping   --IdleDetected-->       Evaluating
//   Evaluating --EvaluatePassed-->     Running   (policy OK: start worker)
//   Evaluating --ActivityDetected-->   Sleeping  (user back or policy not met: rest)
//   Running    --IdleDetected-->       Running   (still idle)
//   Running    --ActivityDetected-->   Draining  (user active: drain worker)
//   Draining   --DrainComplete-->      Sleeping  (finished in time)
//   Draining   --DrainTimeout-->       Suspended (deadline passed: SIGSTOP)
//   Suspended  --Resume-->             Sleeping  (clean restart)
var transitions = map[key]State{
	{StateSleeping, EventIdleDetected}:     StateEvaluating,
	{StateEvaluating, EventEvaluatePassed}: StateRunning,
	{StateEvaluating, EventActivityDetected}: StateSleeping,
	{StateRunning, EventIdleDetected}:      StateRunning,
	{StateRunning, EventActivityDetected}:  StateDraining,
	{StateDraining, EventDrainComplete}:    StateSleeping,
	{StateDraining, EventDrainTimeout}:     StateSuspended,
	{StateSuspended, EventResume}:          StateSleeping,
}

// StateMachine is safe for concurrent use.
type StateMachine struct {
	mu          sync.Mutex
	state       State
	subscribers map[int]chan Transition
	nextID      int
}

// NewStateMachine returns a machine in StateSleeping.
func NewStateMachine() *StateMachine {
	return &StateMachine{state: StateSleeping, subscribers: map[int]chan Transition{}}
}

// State returns the current state.
func (m *StateMachine) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// Apply performs the transition for event, or returns an error wrapping ERR.InvalidParams.
func (m *StateMachine) Apply(event Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next, ok := transitions[key{m.state, event}]
	if !ok {
		return fmt.Errorf("%w: event %v not valid in state %v", ERR.InvalidParams, event, m.state)
	}
	t := Transition{From: m.state, Event: event, To: next}
	m.state = next
	for _, ch := range m.subscribers {
		select {
		case ch <- t:
		default:
		}
	}
	return nil
}

// Subscribe returns a buffered channel of transitions and a cancel func.
// Transitions are dropped for subscribers whose buffer is full.
func (m *StateMachine) Subscribe() (<-chan Transition, func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	ch := make(chan Transition, 16)
	m.subscribers[id] = ch
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subscribers, id)
	}
}
