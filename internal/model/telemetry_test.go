package model

import (
	"math"
	"testing"
	"time"
)

func TestSampleNormalizeAndValidate(t *testing.T) {
	zone := time.FixedZone("test", 2*60*60)
	observed := time.Date(2026, 12, 27, 12, 0, 0, 0, zone)
	received := observed.Add(100 * time.Millisecond)
	value := 123.5
	channel := Channel{
		ID: "synthetic:gpu:0:power", DeviceID: "synthetic:gpu:0", SourceID: "synthetic",
		Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScopeGPUBoard,
	}
	sample := Sample{
		SchemaVersion: SchemaVersion,
		Source:        Source{ID: "synthetic", Type: SourceTypeSynthetic, Name: "test"},
		DeviceID:      channel.DeviceID, Channel: channel, ObservedAt: observed, ReceivedAt: received,
		Sequence: 1, Epoch: 1,
		Metric: Metric{Value: &value, Unit: UnitWatts, PowerScope: PowerScopeGPUBoard, Status: MetricValid, Nature: NatureSimulated},
	}
	if err := sample.Validate(); err != nil {
		t.Fatalf("valid sample rejected: %v", err)
	}
	normalized := sample.Normalize()
	if normalized.ObservedAt.Location() != time.UTC || normalized.ReceivedAt.Location() != time.UTC {
		t.Fatalf("timestamps were not normalized to UTC: %v %v", normalized.ObservedAt.Location(), normalized.ReceivedAt.Location())
	}
	if normalized.ObservedAt.Hour() != 10 {
		t.Fatalf("UTC conversion changed the wrong instant: %v", normalized.ObservedAt)
	}
}

func TestChannelUnitsAndPowerScopes(t *testing.T) {
	tests := []struct {
		name    string
		channel Channel
		wantErr bool
	}{
		{name: "GPU board", channel: Channel{ID: "d:p", DeviceID: "d", SourceID: "s", Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScopeGPUBoard}},
		{name: "combined aggregate scope", channel: Channel{ID: "d:p", DeviceID: "d", SourceID: "s", Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScopeGPUBoardCombined}},
		{name: "unknown scope", channel: Channel{ID: "d:p", DeviceID: "d", SourceID: "s", Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScope("other")}, wantErr: true},
		{name: "PSU DC", channel: Channel{ID: "d:p", DeviceID: "d", SourceID: "s", Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScopePSUDCOutput}},
		{name: "estimated AC", channel: Channel{ID: "d:p", DeviceID: "d", SourceID: "s", Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScopePSUACInputEstimated}},
		{name: "measured AC", channel: Channel{ID: "d:p", DeviceID: "d", SourceID: "s", Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScopeSystemACMeasured}},
		{name: "utilization", channel: Channel{ID: "d:u", DeviceID: "d", SourceID: "s", Metric: MetricUtilization, Unit: UnitPercent}},
		{name: "wrong unit", channel: Channel{ID: "d:u", DeviceID: "d", SourceID: "s", Metric: MetricUtilization, Unit: UnitWatts}, wantErr: true},
		{name: "scope on non power", channel: Channel{ID: "d:u", DeviceID: "d", SourceID: "s", Metric: MetricUtilization, Unit: UnitPercent, PowerScope: PowerScopeGPUBoard}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.channel.Validate("d", "s")
			if (err != nil) != test.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestMetricAvailabilityAndNumericValidation(t *testing.T) {
	channel := Channel{ID: "d:p", DeviceID: "d", SourceID: "s", Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScopeGPUBoard}
	for _, status := range []MetricStatus{MetricMissing, MetricUnsupported, MetricInvalid} {
		metric := Metric{Unit: UnitWatts, PowerScope: PowerScopeGPUBoard, Status: status, Nature: NatureMeasured}
		if err := metric.Validate(channel); err != nil {
			t.Errorf("%s metric with nil value rejected: %v", status, err)
		}
		value := 0.0
		metric.Value = &value
		if err := metric.Validate(channel); err == nil {
			t.Errorf("%s metric with a value was accepted", status)
		}
	}
	valid := Metric{Unit: UnitWatts, PowerScope: PowerScopeGPUBoard, Status: MetricValid, Nature: NatureMeasured}
	if err := valid.Validate(channel); err == nil {
		t.Fatal("valid metric without a value was accepted")
	}
	for _, value := range []float64{math.NaN(), math.Inf(1), -1} {
		valid.Value = &value
		if err := valid.Validate(channel); err == nil {
			t.Errorf("invalid numeric value %v was accepted", value)
		}
	}
}

func TestSampleRejectsMismatchedIdentityAndTimestamps(t *testing.T) {
	channel := Channel{ID: "d:p", DeviceID: "d", SourceID: "s", Metric: MetricPower, Unit: UnitWatts, PowerScope: PowerScopeGPUBoard}
	value := 1.0
	sample := Sample{SchemaVersion: SchemaVersion, Source: Source{ID: "s", Type: SourceTypeSynthetic}, DeviceID: "d", Channel: channel, Sequence: 1, Metric: Metric{Value: &value, Unit: UnitWatts, PowerScope: PowerScopeGPUBoard, Status: MetricValid, Nature: NatureMeasured}}
	if err := sample.Validate(); err == nil {
		t.Fatal("sample without timestamps was accepted")
	}
	sample.ObservedAt = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	sample.ReceivedAt = sample.ObservedAt
	sample.DeviceID = "other"
	if err := sample.Validate(); err == nil {
		t.Fatal("sample with mismatched identity was accepted")
	}
}
