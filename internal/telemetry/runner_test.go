package telemetry

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/model"
)

type fakeCollector struct {
	source      model.Source
	interval    time.Duration
	devices     []model.Device
	samples     []model.Sample
	discoverErr error
	pollErr     error
	pollCalls   chan struct{}
	closed      bool
}

func (f *fakeCollector) Source() model.Source    { return f.source }
func (f *fakeCollector) Interval() time.Duration { return f.interval }
func (f *fakeCollector) Close() error            { f.closed = true; return nil }
func (f *fakeCollector) Discover(context.Context) ([]model.Device, error) {
	return f.devices, f.discoverErr
}
func (f *fakeCollector) Poll(context.Context) ([]model.Sample, error) {
	if f.pollCalls != nil {
		f.pollCalls <- struct{}{}
	}
	return f.samples, f.pollErr
}

func TestRunnerCollectsAndDegradesOnCollectorFailure(t *testing.T) {
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	store := NewStore(20, time.Hour)
	broker := NewBroker(store.Snapshot(), 2)
	runner := NewRunner(manual, store, broker, nil)
	source := model.Source{ID: "fake", Type: model.SourceTypeSynthetic}
	device := makeDevice(source, "device")
	collector := &fakeCollector{source: source, interval: time.Second, devices: []model.Device{device}}
	collector.samples = []model.Sample{makeSample(source.ID, device.ID, model.MetricPower, manual.Now(), 1)}
	if err := runner.Collect(context.Background(), collector); err != nil {
		t.Fatalf("first Collect() error = %v", err)
	}
	if got := store.Snapshot().Sources[0].Status; got != model.SourceOK {
		t.Fatalf("source status = %s", got)
	}
	collector.pollErr = errors.New("sensor disconnected")
	if err := runner.Collect(context.Background(), collector); err == nil {
		t.Fatal("failed collection returned nil")
	}
	snapshot := store.Snapshot()
	if snapshot.Sources[0].Status != model.SourceUnavailable {
		t.Fatalf("source status after failure = %s", snapshot.Sources[0].Status)
	}
	if snapshot.Samples[0].Metric.Status != model.MetricStale {
		t.Fatalf("last value was not marked stale: %+v", snapshot.Samples[0].Metric)
	}
	if err := runner.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerDiscoveryFailureDegradesAndRecoversSource(t *testing.T) {
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	store := NewStore(20, time.Hour)
	broker := NewBroker(store.Snapshot(), 2)
	runner := NewRunner(manual, store, broker, nil)
	source := model.Source{ID: "fake", Type: model.SourceTypeSynthetic}
	device := makeDevice(source, "device")
	collector := &fakeCollector{source: source, interval: time.Second, devices: []model.Device{device}}
	collector.samples = []model.Sample{makeSample(source.ID, device.ID, model.MetricPower, manual.Now(), 1)}
	if err := runner.Collect(context.Background(), collector); err != nil {
		t.Fatalf("initial Collect() error = %v", err)
	}

	collector.discoverErr = errors.New("discovery failed")
	if err := runner.Collect(context.Background(), collector); err == nil {
		t.Fatal("failed discovery returned nil")
	}
	snapshot := store.Snapshot()
	if got := snapshot.Sources[0].Status; got != model.SourceDegraded {
		t.Fatalf("source status after discovery failure = %s", got)
	}
	if got := snapshot.Devices[0].Presence; got != model.PresenceUnknown {
		t.Fatalf("device presence after discovery failure = %s", got)
	}
	if got := snapshot.Samples[0].Metric.Status; got != model.MetricStale {
		t.Fatalf("sample status after discovery failure = %s", got)
	}

	collector.discoverErr = nil
	if err := runner.Collect(context.Background(), collector); err != nil {
		t.Fatalf("recovery Collect() error = %v", err)
	}
	snapshot = store.Snapshot()
	if got := snapshot.Sources[0].Status; got != model.SourceOK {
		t.Fatalf("source status after recovery = %s", got)
	}
	if got := snapshot.Devices[0].Presence; got != model.PresencePresent {
		t.Fatalf("device presence after recovery = %s", got)
	}
	if got := snapshot.Samples[0].Metric.Status; got != model.MetricValid {
		t.Fatalf("sample status after recovery = %s", got)
	}
	if err := runner.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerRejectsInvalidAndForeignSamples(t *testing.T) {
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	store := NewStore(20, time.Hour)
	broker := NewBroker(store.Snapshot(), 2)
	runner := NewRunner(manual, store, broker, nil)
	source := model.Source{ID: "fake", Type: model.SourceTypeSynthetic}
	device := makeDevice(source, "device")
	valid := makeSample(source.ID, device.ID, model.MetricPower, manual.Now(), 1)
	invalid := makeSample(source.ID, device.ID, model.MetricPower, manual.Now(), 2)
	nan := math.NaN()
	invalid.Metric.Value = &nan
	foreign := makeSample("other", device.ID, model.MetricPower, manual.Now(), 3)
	collector := &fakeCollector{
		source:   source,
		interval: time.Second,
		devices:  []model.Device{device},
		samples:  []model.Sample{valid, invalid, foreign},
	}
	if err := runner.Collect(context.Background(), collector); err == nil {
		t.Fatal("collection with invalid samples returned nil")
	}
	snapshot := store.Snapshot()
	if got := snapshot.Sources[0].Status; got != model.SourceDegraded {
		t.Fatalf("source status = %s", got)
	}
	if len(snapshot.Samples) != 1 || snapshot.Samples[0].Sequence != valid.Sequence {
		t.Fatalf("published samples = %+v, want only the valid sample", snapshot.Samples)
	}
	if err := runner.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerManualTickerAndCancellation(t *testing.T) {
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	store := NewStore(20, time.Hour)
	broker := NewBroker(store.Snapshot(), 4)
	runner := NewRunner(manual, store, broker, nil)
	source := model.Source{ID: "fake", Type: model.SourceTypeSynthetic}
	device := makeDevice(source, "device")
	collector := &fakeCollector{source: source, interval: time.Second, devices: []model.Device{device}, pollCalls: make(chan struct{}, 4)}
	collector.samples = []model.Sample{makeSample(source.ID, device.ID, model.MetricPower, manual.Now(), 1)}
	ctx, cancel := context.WithCancel(context.Background())
	if err := runner.Start(ctx, collector); err != nil {
		t.Fatal(err)
	}
	waitCall(t, collector.pollCalls)
	manual.Advance(time.Second)
	waitCall(t, collector.pollCalls)
	cancel()
	if err := runner.Close(); err != nil {
		t.Fatal(err)
	}
	if !collector.closed {
		t.Fatal("collector was not closed")
	}
}

func waitCall(t *testing.T, calls <-chan struct{}) {
	t.Helper()
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for collector call")
	}
}
