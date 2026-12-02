// Package platform exposes host metrics to the idle-guard supervisor.
package platform

import "github.com/kalt2212/antseed-idle-guard/pkg/policy"

// Collector reads host metrics. Implementations are platform specific.
type Collector interface {
	IdleSeconds() (float64, error)
	OnACPower() (bool, error)
	ThermalPressure() (policy.ThermalPressure, error)
	BatteryPercent() (float64, error)
}
