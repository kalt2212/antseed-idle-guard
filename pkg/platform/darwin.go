//go:build darwin

package platform

import (
	"fmt"
	"os/exec"

	"github.com/kalt2212/antseed-idle-guard/pkg/policy"
)

// Runner executes a command and returns its stdout.
type Runner func(name string, args ...string) ([]byte, error)

// DarwinCollector reads metrics from the ioreg and pmset command-line tools. It does not use cgo.
type DarwinCollector struct {
	run Runner
}

// NewDarwinCollector returns a collector that runs the real macOS tools.
func NewDarwinCollector() *DarwinCollector {
	return &DarwinCollector{run: func(name string, args ...string) ([]byte, error) {
		return exec.Command(name, args...).Output()
	}}
}

var _ Collector = (*DarwinCollector)(nil)

// IdleSeconds returns seconds since the last keyboard or pointer event.
func (d *DarwinCollector) IdleSeconds() (float64, error) {
	out, err := d.run("ioreg", "-c", "IOHIDSystem", "-d", "4")
	if err != nil {
		return 0, fmt.Errorf("ioreg: %w", err)
	}
	return ParseHIDIdleSeconds(string(out))
}

// OnACPower reports whether the machine is drawing from AC power.
func (d *DarwinCollector) OnACPower() (bool, error) {
	out, err := d.run("pmset", "-g", "batt")
	if err != nil {
		return false, fmt.Errorf("pmset -g batt: %w", err)
	}
	return ParseOnACPower(string(out))
}

// ThermalPressure returns the thermal level derived from the CPU speed limit.
func (d *DarwinCollector) ThermalPressure() (policy.ThermalPressure, error) {
	out, err := d.run("pmset", "-g", "therm")
	if err != nil {
		return policy.ThermalNominal, fmt.Errorf("pmset -g therm: %w", err)
	}
	return ParseThermalPressure(string(out))
}

// BatteryPercent returns the battery charge. Machines without a battery return an error.
func (d *DarwinCollector) BatteryPercent() (float64, error) {
	out, err := d.run("pmset", "-g", "batt")
	if err != nil {
		return 0, fmt.Errorf("pmset -g batt: %w", err)
	}
	return ParseBatteryPercent(string(out))
}
