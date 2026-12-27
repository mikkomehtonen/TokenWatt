package hwmon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
)

func newTestCollector(fs *fakeFS) *Collector {
	cfg := config.Default().Collectors.HWMon
	cfg.SysfsRoot = testSysfsRoot
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	return NewWithFS(cfg, manual, fs)
}

func mustDiscover(t *testing.T, collector *Collector) []model.Device {
	t.Helper()
	devices, err := collector.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return devices
}

func mustPoll(t *testing.T, collector *Collector) []model.Sample {
	t.Helper()
	samples, err := collector.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return samples
}

func requireDeviceCount(t *testing.T, devices []model.Device, want int) {
	t.Helper()
	if len(devices) != want {
		t.Fatalf("discovered %d devices, want %d", len(devices), want)
	}
}

func requireSampleCount(t *testing.T, samples []model.Sample, want int) {
	t.Helper()
	if len(samples) != want {
		t.Fatalf("polled %d samples, want %d", len(samples), want)
	}
}

func requireEpoch(t *testing.T, samples []model.Sample, want uint64) {
	t.Helper()
	if len(samples) == 0 || samples[0].Epoch != want {
		t.Fatalf("epoch = %+v, want %d", samples, want)
	}
}

func TestDiscoveryMultipleDevicesAndDirectPoll(t *testing.T) {
	fs := newFakeFS()
	first := newDeviceFixture(0, "SERIAL-A")
	second := newDeviceFixture(7, "SERIAL-B")
	second.driver = "corsair-psu"
	unsupported := newDeviceFixture(9, "SERIAL-C")
	unsupported.driver = "nct6775"
	first.install(fs)
	second.install(fs)
	unsupported.install(fs)
	collector := newTestCollector(fs)
	devices := mustDiscover(t, collector)
	requireDeviceCount(t, devices, 2)
	for _, device := range devices {
		assertStableDevice(t, device)
	}
	samples := mustPoll(t, collector)
	requireSampleCount(t, samples, 8)
	for _, sample := range samples {
		assertMeasuredEnvelope(t, sample)
	}
	capabilities := collector.Capabilities()
	if len(capabilities) != 2 || capabilities[0].Status != model.CapabilityAvailable || capabilities[1].Status != model.CapabilityUnavailable {
		t.Fatalf("unexpected capabilities: %+v", capabilities)
	}
}

func assertStableDevice(t *testing.T, device model.Device) {
	t.Helper()
	if err := device.Validate(); err != nil {
		t.Fatalf("invalid device: %v", err)
	}
	if device.IdentityQuality != model.IdentityStable {
		t.Fatalf("device identity is not stable: %+v", device)
	}
	if device.SourceID != SourceID || device.Kind != "psu" {
		t.Fatalf("unexpected device identity: %+v", device)
	}
}

func assertMeasuredEnvelope(t *testing.T, sample model.Sample) {
	t.Helper()
	if err := sample.Validate(); err != nil {
		t.Fatalf("invalid sample: %v", err)
	}
	if sample.Sequence != 1 || sample.Epoch != 1 {
		t.Fatalf("unexpected sample envelope: %+v", sample)
	}
	if sample.Metric.Nature != model.NatureMeasured {
		t.Fatalf("sample is not labeled measured: %+v", sample.Metric)
	}
}

func TestStableIdentitySurvivesIndexChangesAndEpochsAdvance(t *testing.T) {
	fs := newFakeFS()
	fixture := newDeviceFixture(3, "STABLE-SERIAL")
	fixture.install(fs)
	collector := newTestCollector(fs)
	firstDevices := mustDiscover(t, collector)
	requireDeviceCount(t, firstDevices, 1)
	stableID := firstDevices[0].ID
	firstSamples := mustPoll(t, collector)
	requireEpoch(t, firstSamples, 1)
	moveFixture(fs, &fixture, 11)
	secondDevices := mustDiscover(t, collector)
	requireSameDeviceID(t, secondDevices, stableID)
	secondSamples := mustPoll(t, collector)
	requireEpoch(t, secondSamples, 1)
	if secondSamples[0].Channel.ID != firstSamples[0].Channel.ID {
		t.Fatal("index change altered channel identity")
	}
	fs.removeLink(fixture.classPath())
	requireDeviceCount(t, mustDiscover(t, collector), 0)
	moveFixture(fs, &fixture, 12)
	restored := mustDiscover(t, collector)
	requireSameDeviceID(t, restored, stableID)
	requireEpoch(t, mustPoll(t, collector), 2)
}

func requireSameDeviceID(t *testing.T, devices []model.Device, want string) {
	t.Helper()
	requireDeviceCount(t, devices, 1)
	if devices[0].ID != want {
		t.Fatalf("device ID = %q, want %q", devices[0].ID, want)
	}
}

func moveFixture(fs *fakeFS, fixture *deviceFixture, index int) {
	fs.removeLink(fixture.classPath())
	fixture.index = index
	fixture.resolved = filepath.Join(fixture.usb, "reconnected", "hwmon", fmt.Sprintf("hwmon%d", index))
	fixture.install(fs)
}

