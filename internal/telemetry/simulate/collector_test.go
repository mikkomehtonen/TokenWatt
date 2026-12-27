package simulate

import (
	"context"
	"testing"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
)

func TestSyntheticTelemetryIsDeterministicAndLabeled(t *testing.T) {
	start := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	manual := clock.NewManual(start)
	cfg := config.Default().Collectors.Synthetic
	cfg.Enabled = true
	cfg.GPUCount = 3
	first := New(cfg, manual)
	second := New(cfg, manual)
	devices, err := first.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 3 {
		t.Fatalf("discovered %d devices, want 3", len(devices))
	}
	samples, err := first.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	otherSamples, err := second.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 12 || len(otherSamples) != 12 {
		t.Fatalf("sample counts = %d and %d, want 12", len(samples), len(otherSamples))
	}
	assertInitialSamples(t, samples, otherSamples, start)
	if samples[0].Channel.ID != "synthetic:gpu:0:power" || samples[0].Metric.PowerScope != model.PowerScopeGPUBoard {
		t.Fatalf("unexpected stable channel identity or scope: %+v", samples[0].Channel)
	}
	manual.Advance(time.Second)
	assertNextSampleChanges(t, first, samples)
}

func assertNextSampleChanges(t *testing.T, collector *Collector, previous []model.Sample) {
	t.Helper()
	next, err := collector.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if next[0].Sequence != 2 || next[0].Metric.Value == nil || *next[0].Metric.Value == *previous[0].Metric.Value {
		t.Fatalf("telemetry did not change deterministically: before=%+v after=%+v", previous[0], next[0])
	}
}

func assertInitialSamples(t *testing.T, samples, otherSamples []model.Sample, start time.Time) {
	t.Helper()
	for i := range samples {
		if err := samples[i].Validate(); err != nil {
			t.Fatalf("sample %d invalid: %v", i, err)
		}
		if samples[i].Metric.Nature != model.NatureSimulated || samples[i].Source.Type != model.SourceTypeSynthetic {
			t.Fatalf("synthetic sample is not labeled: %+v", samples[i])
		}
		if samples[i].Sequence != 1 || samples[i].ObservedAt != start || samples[i].ReceivedAt != start {
			t.Fatalf("unexpected envelope: %+v", samples[i])
		}
		if samples[i].Metric.Value == nil || *samples[i].Metric.Value != *otherSamples[i].Metric.Value {
			t.Fatalf("deterministic values differ at index %d", i)
		}
	}
}

func TestSyntheticScriptStatusesDiscoveryAndEpochs(t *testing.T) {
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	cfg := config.Default().Collectors.Synthetic
	cfg.GPUCount = 3
	cfg.Script = []config.ScriptEvent{
		{At: 1, Action: "metric_status", Metric: "power", Status: "missing"},
		{At: 2, Action: "metric_status", Metric: "temperature", Status: "unsupported"},
		{At: 3, Action: "metric_status", Metric: "memory", Status: "invalid"},
		{At: 4, Action: "metric_status", Metric: "utilization", Status: "stale"},
		{At: 5, Action: "remove_last_gpu"},
		{At: 6, Action: "restore_gpus"},
	}
	collector := New(cfg, manual)
	poll := func() ([]model.Device, []model.Sample) {
		t.Helper()
		devices, err := collector.Discover(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		samples, err := collector.Poll(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return devices, samples
	}
	_, _ = poll()
	manual.Advance(time.Second)
	_, samples := poll()
	assertMetricState(t, samples, model.MetricPower, model.MetricMissing, false)
	manual.Advance(time.Second)
	_, samples = poll()
	assertMetricState(t, samples, model.MetricTemperature, model.MetricUnsupported, false)
	manual.Advance(time.Second)
	_, samples = poll()
	assertMetricState(t, samples, model.MetricMemory, model.MetricInvalid, false)
	manual.Advance(time.Second)
	_, samples = poll()
	assertMetricState(t, samples, model.MetricUtilization, model.MetricStale, true)
	manual.Advance(time.Second)
	devices, samples := poll()
	if len(devices) != 2 || len(samples) != 8 {
		t.Fatalf("after removal devices=%d samples=%d, want 2 and 8", len(devices), len(samples))
	}
	manual.Advance(time.Second)
	devices, samples = poll()
	if len(devices) != 3 || len(samples) != 12 {
		t.Fatalf("after restore devices=%d samples=%d, want 3 and 12", len(devices), len(samples))
	}
	var restored model.Sample
	for _, sample := range samples {
		if sample.DeviceID == "synthetic:gpu:2" && sample.Channel.Metric == model.MetricPower {
			restored = sample
		}
	}
	if restored.Epoch != 2 {
		t.Fatalf("restored device epoch = %d, want 2", restored.Epoch)
	}
}

func TestSyntheticZeroGPUsAndClose(t *testing.T) {
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	cfg := config.Default().Collectors.Synthetic
	cfg.GPUCount = 0
	collector := New(cfg, manual)
	devices, err := collector.Discover(context.Background())
	if err != nil || len(devices) != 0 {
		t.Fatalf("zero GPU discovery = %v, %v", devices, err)
	}
	samples, err := collector.Poll(context.Background())
	if err != nil || len(samples) != 0 {
		t.Fatalf("zero GPU poll = %v, %v", samples, err)
	}
	if err := collector.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := collector.Poll(context.Background()); err == nil {
		t.Fatal("closed collector accepted a poll")
	}
}

func assertMetricState(t *testing.T, samples []model.Sample, kind model.MetricKind, status model.MetricStatus, wantValue bool) {
	t.Helper()
	found := false
	for _, sample := range samples {
		if sample.Channel.Metric != kind {
			continue
		}
		found = true
		if sample.Metric.Status != status || (sample.Metric.Value != nil) != wantValue {
			t.Fatalf("metric %s status=%s value=%v, want status=%s value=%v", kind, sample.Metric.Status, sample.Metric.Value, status, wantValue)
		}
	}
	if !found {
		t.Fatalf("metric %s not found", kind)
	}
}
