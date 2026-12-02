// Package policy decides whether an Antseed inference node may run based on system metrics.
package policy

import (
	"fmt"
	"math"

	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

// ThermalPressure is an ordered enum; higher values mean more thermal load.
type ThermalPressure int

const (
	ThermalNominal ThermalPressure = iota
	ThermalModerate
	ThermalHeavy
	ThermalTrapping
)

func (t ThermalPressure) String() string {
	switch t {
	case ThermalNominal:
		return "Nominal"
	case ThermalModerate:
		return "Moderate"
	case ThermalHeavy:
		return "Heavy"
	case ThermalTrapping:
		return "Trapping"
	}
	return fmt.Sprintf("ThermalPressure(%d)", int(t))
}

func (t ThermalPressure) valid() bool {
	return t >= ThermalNominal && t <= ThermalTrapping
}

// SystemMetrics is a point-in-time snapshot of the host.
type SystemMetrics struct {
	IdleSeconds     float64
	OnACPower       bool
	ThermalPressure ThermalPressure
	BatteryPercent  float64
}

// PolicyConfig holds the thresholds an idle node must satisfy.
type PolicyConfig struct {
	MinIdleSeconds     float64
	RequireAC          bool
	MaxThermalPressure ThermalPressure
}

// Evaluator applies a PolicyConfig to SystemMetrics.
type Evaluator struct {
	cfg PolicyConfig
}

// NewEvaluator validates cfg and returns an Evaluator. Invalid configs wrap supervisor.ERR.InvalidParams.
func NewEvaluator(cfg PolicyConfig) (*Evaluator, error) {
	if !(cfg.MinIdleSeconds >= 0) {
		return nil, fmt.Errorf("%w: MinIdleSeconds must be >= 0, got %v", supervisor.ERR.InvalidParams, cfg.MinIdleSeconds)
	}
	if !cfg.MaxThermalPressure.valid() {
		return nil, fmt.Errorf("%w: MaxThermalPressure %v out of range", supervisor.ERR.InvalidParams, cfg.MaxThermalPressure)
	}
	return &Evaluator{cfg: cfg}, nil
}

// Evaluate reports whether the node may run under the metrics. Invalid metrics wrap supervisor.ERR.InvalidParams.
func (e *Evaluator) Evaluate(m SystemMetrics) (bool, error) {
	if !(m.IdleSeconds >= 0) || math.IsInf(m.IdleSeconds, 0) {
		return false, fmt.Errorf("%w: IdleSeconds must be a finite value >= 0, got %v", supervisor.ERR.InvalidParams, m.IdleSeconds)
	}
	if !(m.BatteryPercent >= 0 && m.BatteryPercent <= 100) {
		return false, fmt.Errorf("%w: BatteryPercent must be in [0, 100], got %v", supervisor.ERR.InvalidParams, m.BatteryPercent)
	}
	if !m.ThermalPressure.valid() {
		return false, fmt.Errorf("%w: ThermalPressure %v out of range", supervisor.ERR.InvalidParams, m.ThermalPressure)
	}
	if m.IdleSeconds < e.cfg.MinIdleSeconds {
		return false, nil
	}
	if e.cfg.RequireAC && !m.OnACPower {
		return false, nil
	}
	if m.ThermalPressure > e.cfg.MaxThermalPressure {
		return false, nil
	}
	return true, nil
}