func TestDegradedAndDuplicateIdentitiesAreExplicit(t *testing.T) {
	fs := newFakeFS()
	degraded := newDeviceFixture(4, "")
	degraded.install(fs)
	duplicateA := newDeviceFixture(5, "DUPLICATE")
	duplicateB := newDeviceFixture(6, "DUPLICATE")
	duplicateA.install(fs)
	duplicateB.install(fs)
	collector := newTestCollector(fs)
	devices := mustDiscover(t, collector)
	requireDeviceCount(t, devices, 3)
	assertUniqueDegradedDevices(t, devices)
}

func assertUniqueDegradedDevices(t *testing.T, devices []model.Device) {
	t.Helper()
	ids := make(map[string]bool)
	for _, device := range devices {
		if device.IdentityQuality != model.IdentityDegraded || device.IdentityReason == "" {
			t.Fatalf("identity was not explicitly degraded: %+v", device)
		}
		if ids[device.ID] {
			t.Fatalf("duplicate device ID %q", device.ID)
		}
		ids[device.ID] = true
	}
}

func TestPollUsesCachedPathsAfterClassChanges(t *testing.T) {
	fs := newFakeFS()
	fixture := newDeviceFixture(1, "CACHED")
	fixture.install(fs)
	collector := newTestCollector(fs)
	mustDiscover(t, collector)
	fs.setDirError(testSysfsRoot, os.ErrPermission)
	fs.removeLink(fixture.classPath())
	samples := mustPoll(t, collector)
	requireSampleCount(t, samples, 4)
	for _, sample := range samples {
		if sample.Metric.Status != model.MetricValid {
			t.Fatalf("cached metric became unavailable: %+v", sample.Metric)
		}
	}
}

func TestDiscoveryFailurePreservesCachedEpoch(t *testing.T) {
	fs := newFakeFS()
	fixture := newDeviceFixture(1, "DISCOVERY-FAILURE")
	fixture.install(fs)
	collector := newTestCollector(fs)
	devices := mustDiscover(t, collector)
	requireDeviceCount(t, devices, 1)
	stableID := devices[0].ID
	fs.setDirError(testSysfsRoot, os.ErrPermission)
	if _, err := collector.Discover(context.Background()); err == nil {
		t.Fatal("discovery unexpectedly succeeded")
	}
	fs.setDirError(testSysfsRoot, nil)
	requireSameDeviceID(t, mustDiscover(t, collector), stableID)
	requireEpoch(t, mustPoll(t, collector), 1)
}

func TestPartialDiscoveryKeepsHealthyDevicesAndPollsThem(t *testing.T) {
	fs := newFakeFS()
	healthy := newDeviceFixture(1, "HEALTHY")
	broken := newDeviceFixture(2, "BROKEN")
	healthy.install(fs)
	broken.install(fs)
	fs.setLinkError(filepath.Join(broken.classPath(), "device", "driver"), os.ErrPermission)
	collector := newTestCollector(fs)
	devices, err := collector.Discover(context.Background())
	if err == nil {
		t.Fatal("partial discovery error was ignored")
	}
	requireDeviceCount(t, devices, 1)
	if devices[0].ID != "hwmon:usb:1b1f:0028:HEALTHY" {
		t.Fatalf("partial devices = %+v", devices)
	}
	requireSampleCount(t, mustPoll(t, collector), 4)
	fs.setLink(filepath.Join(broken.classPath(), "device", "driver"), "/sys/bus/hid/drivers/corsairpsu")
	requireDeviceCount(t, mustDiscover(t, collector), 2)
}

func TestDegradedPathChangeCreatesReplacementIdentity(t *testing.T) {
	fs := newFakeFS()
	fixture := newDeviceFixture(4, "")
	fixture.install(fs)
	collector := newTestCollector(fs)
	first := mustDiscover(t, collector)
	requireDeviceCount(t, first, 1)
	fixture.resolved = "/sys/devices/replacement/hwmon/hwmon4"
	fixture.install(fs)
	second := mustDiscover(t, collector)
	requireDeviceCount(t, second, 1)
	if second[0].ID == first[0].ID || second[0].IdentityQuality != model.IdentityDegraded {
		t.Fatalf("path replacement reused identity: first=%+v second=%+v", first[0], second[0])
	}
	third := mustDiscover(t, collector)
	if len(third) != 1 || third[0].ID != second[0].ID {
		t.Fatalf("replacement identity was not stable across scans: %+v", third)
	}
}

func TestCloseIsIdempotentAndRejectsLaterCalls(t *testing.T) {
	fs := newFakeFS()
	newDeviceFixture(1, "CLOSE").install(fs)
	collector := newTestCollector(fs)
	mustDiscover(t, collector)
	if err := collector.Close(); err != nil {
		t.Fatal(err)
	}
	if err := collector.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := collector.Discover(context.Background()); err == nil {
		t.Fatal("closed collector accepted discovery")
	}
	if _, err := collector.Poll(context.Background()); err == nil {
		t.Fatal("closed collector accepted polling")
	}
}

func TestConcurrentPolling(t *testing.T) {
	fs := newFakeFS()
	newDeviceFixture(1, "CONCURRENT").install(fs)
	collector := newTestCollector(fs)
	mustDiscover(t, collector)
	var wg sync.WaitGroup
	errorsCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := collector.Poll(context.Background()); err != nil {
					errorsCh <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errorsCh)
	for err := range errorsCh {
		t.Fatal(err)
	}
}
