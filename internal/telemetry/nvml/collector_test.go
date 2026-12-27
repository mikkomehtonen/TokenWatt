package nvml

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
)

type fakeReading struct {
	value float64
	err   error
}

type fakeBackend struct {
	mu          sync.Mutex
	devices     []Device
	discoverErr error
	initErr     error
	readings    map[uintptr]map[MetricKey]fakeReading
	energies    map[uintptr][]uint64
	energyErr   error
	shutdowns   int
}

func (f *fakeBackend) Initialize() error { return f.initErr }
func (f *fakeBackend) Shutdown() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shutdowns++
	return nil
}
func (f *fakeBackend) DriverVersion() (string, error) { return "570.100", nil }
func (f *fakeBackend) Discover() ([]Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Device(nil), f.devices...), f.discoverErr
}
func (f *fakeBackend) Read(device Device, key MetricKey) (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if reading, ok := f.readings[device.Handle][key]; ok {
		return reading.value, reading.err
	}
	return 1, nil
}
func (f *fakeBackend) Energy(device Device) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.energyErr != nil {
		return 0, f.energyErr
	}
	values := f.energies[device.Handle]
	if len(values) == 0 {
		return 0, nil
	}
	value := values[0]
	if len(values) > 1 {
		f.energies[device.Handle] = values[1:]
	}
	return value, nil
}

func testConfig() config.Hardware {
	cfg := config.Default().Collectors.NVML
	cfg.Interval = config.Duration{Duration: time.Second}
	cfg.DiscoveryTimeout = config.Duration{Duration: time.Second}
	cfg.PollTimeout = config.Duration{Duration: time.Second}
	return cfg
}

func testCollector(backend Backend) (*Collector, *clock.Manual) {
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	return NewWithBackend(testConfig(), manual, backend), manual
}

func gpu(handle uintptr, uuid string, index uint32) Device {
	total := uint64(24 * 1024 * 1024 * 1024)
	return Device{Handle: handle, UUID: uuid, Name: "GPU " + uuid, PCI: "0000:01:00.0", Index: index, TotalVRAM: &total, Architecture: "Ada Lovelace"}
}

func discoverAndPoll(t *testing.T, collector *Collector) ([]model.Device, []model.Sample) {
	t.Helper()
	devices, err := collector.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	samples, err := collector.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range samples {
		if err := sample.Validate(); err != nil {
			t.Fatalf("invalid NVML sample %s: %v", sample.Channel.ID, err)
		}
	}
	return devices, samples
}

func sampleByID(samples []model.Sample, deviceID, channel string) model.Sample {
	for _, sample := range samples {
		if sample.DeviceID == deviceID && sample.Channel.ID == deviceID+":"+channel {
			return sample
		}
	}
	return model.Sample{}
}

func TestDiscoverHeterogeneousGPUsAndStableIdentitiesAcrossIndexChanges(t *testing.T) {
	backend := &fakeBackend{devices: []Device{gpu(1, "GPU-a", 0), gpu(2, "GPU-b", 1)}}
	collector, _ := testCollector(backend)
	devices, samples := discoverAndPoll(t, collector)
	if len(devices) != 2 || len(samples) != 28 {
		t.Fatalf("discovered devices/samples = %d/%d", len(devices), len(samples))
	}
	if devices[0].IdentityQuality != model.IdentityStable || devices[0].ID != "nvml:GPU-a" {
		t.Fatalf("GPU identity = %+v", devices[0])
	}
	backend.mu.Lock()
	backend.devices = []Device{gpu(22, "GPU-b", 0), gpu(11, "GPU-a", 1)}
	backend.mu.Unlock()
	devices, _ = discoverAndPoll(t, collector)
	if devices[0].ID != "nvml:GPU-a" || devices[1].ID != "nvml:GPU-b" {
		t.Fatalf("index change altered identities: %+v", devices)
	}
	for _, device := range devices {
		if device.Metadata["index"] == nil {
			t.Fatal("current informational index was not retained")
		}
	}
}

func TestDiscoveryRemovalReappearanceAndDegradedIdentity(t *testing.T) {
	backend := &fakeBackend{devices: []Device{gpu(1, "GPU-a", 0), gpu(2, "GPU-b", 1)}}
	collector, _ := testCollector(backend)
	discoverAndPoll(t, collector)
	backend.mu.Lock()
	backend.devices = backend.devices[1:]
	backend.mu.Unlock()
	devices, _ := discoverAndPoll(t, collector)
	if len(devices) != 1 || devices[0].ID != "nvml:GPU-b" {
		t.Fatalf("removal discovery = %+v", devices)
	}
	backend.mu.Lock()
	backend.devices = []Device{gpu(3, "GPU-a", 0), gpu(2, "GPU-b", 1)}
	backend.mu.Unlock()
	devices, samples := discoverAndPoll(t, collector)
	if len(devices) != 2 {
		t.Fatalf("reappearance devices = %d", len(devices))
	}
	var restored model.Sample
	for _, sample := range samples {
		if sample.DeviceID == "nvml:GPU-a" && sample.Channel.ID == "nvml:GPU-a:power" {
			restored = sample
		}
	}
	if restored.Epoch != 2 {
		t.Fatalf("reappeared GPU epoch = %d, want 2", restored.Epoch)
	}
	backend.mu.Lock()
	backend.devices = []Device{{Handle: 4, Index: 7, Name: "unknown"}}
	backend.mu.Unlock()
	devices, _ = discoverAndPoll(t, collector)
	if len(devices) != 1 || devices[0].IdentityQuality != model.IdentityDegraded || devices[0].ID != "nvml:index:7" {
		t.Fatalf("degraded identity = %+v", devices)
	}
}

