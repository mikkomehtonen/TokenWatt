package telemetry

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"tokenwatt/internal/model"
)

func TestStoreBoundsHistoryAndProjectsLatest(t *testing.T) {
	store := NewStore(3, time.Hour)
	start := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	for i := 1; i <= 4; i++ {
		sample := makeSample("s", "d", model.MetricPower, start.Add(time.Duration(i)*time.Second), uint64(i))
		store.Publish(CollectResult{Source: sample.Source, Samples: []model.Sample{sample}, ReceivedAt: sample.ReceivedAt})
	}
	history := store.History()
	if len(history) != 3 || history[0].Sequence != 2 || history[2].Sequence != 4 {
		t.Fatalf("bounded history = %+v", history)
	}
	snapshot := store.Snapshot()
	if len(snapshot.Samples) != 1 || snapshot.Samples[0].Sequence != 4 || !snapshot.HistoryTruncated {
		t.Fatalf("latest/truncation projection = %+v", snapshot)
	}
}

func TestStoreRetentionAndDeviceDisappearance(t *testing.T) {
	store := NewStore(20, time.Minute)
	start := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	source := model.Source{ID: "s", Type: model.SourceTypeSynthetic}
	deviceA := makeDevice(source, "a")
	deviceB := makeDevice(source, "b")
	sampleA := makeSample(source.ID, deviceA.ID, model.MetricPower, start, 1)
	sampleB := makeSample(source.ID, deviceB.ID, model.MetricPower, start, 1)
	store.Publish(CollectResult{Source: source, Devices: []model.Device{deviceA, deviceB}, Samples: []model.Sample{sampleA, sampleB}, ReceivedAt: start})
	store.Publish(CollectResult{Source: source, Devices: []model.Device{deviceA}, Samples: []model.Sample{makeSample(source.ID, deviceA.ID, model.MetricPower, start.Add(time.Second), 2)}, ReceivedAt: start.Add(time.Second)})
	snapshot := store.Snapshot()
	var missing bool
	for _, device := range snapshot.Devices {
		if device.ID == deviceB.ID && device.Presence == model.PresenceMissing {
			missing = true
		}
	}
	if !missing {
		t.Fatal("removed device was not marked missing")
	}
	for _, sample := range snapshot.Samples {
		if sample.DeviceID == deviceB.ID && (sample.Metric.Status != model.MetricMissing || sample.Metric.Value != nil) {
			t.Fatalf("removed device still has a live value: %+v", sample.Metric)
		}
	}
	store.Publish(CollectResult{Source: source, Devices: []model.Device{deviceA}, Samples: []model.Sample{makeSample(source.ID, deviceA.ID, model.MetricPower, start.Add(2*time.Minute), 3)}, ReceivedAt: start.Add(2 * time.Minute)})
	if got := len(store.History()); got != 1 {
		t.Fatalf("history after retention = %d, want 1", got)
	}
	if store.Snapshot().HistoryTruncated {
		t.Fatal("age-based retention expiry must not set capacity truncation metadata")
	}
}

func TestStoreConcurrentAccess(t *testing.T) {
	store := NewStore(128, time.Hour)
	start := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				sequence := uint64(worker*50 + i + 1)
				sample := makeSample("s", fmt.Sprintf("d-%d", worker), model.MetricPower, start.Add(time.Duration(sequence)*time.Millisecond), sequence)
				store.Publish(CollectResult{Source: sample.Source, Samples: []model.Sample{sample}, ReceivedAt: sample.ReceivedAt})
				_ = store.Snapshot()
				_ = store.History()
			}
		}(worker)
	}
	wg.Wait()
	if got := len(store.History()); got != 128 {
		t.Fatalf("history length = %d, want capacity 128", got)
	}
}

func makeDevice(source model.Source, id string) model.Device {
	device := model.Device{ID: id, SourceID: source.ID, Kind: "gpu", Name: id, Presence: model.PresencePresent}
	device.Channels = []model.Channel{{
		ID: id + ":power", DeviceID: id, SourceID: source.ID, Metric: model.MetricPower, Unit: model.UnitWatts, PowerScope: model.PowerScopeGPUBoard,
	}}
	return device
}

func makeSample(sourceID, deviceID string, kind model.MetricKind, received time.Time, sequence uint64) model.Sample {
	device := makeDevice(model.Source{ID: sourceID, Type: model.SourceTypeSynthetic}, deviceID)
	channel := device.Channels[0]
	if kind != model.MetricPower {
		channel.Metric = kind
		channel.ID = deviceID + ":" + string(kind)
		channel.Unit = model.UnitPercent
		channel.PowerScope = ""
	}
	value := float64(sequence) + 10
	return model.Sample{
		SchemaVersion: model.SchemaVersion,
		Source:        model.Source{ID: sourceID, Type: model.SourceTypeSynthetic, Name: "test"},
		DeviceID:      deviceID,
		Channel:       channel,
		ObservedAt:    received,
		ReceivedAt:    received,
		Sequence:      sequence,
		Epoch:         1,
		Metric:        model.Metric{Value: &value, Unit: channel.Unit, PowerScope: channel.PowerScope, Status: model.MetricValid, Nature: model.NatureSimulated},
	}
}
