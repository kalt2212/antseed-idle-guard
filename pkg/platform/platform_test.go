//go:build !darwin

package platform

import (
	"errors"
	"math"
	"testing"

	"github.com/kalt2212/antseed-idle-guard/pkg/policy"
	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

var stubEnvKeys = []string{envIdleSeconds, envOnAC, envThermal, envBatteryPercent}

// clearStubEnv blanks the stub variables for one test. An empty value counts as unset.
func clearStubEnv(t *testing.T) {
	t.Helper()
	for _, k := range stubEnvKeys {
		t.Setenv(k, "")
	}
}

func TestStubReturnsConfiguredMetrics(t *testing.T) {
	want := StubMetrics{IdleSeconds: 420, OnACPower: false, Thermal: policy.ThermalHeavy, BatteryPercent: 37.5}
	s, err := NewStubCollector(want)
	if err != nil {
		t.Fatalf("NewStubCollector error: %v", err)
	}
	var c Collector = s

	idle, err := c.IdleSeconds()
	if err != nil || idle != want.IdleSeconds {
		t.Fatalf("IdleSeconds = %v, %v; want %v", idle, err, want.IdleSeconds)
	}
	ac, err := c.OnACPower()
	if err != nil || ac != want.OnACPower {
		t.Fatalf("OnACPower = %v, %v; want %v", ac, err, want.OnACPower)
	}
	th, err := c.ThermalPressure()
	if err != nil || th != want.Thermal {
		t.Fatalf("ThermalPressure = %v, %v; want %v", th, err, want.Thermal)
	}
	bat, err := c.BatteryPercent()
	if err != nil || bat != want.BatteryPercent {
		t.Fatalf("BatteryPercent = %v, %v; want %v", bat, err, want.BatteryPercent)
	}
}

func TestStubRejectsInvalidConfig(t *testing.T) {
	base := StubMetrics{IdleSeconds: 10, OnACPower: true, Thermal: policy.ThermalNominal, BatteryPercent: 50}
	cases := map[string]func(m *StubMetrics){
		"negative idle":        func(m *StubMetrics) { m.IdleSeconds = -1 },
		"infinite idle":        func(m *StubMetrics) { m.IdleSeconds = math.Inf(1) },
		"battery below 0":      func(m *StubMetrics) { m.BatteryPercent = -0.5 },
		"battery above 100":    func(m *StubMetrics) { m.BatteryPercent = 100.5 },
		"thermal out of range": func(m *StubMetrics) { m.Thermal = policy.ThermalPressure(7) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := base
			mutate(&m)
			_, err := NewStubCollector(m)
			if !errors.Is(err, supervisor.ERR.InvalidParams) {
				t.Fatalf("error = %v, want ERR.InvalidParams", err)
			}
		})
	}
}

func TestStubSetErrorPropagates(t *testing.T) {
	s, err := NewStubCollector(StubMetrics{IdleSeconds: 1, Thermal: policy.ThermalNominal, BatteryPercent: 90})
	if err != nil {
		t.Fatalf("NewStubCollector error: %v", err)
	}
	boom := errors.New("sensor offline")
	s.SetError(boom)
	if _, err := s.IdleSeconds(); !errors.Is(err, boom) {
		t.Fatalf("IdleSeconds error = %v, want %v", err, boom)
	}
	if _, err := s.OnACPower(); !errors.Is(err, boom) {
		t.Fatalf("OnACPower error = %v, want %v", err, boom)
	}
	if _, err := s.ThermalPressure(); !errors.Is(err, boom) {
		t.Fatalf("ThermalPressure error = %v, want %v", err, boom)
	}
	if _, err := s.BatteryPercent(); !errors.Is(err, boom) {
		t.Fatalf("BatteryPercent error = %v, want %v", err, boom)
	}
	s.SetError(nil)
	if _, err := s.IdleSeconds(); err != nil {
		t.Fatalf("IdleSeconds after clearing error = %v", err)
	}
}

func TestStubFromEnvDefaults(t *testing.T) {
	clearStubEnv(t)
	s, err := NewStubFromEnv()
	if err != nil {
		t.Fatalf("NewStubFromEnv error: %v", err)
	}
	if idle, _ := s.IdleSeconds(); idle != 3600 {
		t.Fatalf("default idle = %v, want 3600", idle)
	}
	if ac, _ := s.OnACPower(); !ac {
		t.Fatal("default OnACPower = false, want true")
	}
	if th, _ := s.ThermalPressure(); th != policy.ThermalNominal {
		t.Fatalf("default thermal = %v, want Nominal", th)
	}
	if bat, _ := s.BatteryPercent(); bat != 100 {
		t.Fatalf("default battery = %v, want 100", bat)
	}
}

func TestStubFromEnvOverrides(t *testing.T) {
	clearStubEnv(t)
	t.Setenv(envIdleSeconds, "900")
	t.Setenv(envOnAC, "false")
	t.Setenv(envThermal, "Heavy")
	t.Setenv(envBatteryPercent, "42")
	s, err := NewStubFromEnv()
	if err != nil {
		t.Fatalf("NewStubFromEnv error: %v", err)
	}
	if idle, _ := s.IdleSeconds(); idle != 900 {
		t.Fatalf("idle = %v, want 900", idle)
	}
	if ac, _ := s.OnACPower(); ac {
		t.Fatal("OnACPower = true, want false")
	}
	if th, _ := s.ThermalPressure(); th != policy.ThermalHeavy {
		t.Fatalf("thermal = %v, want Heavy", th)
	}
	if bat, _ := s.BatteryPercent(); bat != 42 {
		t.Fatalf("battery = %v, want 42", bat)
	}
}

func TestStubFromEnvInvalidReturnsInvalidParams(t *testing.T) {
	cases := map[string][2]string{
		"bad idle":    {envIdleSeconds, "soon"},
		"bad on-ac":   {envOnAC, "maybe"},
		"bad thermal": {envThermal, "Burning"},
		"bad battery": {envBatteryPercent, "150"},
	}
	for name, kv := range cases {
		t.Run(name, func(t *testing.T) {
			clearStubEnv(t)
			t.Setenv(kv[0], kv[1])
			_, err := NewStubFromEnv()
			if !errors.Is(err, supervisor.ERR.InvalidParams) {
				t.Fatalf("error = %v, want ERR.InvalidParams", err)
			}
		})
	}
}