func TestMetricFailuresAreIndependentAndZeroIsValid(t *testing.T) {
	backend := &fakeBackend{
		devices: []Device{gpu(1, "GPU-a", 0)},
		readings: map[uintptr]map[MetricKey]fakeReading{1: {
			KeyPower: {value: 123.5}, KeyUtilization: {err: ErrUnsupported},
			KeyMemoryUsed: {err: errors.New("read failed")}, KeyMemoryTotal: {value: -1},
			KeyTemperature: {value: 0}, KeyGraphicsClock: {value: math.NaN()},
		}},
		energyErr: ErrUnsupported,
	}
	collector, _ := testCollector(backend)
	_, samples := discoverAndPoll(t, collector)
	assertMetricFailureSamples(t, samples)
}

func assertMetricFailureSamples(t *testing.T, samples []model.Sample) {
	t.Helper()
	powerValue := 123.5
	zero := 0.0
	tests := []struct {
		channel string
		status  model.MetricStatus
		value   *float64
	}{
		{channel: "power", status: model.MetricValid, value: &powerValue},
		{channel: "utilization", status: model.MetricUnsupported},
		{channel: "memory_used", status: model.MetricInvalid},
		{channel: "temperature", status: model.MetricValid, value: &zero},
		{channel: "graphics_clock", status: model.MetricInvalid},
		{channel: "memory_total", status: model.MetricInvalid},
		{channel: "energy_total", status: model.MetricUnsupported},
	}
	for _, test := range tests {
		sample := sampleByID(samples, "nvml:GPU-a", test.channel)
		if sample.Metric.Status != test.status || !metricValueEqual(sample.Metric.Value, test.value) {
			t.Errorf("%s sample = %+v, want status %s and value %v", test.channel, sample.Metric, test.status, test.value)
		}
	}
}

func metricValueEqual(got, want *float64) bool {
	if want == nil {
		return got == nil
	}
	return got != nil && *got == *want
}

func TestDegradedDuplicateIdentitiesRemainStableAcrossReplacement(t *testing.T) {
	backend := &fakeBackend{devices: []Device{{Handle: 10, Index: 2}, {Handle: 11, Index: 2}}}
	collector, _ := testCollector(backend)
	first, _ := discoverAndPoll(t, collector)
	if len(first) != 2 || first[0].ID == first[1].ID {
		t.Fatalf("duplicate fallback identities = %+v", first)
	}
	backend.mu.Lock()
	backend.devices = []Device{{Handle: 20, Index: 2}, {Handle: 21, Index: 2}}
	backend.mu.Unlock()
	second, _ := discoverAndPoll(t, collector)
	third, _ := discoverAndPoll(t, collector)
	if len(second) != 2 || len(third) != 2 {
		t.Fatalf("replacement device counts = %d/%d", len(second), len(third))
	}
	for i := range second {
		if second[i].ID != third[i].ID {
			t.Fatalf("duplicate replacement identities changed: second=%+v third=%+v", second, third)
		}
	}
}

func TestEnergyCounterConversionResetAndEpoch(t *testing.T) {
	backend := &fakeBackend{devices: []Device{gpu(1, "GPU-a", 0)}, energies: map[uintptr][]uint64{1: {3_600_000, 7_200_000, 1_000_000, 2_000_000}}}
	collector, _ := testCollector(backend)
	_, first := discoverAndPoll(t, collector)
	firstEnergy := sampleByID(first, "nvml:GPU-a", "energy_total")
	if firstEnergy.Metric.Value == nil || *firstEnergy.Metric.Value != 1 || firstEnergy.Metric.CounterEpoch == "" {
		t.Fatalf("first energy = %+v", firstEnergy.Metric)
	}
	_, second := discoverAndPoll(t, collector)
	secondEnergy := sampleByID(second, "nvml:GPU-a", "energy_total")
	if secondEnergy.Metric.Value == nil || *secondEnergy.Metric.Value != 2 || secondEnergy.Metric.CounterEpoch != firstEnergy.Metric.CounterEpoch {
		t.Fatalf("second energy = %+v", secondEnergy.Metric)
	}
	_, reset := discoverAndPoll(t, collector)
	resetEnergy := sampleByID(reset, "nvml:GPU-a", "energy_total")
	if resetEnergy.Metric.Status != model.MetricInvalid || !resetEnergy.Metric.CounterReset || resetEnergy.Metric.CounterEpoch == firstEnergy.Metric.CounterEpoch {
		t.Fatalf("reset energy = %+v", resetEnergy.Metric)
	}
	_, next := discoverAndPoll(t, collector)
	nextEnergy := sampleByID(next, "nvml:GPU-a", "energy_total")
	if nextEnergy.Metric.Status != model.MetricValid || nextEnergy.Metric.CounterEpoch != resetEnergy.Metric.CounterEpoch {
		t.Fatalf("post-reset energy = %+v", nextEnergy.Metric)
	}
}

