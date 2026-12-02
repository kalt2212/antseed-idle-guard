package platform

import (
	"errors"
	"testing"

	"github.com/kalt2212/antseed-idle-guard/pkg/policy"
	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

func TestParseHIDIdleSeconds(t *testing.T) {
	got, err := ParseHIDIdleSeconds(`    | |   "HIDIdleTime" = 1500000000000` + "\n")
	if err != nil || got != 1500 {
		t.Fatalf("ParseHIDIdleSeconds = %v, %v; want 1500", got, err)
	}
	if _, err := ParseHIDIdleSeconds("no idle field here"); err == nil {
		t.Fatal("missing HIDIdleTime returned no error")
	}
}

func TestParseOnACPower(t *testing.T) {
	ac, err := ParseOnACPower("Now drawing from 'AC Power'\n")
	if err != nil || !ac {
		t.Fatalf("AC output = %v, %v; want true", ac, err)
	}
	ac, err = ParseOnACPower("Now drawing from 'Battery Power'\n")
	if err != nil || ac {
		t.Fatalf("battery output = %v, %v; want false", ac, err)
	}
	if _, err := ParseOnACPower("unexpected"); err == nil {
		t.Fatal("unknown power source returned no error")
	}
}

func TestParseBatteryPercent(t *testing.T) {
	got, err := ParseBatteryPercent(" -InternalBattery-0 (id=1)\t85%; charging; 1:02 remaining")
	if err != nil || got != 85 {
		t.Fatalf("ParseBatteryPercent = %v, %v; want 85", got, err)
	}
	if _, err := ParseBatteryPercent("-InternalBattery-0\t150%"); err == nil {
		t.Fatal("percentage above 100 returned no error")
	}
	if _, err := ParseBatteryPercent("No battery"); err == nil {
		t.Fatal("missing percentage returned no error")
	}
}

func TestParseThermalPressure(t *testing.T) {
	cases := []struct {
		out  string
		want policy.ThermalPressure
	}{
		{"CPU_Speed_Limit = 100", policy.ThermalNominal},
		{"CPU_Speed_Limit = 85", policy.ThermalModerate},
		{"CPU_Speed_Limit = 60", policy.ThermalHeavy},
		{"CPU_Speed_Limit = 20", policy.ThermalTrapping},
		{"CPU_Scheduler_Limit = 100", policy.ThermalNominal},
		{"Note: No thermal warning level has been recorded\nNote: No performance warning level has been recorded\n", policy.ThermalNominal},
	}
	for _, c := range cases {
		got, err := ParseThermalPressure(c.out)
		if err != nil || got != c.want {
			t.Fatalf("ParseThermalPressure(%q) = %v, %v; want %v", c.out, got, err, c.want)
		}
	}
}

func TestParseThermalPressureRejectsInvalidOutput(t *testing.T) {
	cases := []string{
		"Error: unable to read thermal state",
		"  Error: pmset failed\n",
		"molten lava",
		"",
		"CPU_Speed_Limit = 9999999999999999999999",
	}
	for _, out := range cases {
		got, err := ParseThermalPressure(out)
		if err == nil {
			t.Fatalf("ParseThermalPressure(%q) = %v, nil; want an error, never a healthy reading", out, got)
		}
	}
}

func TestParseThermalPressureErrorWrapsInvalidParams(t *testing.T) {
	_, err := ParseThermalPressure("Error: pmset failed")
	if !errors.Is(err, supervisor.ERR.InvalidParams) {
		t.Fatalf("error = %v, want ERR.InvalidParams", err)
	}
}

func TestParseThermalNameIsCaseInsensitive(t *testing.T) {
	got, err := ParseThermalName("  hEaVy ")
	if err != nil || got != policy.ThermalHeavy {
		t.Fatalf("ParseThermalName = %v, %v; want Heavy", got, err)
	}
	_, err = ParseThermalName("molten")
	if !errors.Is(err, supervisor.ERR.InvalidParams) {
		t.Fatalf("unknown name error = %v, want ERR.InvalidParams", err)
	}
}
