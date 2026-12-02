package platform

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/kalt2212/antseed-idle-guard/pkg/policy"
	"github.com/kalt2212/antseed-idle-guard/pkg/supervisor"
)

var (
	hidIdleRe    = regexp.MustCompile(`"HIDIdleTime"\s*=\s*(\d+)`)
	batteryRe    = regexp.MustCompile(`(\d+)%`)
	speedLimitRe = regexp.MustCompile(`CPU_Speed_Limit\s*=\s*(\d+)`)
)

// ParseHIDIdleSeconds extracts HIDIdleTime (nanoseconds) from `ioreg -c IOHIDSystem -d 4` output.
func ParseHIDIdleSeconds(out string) (float64, error) {
	m := hidIdleRe.FindStringSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("HIDIdleTime not found in ioreg output")
	}
	ns, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, fmt.Errorf("parse HIDIdleTime: %w", err)
	}
	return ns / 1e9, nil
}

// ParseOnACPower reads the power source line from `pmset -g batt` output.
func ParseOnACPower(out string) (bool, error) {
	switch {
	case strings.Contains(out, "AC Power"):
		return true, nil
	case strings.Contains(out, "Battery Power"):
		return false, nil
	}
	return false, fmt.Errorf("power source not found in pmset output")
}

// ParseBatteryPercent reads the charge percentage from `pmset -g batt` output.
func ParseBatteryPercent(out string) (float64, error) {
	m := batteryRe.FindStringSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("battery percentage not found in pmset output")
	}
	pct, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, fmt.Errorf("parse battery percentage: %w", err)
	}
	if pct < 0 || pct > 100 {
		return 0, fmt.Errorf("battery percentage %d out of range", pct)
	}
	return float64(pct), nil
}

// ThermalFromSpeedLimit maps a CPU speed limit percentage to a thermal pressure level.
// The thresholds are a heuristic: 100 is nominal, and lower limits mean more throttling.
func ThermalFromSpeedLimit(limit int) policy.ThermalPressure {
	switch {
	case limit >= 100:
		return policy.ThermalNominal
	case limit >= 80:
		return policy.ThermalModerate
	case limit >= 50:
		return policy.ThermalHeavy
	default:
		return policy.ThermalTrapping
	}
}

// ParseThermalPressure reads CPU_Speed_Limit from `pmset -g therm` output.
// Output that names no limit is nominal only when it carries the known "No thermal warning level"
// or "No performance warning level" notes, which macOS prints on an unthrottled machine. Any other
// output without a limit, including "Error:" lines, wraps supervisor.ERR.InvalidParams, so a
// failed read is never reported as a healthy one.
func ParseThermalPressure(out string) (policy.ThermalPressure, error) {
	if strings.HasPrefix(strings.TrimSpace(out), "Error:") {
		return policy.ThermalNominal, fmt.Errorf("%w: pmset reported an error: %s", supervisor.ERR.InvalidParams, strings.TrimSpace(out))
	}
	m := speedLimitRe.FindStringSubmatch(out)
	if m == nil {
		if strings.Contains(out, "No thermal warning level") || strings.Contains(out, "No performance warning level") {
			return policy.ThermalNominal, nil
		}
		return policy.ThermalNominal, fmt.Errorf("%w: unrecognised pmset thermal output", supervisor.ERR.InvalidParams)
	}
	limit, err := strconv.Atoi(m[1])
	if err != nil {
		return policy.ThermalNominal, fmt.Errorf("parse CPU_Speed_Limit: %w", err)
	}
	return ThermalFromSpeedLimit(limit), nil
}

// ParseThermalName converts a name such as "Heavy" to a thermal pressure, ignoring case.
func ParseThermalName(s string) (policy.ThermalPressure, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "nominal":
		return policy.ThermalNominal, nil
	case "moderate":
		return policy.ThermalModerate, nil
	case "heavy":
		return policy.ThermalHeavy, nil
	case "trapping":
		return policy.ThermalTrapping, nil
	}
	return policy.ThermalNominal, fmt.Errorf("%w: unknown thermal pressure %q", supervisor.ERR.InvalidParams, s)
}