func TestEnergyGapStartsANewCounterEpoch(t *testing.T) {
	backend := &fakeBackend{devices: []Device{gpu(1, "GPU-a", 0)}, energies: map[uintptr][]uint64{1: {3_600_000, 7_200_000}}}
	collector, _ := testCollector(backend)
	_, first := discoverAndPoll(t, collector)
	firstEnergy := sampleByID(first, "nvml:GPU-a", "energy_total")
	backend.mu.Lock()
	backend.energyErr = ErrUnsupported
	backend.mu.Unlock()
	_, failed := discoverAndPoll(t, collector)
	failedEnergy := sampleByID(failed, "nvml:GPU-a", "energy_total")
	if failedEnergy.Metric.Status != model.MetricUnsupported || failedEnergy.Metric.CounterEpoch != "" {
		t.Fatalf("energy gap = %+v", failedEnergy.Metric)
	}
	backend.mu.Lock()
	backend.energyErr = nil
	backend.mu.Unlock()
	_, recovered := discoverAndPoll(t, collector)
	recoveredEnergy := sampleByID(recovered, "nvml:GPU-a", "energy_total")
	if recoveredEnergy.Metric.Value == nil || *recoveredEnergy.Metric.Value != 2 || recoveredEnergy.Metric.CounterEpoch == firstEnergy.Metric.CounterEpoch {
		t.Fatalf("energy reading crossed a gap: first=%+v recovered=%+v", firstEnergy.Metric, recoveredEnergy.Metric)
	}
}

func TestDegradedIdentityHandleChangeDoesNotRejoinDevice(t *testing.T) {
	backend := &fakeBackend{devices: []Device{{Handle: 10, Index: 2, Name: "unknown"}}}
	collector, _ := testCollector(backend)
	first, _ := discoverAndPoll(t, collector)
	firstID := first[0].ID
	backend.mu.Lock()
	backend.devices = []Device{{Handle: 11, Index: 2, Name: "replacement"}}
	backend.mu.Unlock()
	second, samples := discoverAndPoll(t, collector)
	if len(second) != 1 || second[0].ID == firstID || second[0].IdentityQuality != model.IdentityDegraded {
		t.Fatalf("replacement identity = %+v, first=%s", second, firstID)
	}
	for _, sample := range samples {
		if sample.DeviceID == firstID {
			t.Fatalf("old degraded device received a new sample: %+v", sample)
		}
	}
	third, _ := discoverAndPoll(t, collector)
	if len(third) != 1 || third[0].ID != second[0].ID {
		t.Fatalf("degraded replacement identity was not stable across scans: %+v", third)
	}
}

func TestInitializationFailureAndCloseCleanup(t *testing.T) {
	backend := &fakeBackend{initErr: errors.New("driver not loaded")}
	collector, _ := testCollector(backend)
	if _, err := collector.Discover(context.Background()); err == nil {
		t.Fatal("initialization failure was ignored")
	}
	if _, err := collector.Poll(context.Background()); err == nil {
		t.Fatal("poll after initialization failure was ignored")
	}
	if err := collector.Close(); err != nil {
		t.Fatal(err)
	}
	if backend.shutdowns != 1 {
		t.Fatalf("shutdown calls = %d", backend.shutdowns)
	}
	if err := collector.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := collector.Poll(context.Background()); err == nil {
		t.Fatal("closed collector accepted a poll")
	}
}

func TestConcurrentCloseWaitsForSingleCleanup(t *testing.T) {
	backend := &fakeBackend{devices: []Device{gpu(1, "GPU-a", 0)}}
	collector, _ := testCollector(backend)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := collector.Close(); err != nil {
				t.Errorf("Close() error = %v", err)
			}
		}()
	}
	wg.Wait()
	if backend.shutdowns != 1 {
		t.Fatalf("shutdown calls = %d, want 1", backend.shutdowns)
	}
}

func TestConcurrentCollectionIsSerializedAndBounded(t *testing.T) {
	backend := &fakeBackend{devices: []Device{gpu(1, "GPU-a", 0)}}
	collector, _ := testCollector(backend)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = collector.Discover(context.Background())
			_, _ = collector.Poll(context.Background())
		}()
	}
	wg.Wait()
	if err := collector.Close(); err != nil {
		t.Fatal(err)
	}
}
