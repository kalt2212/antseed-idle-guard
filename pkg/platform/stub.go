//go:build !darwin

package platform

import (
	"fmt"
	"math"
	"os"
	"strconv"

	"github.com/kalt2212/antseed-idle-guard/pkg/policy"
	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

const (
	envIdleSeconds    = "PLATFORM_STUB_IDLE_SECONDS"
	envOnAC           = "PLATFORM_STUB_ON_AC"
	envThermal        = "PLATFORM_STUB_THERMAL"
	envBatteryPercent = "PLATFORM_STUB_BATTERY_PERCENT"
)

// StubMetrics are the fixed values a StubCollector reports.
type StubMetrics struct {
	IdleSeconds    float64
	OnACPower      bool
	Thermal        policy.ThermalPressure
	BatteryPercent float64
}

// StubCollector returns configured synthetic metrics. It is used on non-macOS hosts and in tests.
type StubCollector struct {
	m   StubMetrics
	err error
}

var _ Collector = (*StubCollector)(nil)

// NewStubCollector validates m and returns a collector that reports it.
// Invalid values wrap supervisor.ERR.InvalidParams.
func NewStubCollector(m StubMetrics) (*StubCollector, error) {
	if !(m.IdleSeconds >= 0) || math.IsInf(m.IdleSeconds, 0) {
		return nil, fmt.Errorf("%w: IdleSeconds must be a finite value >= 0, got %v", supervisor.ERR.InvalidParams, m.IdleSeconds)
	}
	if !(m.BatteryPercent >= 0 && m.BatteryPercent <= 100) {
		return nil, fmt.Errorf("%w: BatteryPercent must be in [0, 100], got %v", supervisor.ERR.InvalidParams, m.BatteryPercent)
	}
	if m.Thermal < policy.ThermalNominal || m.Thermal > policy.ThermalTrapping {
		return nil, fmt.Errorf("%w: Thermal %v out of range", supervisor.ERR.InvalidParams, m.Thermal)
	}
	return &StubCollector{m: m}, nil
}

// NewStubFromEnv builds a stub from environment variables. Unset or empty variables keep these defaults:
// idle 3600 seconds, on AC power, nominal thermal, and 100 percent battery.
// Malformed values wrap supervisor.ERR.InvalidParams.
func NewStubFromEnv() (*StubCollector, error) {
	m := StubMetrics{IdleSeconds: 3600, OnACPower: true, Thermal: policy.ThermalNominal, BatteryPercent: 100}
	if v := os.Getenv(envIdleSeconds); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: %s=%q: %v", supervisor.ERR.InvalidParams, envIdleSeconds, v, err)
		}
		m.IdleSeconds = f
	}
	if v := os.Getenv(envOnAC); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("%w: %s=%q: %v", supervisor.ERR.InvalidParams, envOnAC, v, err)
		}
		m.OnACPower = b
	}
	if v := os.Getenv(envThermal); v != "" {
		t, err := ParseThermalName(v)
		if err != nil {
			return nil, fmt.Errorf("%s=%q: %w", envThermal, v, err)
		}
		m.Thermal = t
	}
	if v := os.Getenv(envBatteryPercent); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: %s=%q: %v", supervisor.ERR.InvalidParams, envBatteryPercent, v, err)
		}
		m.BatteryPercent = f
	}
	return NewStubCollector(m)
}

// SetError makes every subsequent call return err. Pass nil to clear it.
func (s *StubCollector) SetError(err error) {
	s.err = err
}

// IdleSeconds returns the configured idle time.
func (s *StubCollector) IdleSeconds() (float64, error) {
	if s.err != nil {
		return 0, s.err
	}
	return s.m.IdleSeconds, nil
}

// OnACPower returns the configured power source.
func (s *StubCollector) OnACPower() (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	return s.m.OnACPower, nil
}

// ThermalPressure returns the configured thermal level.
func (s *StubCollector) ThermalPressure() (policy.ThermalPressure, error) {
	if s.err != nil {
		return policy.ThermalNominal, s.err
	}
	return s.m.Thermal, nil
}

// BatteryPercent returns the configured charge.
func (s *StubCollector) BatteryPercent() (float64, error) {
	if s.err != nil {
		return 0, s.err
	}
	return s.m.BatteryPercent, nil
}
