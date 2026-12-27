//go:build hardware

package hwmon

import (
	"context"
	"os"
	"testing"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
)

// TestRealHWMonHardware is an M2B check for a supported Corsair PSU. It is
// excluded from normal tests and requires an explicit environment opt-in.
func TestRealHWMonHardware(t *testing.T) {
	if os.Getenv("TOKENWATT_REAL_HARDWARE") != "1" {
		t.Skip("set TOKENWATT_REAL_HARDWARE=1 to run physical hwmon validation")
	}
	cfg := config.Default().Collectors.HWMon
	collector := New(cfg, clock.NewReal())
	defer func() {
		if err := collector.Close(); err != nil {
			t.Errorf("close hwmon collector: %v", err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	devices, err := collector.Discover(ctx)
	if err != nil {
		t.Fatalf("real hwmon discovery: %v", err)
	}
	if len(devices) == 0 {
		t.Fatal("real hwmon discovery returned no supported Corsair PSU")
	}
	samples, err := collector.Poll(ctx)
	if err != nil {
		t.Fatalf("real hwmon poll: %v", err)
	}
	if len(samples) == 0 {
		t.Fatal("real hwmon poll returned no supported channels")
	}
	for _, device := range devices {
		if err := device.Validate(); err != nil {
			t.Errorf("invalid real device %s: %v", device.ID, err)
		}
		t.Logf("PSU %s (%s), identity=%s", device.ID, device.Name, device.IdentityQuality)
	}
	for _, sample := range samples {
		if err := sample.Validate(); err != nil {
			t.Errorf("invalid real sample %s: %v", sample.Channel.ID, err)
		}
		if sample.Metric.PowerScope == model.PowerScopePSUACInputEstimated || sample.Metric.PowerScope == model.PowerScopeSystemACMeasured {
			t.Errorf("hwmon exposed an unmeasured AC power scope: %+v", sample)
		}
	}
	t.Logf("collected %d hwmon samples across %d PSUs", len(samples), len(devices))
}
