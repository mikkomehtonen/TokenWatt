package factory

import (
	"testing"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
	"tokenwatt/internal/telemetry"
)

func TestNewHonorsIndependentCollectorSwitches(t *testing.T) {
	cfg := config.Default()
	cfg.Collectors.Synthetic.Enabled = false
	cfg.Collectors.NVML.Enabled = false
	cfg.Collectors.HWMon.Enabled = false
	if collectors := New(cfg, clock.NewReal()); len(collectors) != 0 {
		t.Fatalf("disabled collectors = %d", len(collectors))
	}

	cfg.Collectors.Synthetic.Enabled = true
	collectors := New(cfg, clock.NewReal())
	if len(collectors) != 1 || collectors[0].Source().Type != model.SourceTypeSynthetic {
		t.Fatalf("synthetic-only collectors = %+v", collectors)
	}
	closeCollectors(t, collectors)

	cfg.Collectors.Synthetic.Enabled = false
	cfg.Collectors.NVML.Enabled = true
	cfg.Collectors.HWMon.Enabled = true
	collectors = New(cfg, clock.NewReal())
	if len(collectors) != 2 || collectors[0].Source().Type != model.SourceTypeNVML || collectors[1].Source().Type != model.SourceTypeHWMon {
		t.Fatalf("hardware-only collectors = %+v", collectors)
	}
	closeCollectors(t, collectors)
}

func closeCollectors(t *testing.T, collectors []telemetry.Collector) {
	t.Helper()
	for _, collector := range collectors {
		if err := collector.Close(); err != nil {
			t.Errorf("close %s: %v", collector.Source().ID, err)
		}
	}
}
