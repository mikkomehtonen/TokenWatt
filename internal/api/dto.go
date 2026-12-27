package api

import (
	"math"
	"time"

	"tokenwatt/internal/model"
	"tokenwatt/internal/telemetry"
)

const schemaVersion = model.SchemaVersion

type sourceDTO struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	Synthetic bool   `json:"synthetic"`
}

type capabilityDTO struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type sourceStateDTO struct {
	Source        sourceDTO       `json:"source"`
	Status        string          `json:"status"`
	LastAttemptAt *time.Time      `json:"last_attempt_at,omitempty"`
	LastSuccessAt *time.Time      `json:"last_success_at,omitempty"`
	Capabilities  []capabilityDTO `json:"capabilities,omitempty"`
	Detail        string          `json:"detail,omitempty"`
}

type channelDTO struct {
	ID         string `json:"id"`
	DeviceID   string `json:"device_id"`
	SourceID   string `json:"source_id"`
	Metric     string `json:"metric"`
	Unit       string `json:"unit"`
	PowerScope string `json:"power_scope,omitempty"`
}

type deviceDTO struct {
	ID              string         `json:"id"`
	SourceID        string         `json:"source_id"`
	Kind            string         `json:"kind"`
	Name            string         `json:"name"`
	Serial          string         `json:"serial,omitempty"`
	PCIAddress      string         `json:"pci_address,omitempty"`
	Presence        string         `json:"presence"`
	IdentityQuality string         `json:"identity_quality,omitempty"`
	IdentityReason  string         `json:"identity_reason,omitempty"`
	Metadata        map[string]any `json:"metadata,omitempty"`
	Channels        []channelDTO   `json:"channels"`
}

type metricDTO struct {
	Value        *float64 `json:"value"`
	Unit         string   `json:"unit"`
	PowerScope   string   `json:"power_scope,omitempty"`
	Status       string   `json:"status"`
	Nature       string   `json:"nature"`
	Detail       string   `json:"detail,omitempty"`
	CounterEpoch string   `json:"counter_epoch,omitempty"`
	CounterReset bool     `json:"counter_reset,omitempty"`
}

type sampleDTO struct {
	SchemaVersion int        `json:"schema_version"`
	Source        sourceDTO  `json:"source"`
	DeviceID      string     `json:"device_id"`
	Channel       channelDTO `json:"channel"`
	ObservedAt    time.Time  `json:"observed_at"`
	ReceivedAt    time.Time  `json:"received_at"`
	Sequence      uint64     `json:"sequence"`
	Epoch         uint64     `json:"epoch"`
	Metric        metricDTO  `json:"metric"`
}

type liveDTO struct {
	SchemaVersion    int              `json:"schema_version"`
	Synthetic        bool             `json:"synthetic"`
	UpdatedAt        *time.Time       `json:"updated_at,omitempty"`
	Sources          []sourceStateDTO `json:"sources"`
	Devices          []deviceDTO      `json:"devices"`
	Samples          []sampleDTO      `json:"samples"`
	HistoryCount     int              `json:"history_count"`
	HistoryTruncated bool             `json:"history_truncated"`
	ResyncRequired   bool             `json:"resync_required"`
}

type healthDTO struct {
	SchemaVersion int              `json:"schema_version"`
	Status        string           `json:"status"`
	Synthetic     bool             `json:"synthetic"`
	Sources       []sourceStateDTO `json:"sources"`
}

type hardwareDTO struct {
	SchemaVersion int         `json:"schema_version"`
	Synthetic     bool        `json:"synthetic"`
	Devices       []deviceDTO `json:"devices"`
}

type eventDTO struct {
	SchemaVersion  int     `json:"schema_version"`
	Type           string  `json:"type"`
	Synthetic      bool    `json:"synthetic"`
	ResyncRequired bool    `json:"resync_required"`
	Live           liveDTO `json:"live"`
}

