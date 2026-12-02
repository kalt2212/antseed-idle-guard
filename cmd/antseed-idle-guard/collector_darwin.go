//go:build darwin

package main

import "github.com/kalt2212/antseed-idle-guard/pkg/platform"

// newCollector reads real host metrics from ioreg and pmset.
func newCollector() (platform.Collector, error) {
	return platform.NewDarwinCollector(), nil
}
