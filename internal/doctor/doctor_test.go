package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"tokenwatt/internal/model"
	"tokenwatt/internal/telemetry"
)

type fakeCollector struct {
	source       model.Source
	devices      []model.Device
	samples      []model.Sample
	discoveryErr error
	pollErr      error
	capabilities []model.Capability
	details      map[string]any
	pollCalls    int
	closeCalls   int
}

func (f *fakeCollector) Source() model.Source    { return f.source }
func (f *fakeCollector) Interval() time.Duration { return time.Second }
func (f *fakeCollector) DiscoveryTimeout() time.Duration {
	return time.Second
}
func (f *fakeCollector) PollTimeout() time.Duration { return time.Second }
func (f *fakeCollector) Close() error {
	f.closeCalls++
	return nil
}
func (f *fakeCollector) Discover(context.Context) ([]model.Device, error) {
	return f.devices, f.discoveryErr
}
func (f *fakeCollector) Poll(context.Context) ([]model.Sample, error) {
	f.pollCalls++
	return f.samples, f.pollErr
}
func (f *fakeCollector) Capabilities() []model.Capability { return f.capabilities }
func (f *fakeCollector) DiagnosticDetails() (map[string]any, []error) {
	return f.details, nil
}

func fakeDevice(source model.Source) model.Device {
	device := model.Device{
		ID: "nvml:GPU-a", SourceID: source.ID, Kind: "gpu", Name: "Test GPU",
		Presence: model.PresencePresent, IdentityQuality: model.IdentityStable,
		Metadata: map[string]any{"uuid": "GPU-a"},
	}
	device.Channels = []model.Channel{
		{ID: device.ID + ":power", DeviceID: device.ID, SourceID: source.ID, Metric: model.MetricPower, Unit: model.UnitWatts, PowerScope: model.PowerScopeGPUBoard},
		{ID: device.ID + ":energy_total", DeviceID: device.ID, SourceID: source.ID, Metric: model.MetricEnergy, Unit: model.UnitWattHours, PowerScope: model.PowerScopeGPUBoard},
	}
	return device
}

func fakeSample(device model.Device, channel int, status model.MetricStatus, value *float64) model.Sample {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	metric := model.Metric{Unit: device.Channels[channel].Unit, PowerScope: device.Channels[channel].PowerScope, Status: status, Nature: model.NatureMeasured}
	if status == model.MetricValid {
		metric.Value = value
	}
	if channel == 1 {
		metric.CounterEpoch = "counter-1"
	}
	return model.Sample{
		SchemaVersion: model.SchemaVersion,
		Source:        model.Source{ID: device.SourceID, Type: model.SourceTypeNVML, Name: "NVIDIA NVML"},
		DeviceID:      device.ID, Channel: device.Channels[channel], ObservedAt: now, ReceivedAt: now,
		Sequence: 1, Epoch: 1, Metric: metric,
	}
}

func TestRunCollectsNormalizesAndCloses(t *testing.T) {
	source := model.Source{ID: "nvml", Type: model.SourceTypeNVML, Name: "NVIDIA NVML"}
	device := fakeDevice(source)
	value := 12.5
	collector := &fakeCollector{
		source: source, devices: []model.Device{device},
		samples:      []model.Sample{fakeSample(device, 0, model.MetricValid, &value), fakeSample(device, 1, model.MetricUnsupported, nil)},
		capabilities: []model.Capability{{ID: "gpu_count", Status: model.CapabilityAvailable}},
		details:      map[string]any{"library_available": true},
	}
	report := Run(context.Background(), []telemetry.Collector{collector})
	if report.Status != "ok" || len(report.Sources) != 1 || len(report.Sources[0].Samples) != 2 {
		t.Fatalf("report = %+v", report)
	}
	if collector.pollCalls != 1 || collector.closeCalls != 1 {
		t.Fatalf("poll/close calls = %d/%d", collector.pollCalls, collector.closeCalls)
	}
	assertDoctorFormats(t, report)
}

func assertDoctorFormats(t *testing.T, report Report) {
	t.Helper()
	var jsonOutput bytes.Buffer
	if err := WriteJSON(&jsonOutput, report); err != nil {
		t.Fatal(err)
	}
	var decoded Report
	if err := json.Unmarshal(jsonOutput.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Sources[0].Samples[0].Metric.Value == nil || *decoded.Sources[0].Samples[0].Metric.Value != 12.5 {
		t.Fatalf("JSON sample = %+v", decoded.Sources[0].Samples[0])
	}
	var human bytes.Buffer
	if err := WriteHuman(&human, report); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(human.String(), "nvml:GPU-a:power: valid 12.5 W") || !strings.Contains(human.String(), "gpu_count: available") {
		t.Fatalf("human report = %s", human.String())
	}
}

func TestWriteHumanIncludesIdentityReason(t *testing.T) {
	source := model.Source{ID: "hwmon", Type: model.SourceTypeHWMon, Name: "Linux hwmon"}
	device := fakeDevice(source)
	device.ID = "hwmon:usb:0000:00:14.0:12.2:1b1c:1c1f"
	device.IdentityQuality = model.IdentityTopology
	device.IdentityReason = "host-local PCI/USB topology identity"
	report := Report{Sources: []SourceReport{{Source: source, Devices: []model.Device{device}}}}
	var output bytes.Buffer
	if err := WriteHuman(&output, report); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "[present, topology]") || !strings.Contains(output.String(), "identity: host-local PCI/USB topology identity") {
		t.Fatalf("human report = %s", output.String())
	}
}

func TestRunDiscoveryFailureStillPollsAndReportsPartialData(t *testing.T) {
	source := model.Source{ID: "nvml", Type: model.SourceTypeNVML, Name: "NVIDIA NVML"}
	device := fakeDevice(source)
	value := 4.0
	collector := &fakeCollector{
		source: source, devices: []model.Device{device}, discoveryErr: errors.New("partial discovery"),
		samples: []model.Sample{fakeSample(device, 0, model.MetricValid, &value)},
	}
	report := Run(context.Background(), []telemetry.Collector{collector})
	if report.Status != "degraded" || !report.Sources[0].DiscoveryFailed || report.Sources[0].PollFailed {
		t.Fatalf("partial report = %+v", report)
	}
	if collector.pollCalls != 1 || len(report.Sources[0].Samples) != 1 {
		t.Fatalf("polling was not attempted after discovery failure")
	}
}

func TestRunReportsUnavailableSource(t *testing.T) {
	source := model.Source{ID: "hwmon", Type: model.SourceTypeHWMon, Name: "Linux hwmon"}
	collector := &fakeCollector{source: source, pollErr: errors.New("sysfs unavailable")}
	report := Run(context.Background(), []telemetry.Collector{collector})
	if report.Status != "unavailable" || report.Sources[0].Status != "unavailable" || !report.Sources[0].PollFailed {
		t.Fatalf("unavailable report = %+v", report)
	}
	var output bytes.Buffer
	if err := WriteJSON(&output, report); err != nil {
		t.Fatal(err)
	}
}