type errorDTO struct {
	SchemaVersion int         `json:"schema_version"`
	Error         errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func makeSource(source model.Source) sourceDTO {
	return sourceDTO{
		ID:        source.ID,
		Type:      string(source.Type),
		Name:      source.Name,
		Synthetic: source.Type == model.SourceTypeSynthetic,
	}
}

func makeSourceState(state model.SourceState) sourceStateDTO {
	capabilities := make([]capabilityDTO, 0, len(state.Capabilities))
	for _, capability := range state.Capabilities {
		capabilities = append(capabilities, capabilityDTO{
			ID: capability.ID, Status: string(capability.Status), Detail: capability.Detail,
		})
	}
	return sourceStateDTO{
		Source:        makeSource(state.Source),
		Status:        string(state.Status),
		LastAttemptAt: state.LastAttemptAt,
		LastSuccessAt: state.LastSuccessAt,
		Capabilities:  capabilities,
		Detail:        state.Detail,
	}
}

func makeChannel(channel model.Channel) channelDTO {
	return channelDTO{
		ID:         channel.ID,
		DeviceID:   channel.DeviceID,
		SourceID:   channel.SourceID,
		Metric:     string(channel.Metric),
		Unit:       string(channel.Unit),
		PowerScope: string(channel.PowerScope),
	}
}

func makeDevice(device model.Device) deviceDTO {
	channels := make([]channelDTO, 0, len(device.Channels))
	for _, channel := range device.Channels {
		channels = append(channels, makeChannel(channel))
	}
	return deviceDTO{
		ID:              device.ID,
		SourceID:        device.SourceID,
		Kind:            device.Kind,
		Name:            device.Name,
		Serial:          device.Serial,
		PCIAddress:      device.PCIAddress,
		Presence:        string(device.Presence),
		IdentityQuality: string(device.IdentityQuality),
		IdentityReason:  device.IdentityReason,
		Metadata:        device.Metadata,
		Channels:        channels,
	}
}

func makeMetric(metric model.Metric) metricDTO {
	status := metric.Status
	var value *float64
	if metric.Value != nil {
		candidate := *metric.Value
		if !math.IsNaN(candidate) && !math.IsInf(candidate, 0) {
			value = &candidate
		} else {
			// This is a defense-in-depth boundary: non-finite values must never
			// reach JSON as zero or as an invalid JSON number.
			status = model.MetricInvalid
		}
	}
	switch status {
	case model.MetricMissing, model.MetricUnsupported, model.MetricInvalid:
		value = nil
	case model.MetricValid:
		if value == nil {
			status = model.MetricInvalid
		}
	}
	return metricDTO{
		Value:        value,
		Unit:         string(metric.Unit),
		PowerScope:   string(metric.PowerScope),
		Status:       string(status),
		Nature:       string(metric.Nature),
		Detail:       metric.Detail,
		CounterEpoch: metric.CounterEpoch,
		CounterReset: metric.CounterReset,
	}
}

func makeSample(sample model.Sample) sampleDTO {
	return sampleDTO{
		SchemaVersion: sample.SchemaVersion,
		Source:        makeSource(sample.Source),
		DeviceID:      sample.DeviceID,
		Channel:       makeChannel(sample.Channel),
		ObservedAt:    sample.ObservedAt,
		ReceivedAt:    sample.ReceivedAt,
		Sequence:      sample.Sequence,
		Epoch:         sample.Epoch,
		Metric:        makeMetric(sample.Metric),
	}
}

func makeLive(snapshot telemetry.Snapshot) liveDTO {
	live := liveDTO{
		SchemaVersion:    schemaVersion,
		Synthetic:        snapshot.Synthetic,
		UpdatedAt:        snapshot.UpdatedAt,
		Sources:          make([]sourceStateDTO, 0, len(snapshot.Sources)),
		Devices:          make([]deviceDTO, 0, len(snapshot.Devices)),
		Samples:          make([]sampleDTO, 0, len(snapshot.Samples)),
		HistoryCount:     snapshot.HistoryCount,
		HistoryTruncated: snapshot.HistoryTruncated,
		ResyncRequired:   snapshot.ResyncRequired,
	}
	for _, state := range snapshot.Sources {
		live.Sources = append(live.Sources, makeSourceState(state))
	}
	for _, device := range snapshot.Devices {
		live.Devices = append(live.Devices, makeDevice(device))
	}
	for _, sample := range snapshot.Samples {
		live.Samples = append(live.Samples, makeSample(sample))
	}
	return live
}
