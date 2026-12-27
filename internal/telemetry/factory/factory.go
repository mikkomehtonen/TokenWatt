// Package factory constructs the collectors selected by configuration.
package factory

import (
	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/telemetry"
	"tokenwatt/internal/telemetry/hwmon"
	"tokenwatt/internal/telemetry/nvml"
	"tokenwatt/internal/telemetry/simulate"
)

// New constructs enabled collectors. Construction does not start goroutines or
// open the HTTP listener; hardware libraries and sysfs are accessed on collection.
func New(cfg config.Config, clockImpl clock.Clock) []telemetry.Collector {
	collectors := make([]telemetry.Collector, 0, 3)
	if cfg.Collectors.Synthetic.Enabled {
		collectors = append(collectors, simulate.New(cfg.Collectors.Synthetic, clockImpl))
	}
	if cfg.Collectors.NVML.Enabled {
		collectors = append(collectors, nvml.New(cfg.Collectors.NVML, clockImpl))
	}
	if cfg.Collectors.HWMon.Enabled {
		collectors = append(collectors, hwmon.New(cfg.Collectors.HWMon, clockImpl))
	}
	return collectors
}
