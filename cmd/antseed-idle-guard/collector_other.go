//go:build !darwin

package main

import (
	"log"

	"github.com/kalt2212/antseed-idle-guard/pkg/platform"
)

// newCollector returns synthetic metrics from the PLATFORM_STUB_* variables. Real sensors exist only on macOS.
func newCollector() (platform.Collector, error) {
	s, err := platform.NewStubFromEnv()
	if err != nil {
		return nil, err
	}
	log.Printf("antseed-idle-guard: warning: non-macOS build, using synthetic metrics from PLATFORM_STUB_* variables")
	return s, nil
}
