package policy

import (
	"errors"
	"testing"

	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

func mustEvaluator(t *testing.T, cfg PolicyConfig) *Evaluator {
	t.Helper()
	e, err := NewEvaluator(cfg)
	if err != nil {
		t.Fatalf("NewEvaluator(%+v) error: %v", cfg, err)
	}
	return e
}

func defaultConfig() PolicyConfig {
	return PolicyConfig{MinIdleSeconds: 300, RequireAC: true, MaxThermalPressure: ThermalModerate}
}

func TestUnderMinIdleIsFalse(t *testing.T) {
	e := mustEvaluator(t, defaultConfig())
	got, err := e.Evaluate(SystemMetrics{IdleSeconds: 299.9, OnACPower: true, ThermalPressure: ThermalNominal, BatteryPercent: 100})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Fatal("Evaluate under min idle = true, want false")
	}
}

func TestOverMinIdleOnACNominalIsTrue(t *testing.T) {
	e := mustEvaluator(t, defaultConfig())
	got, err := e.Evaluate(SystemMetrics{IdleSeconds: 300, OnACPower: true, ThermalPressure: ThermalNominal, BatteryPercent: 100})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Fatal("Evaluate over min idle on AC with nominal thermal = false, want true")
	}
}

func TestOnBatteryWithRequireACIsFalse(t *testing.T) {
	e := mustEvaluator(t, defaultConfig())
	got, err := e.Evaluate(SystemMetrics{IdleSeconds: 1000, OnACPower: false, ThermalPressure: ThermalNominal, BatteryPercent: 80})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got {
		t.Fatal("Evaluate on battery with RequireAC = true = true, want false")
	}
}

func TestOnBatteryWithoutRequireACIsTrue(t *testing.T) {
	cfg := defaultConfig()
	cfg.RequireAC = false
	e := mustEvaluator(t, cfg)
	got, err := e.Evaluate(SystemMetrics{IdleSeconds: 1000, OnACPower: false, ThermalPressure: ThermalNominal, BatteryPercent: 80})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got {
		t.Fatal("Evaluate on battery with RequireAC = false = false, want true")
	}
}

func TestHighThermalPressureIsFalse(t *testing.T) {
	e := mustEvaluator(t, defaultConfig())
	for _, p := range []ThermalPressure{ThermalHeavy, ThermalTrapping} {
		got, err := e.Evaluate(SystemMetrics{IdleSeconds: 1000, OnACPower: true, ThermalPressure: p, BatteryPercent: 100})
		if err != nil {
			t.Fatalf("thermal %v: unexpected error: %v", p, err)
		}
		if got {
			t.Fatalf("Evaluate with thermal %v and max %v = true, want false", p, ThermalModerate)
		}
	}
}

func TestInvalidParamsReturnInvalidParams(t *testing.T) {
	cases := []struct {
		name string
		run  func() error
	}{
		{"negative MinIdleSeconds", func() error {
			_, err := NewEvaluator(PolicyConfig{MinIdleSeconds: -1, MaxThermalPressure: ThermalNominal})
			return err
		}},
		{"out of range MaxThermalPressure", func() error {
			_, err := NewEvaluator(PolicyConfig{MinIdleSeconds: 300, MaxThermalPressure: ThermalPressure(9)})
			return err
		}},
		{"negative IdleSeconds", func() error {
			e, nerr := NewEvaluator(defaultConfig())
			if nerr != nil {
				return nerr
			}
			_, err := e.Evaluate(SystemMetrics{IdleSeconds: -5, OnACPower: true, ThermalPressure: ThermalNominal, BatteryPercent: 50})
			return err
		}},
		{"battery above 100", func() error {
			e, nerr := NewEvaluator(defaultConfig())
			if nerr != nil {
				return nerr
			}
			_, err := e.Evaluate(SystemMetrics{IdleSeconds: 500, OnACPower: true, ThermalPressure: ThermalNominal, BatteryPercent: 101})
			return err
		}},
		{"negative battery", func() error {
			e, nerr := NewEvaluator(defaultConfig())
			if nerr != nil {
				return nerr
			}
			_, err := e.Evaluate(SystemMetrics{IdleSeconds: 500, OnACPower: true, ThermalPressure: ThermalNominal, BatteryPercent: -1})
			return err
		}},
		{"out of range ThermalPressure", func() error {
			e, nerr := NewEvaluator(defaultConfig())
			if nerr != nil {
				return nerr
			}
			_, err := e.Evaluate(SystemMetrics{IdleSeconds: 500, OnACPower: true, ThermalPressure: ThermalPressure(-1), BatteryPercent: 50})
			return err
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.run()
			if !errors.Is(err, supervisor.ERR.InvalidParams) {
				t.Fatalf("error = %v, want ERR.InvalidParams", err)
			}
		})
	}
}
