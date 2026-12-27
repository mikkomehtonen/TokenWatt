package telemetry

import (
	"context"
	"errors"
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
