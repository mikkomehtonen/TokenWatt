//go:build hardware

package nvml

import (
	"context"
	"os"
	"testing"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
)

// TestRealNVMLHardware is an M2B check. It is excluded from normal tests and
// additionally requires TOKENWATT_REAL_HARDWARE=1 so a hardware-tagged CI job
// cannot accidentally fail merely because the tag was enabled globally.
func TestRealNVMLHardware(t *testing.T) {
	if os.Getenv("TOKENWATT_REAL_HARDWARE") != "1" {
		t.Skip("set TOKENWATT_REAL_HARDWARE=1 to run physical NVML validation")
	}
	cfg := config.Default().Collectors.NVML
	collector := New(cfg, clock.NewReal())
	defer func() {
		if err := collector.Close(); err != nil {
			t.Errorf("close NVML collector: %v", err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	devices, err := collector.Discover(ctx)
	if err != nil {
		t.Fatalf("real NVML discovery: %v", err)
	}
	if len(devices) == 0 {
		t.Fatal("real NVML discovery returned no GPUs")
	}
	samples, err := collector.Poll(ctx)
	if err != nil {
		t.Fatalf("real NVML poll: %v", err)
	}
	if len(samples) == 0 {
		t.Fatal("real NVML poll returned no samples")
	}
	for _, device := range devices {
		if err := device.Validate(); err != nil {
			t.Errorf("invalid real device %s: %v", device.ID, err)
		}
		t.Logf("GPU %s (%s), identity=%s, PCI=%s", device.ID, device.Name, device.IdentityQuality, device.PCIAddress)
	}
	for _, sample := range samples {
		if err := sample.Validate(); err != nil {
			t.Errorf("invalid real sample %s: %v", sample.Channel.ID, err)
		}
	}
	t.Logf("collected %d NVML samples across %d GPUs", len(samples), len(devices))
}
