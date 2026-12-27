package telemetry

import (
	"sort"
	"sync"
	"time"

	"tokenwatt/internal/model"
)

const (
	// DefaultHistoryCapacity bounds retained samples as well as their age.
	DefaultHistoryCapacity = 65536
	// DefaultHistoryRetention is the default continuous live-history window.
	DefaultHistoryRetention = 2 * time.Hour
)

// CollectResult is one collector pass. Errors are used internally to select
// source quality; they are not included in API projections.
type CollectResult struct {
	Source          model.Source
	Devices         []model.Device
	Samples         []model.Sample
	ReceivedAt      time.Time
	DiscoveryFailed bool
	PollFailed      bool
	Degraded        bool
	Detail          string
	Capabilities    []model.Capability
}

// Snapshot is an immutable-by-convention projection of live state.
type Snapshot struct {
	Revision         uint64
	UpdatedAt        *time.Time
	Synthetic        bool
	Sources          []model.SourceState
	Devices          []model.Device
	Samples          []model.Sample
	HistoryCount     int
	HistoryTruncated bool
	ResyncRequired   bool
}

// Store owns bounded history, latest samples, discovery state, and source
// quality. All methods are safe for concurrent API and collector access.
type Store struct {
	mu sync.RWMutex

	capacity         int
	retention        time.Duration
	ring             []model.Sample
	start            int
	count            int
	historyTruncated bool
	historyNow       time.Time

	devices map[string]model.Device
	latest  map[string]model.Sample
	sources map[string]model.SourceState

	revision  uint64
	updatedAt *time.Time
}

// NewStore constructs a store with explicit bounds. Invalid bounds indicate a
// programming error and cause a panic; application configuration uses defaults.
func NewStore(capacity int, retention time.Duration) *Store {
	if capacity <= 0 || retention <= 0 {
		panic("telemetry: history capacity and retention must be positive")
	}
	return &Store{
		capacity:  capacity,
		retention: retention,
		ring:      make([]model.Sample, capacity),
		devices:   make(map[string]model.Device),
		latest:    make(map[string]model.Sample),
		sources:   make(map[string]model.SourceState),
	}
}

// RegisterSource makes a source visible before its first collection attempt.
func (s *Store) RegisterSource(source model.Source) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.sources[source.ID]; exists {
		return
	}
	s.sources[source.ID] = model.SourceState{Source: source, Status: model.SourcePending}
	s.revision++
}

// Publish atomically applies discovery, samples, and source quality.
func (s *Store) Publish(result CollectResult) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.collectionTime(result.ReceivedAt)
	s.updateUpdatedAt(now)
	degraded := s.applyDevices(result)
	for _, sample := range result.Samples {
		key := sampleKey(sample.Source.ID, sample.Channel.ID)
		s.latest[key] = cloneSample(sample)
		s.pushHistory(sample)
	}
	s.updateSourceState(result, now, degraded)
	if !result.DiscoveryFailed {
		s.markMissingDeviceSamples(result.Source.ID)
	}
	if result.DiscoveryFailed || result.PollFailed {
		s.markStaleSamples(result.Source.ID)
	}
	s.updateHistoryTime(now)
	s.pruneHistoryLocked()
	s.revision++
	return s.snapshotLocked()
}

func (s *Store) collectionTime(receivedAt time.Time) time.Time {
	now := receivedAt.UTC()
	if now.IsZero() {
		return s.historyNow
	}
	return now
}

func (s *Store) updateUpdatedAt(now time.Time) {
	if now.IsZero() || (s.updatedAt != nil && !now.After(*s.updatedAt)) {
		return
	}
	updated := now
	s.updatedAt = &updated
}

func (s *Store) applyDevices(result CollectResult) bool {
	if result.DiscoveryFailed {
		// Keep the known device map and stable identities, but do not claim that
		// a failed discovery confirmed their presence. Partial discovery results
		// are retained as unknown and can still be polled without being presented
		// as freshly confirmed devices.
		s.markDevicesUnknown(result.Source.ID)
		degraded := result.Degraded
		seen := make(map[string]struct{}, len(result.Devices))
		for _, device := range result.Devices {
			if !s.recordDevice(device, seen, model.PresenceUnknown) {
				degraded = true
			}
		}
		return degraded
	}
	return s.applyDiscoveredDevices(result)
}

func (s *Store) applyDiscoveredDevices(result CollectResult) bool {
	degraded := result.Degraded
	seen := make(map[string]struct{}, len(result.Devices))
	for _, device := range result.Devices {
		if !s.recordDiscoveredDevice(device, seen) {
			degraded = true
		}
	}
	for key, device := range s.devices {
		if device.SourceID != result.Source.ID {
			continue
		}
		if _, ok := seen[key]; !ok {
			device.Presence = model.PresenceMissing
			s.devices[key] = device
		}
	}
	return degraded
}

func (s *Store) recordDiscoveredDevice(device model.Device, seen map[string]struct{}) bool {
	return s.recordDevice(device, seen, model.PresencePresent)
}

func (s *Store) recordDevice(device model.Device, seen map[string]struct{}, presence model.Presence) bool {
	device.Presence = presence
	if err := device.Validate(); err != nil {
		return false
	}
	key := deviceKey(device.SourceID, device.ID)
	s.devices[key] = cloneDevice(device)
	s.markRemovedChannelsLocked(device)
	seen[key] = struct{}{}
	return true
}

func (s *Store) markRemovedChannelsLocked(device model.Device) {
	present := make(map[string]struct{}, len(device.Channels))
	for _, channel := range device.Channels {
		present[channel.ID] = struct{}{}
	}
	for key, sample := range s.latest {
		if sample.Source.ID != device.SourceID || sample.DeviceID != device.ID {
			continue
		}
		if _, ok := present[sample.Channel.ID]; ok {
			continue
		}
		sample.Metric.Status = model.MetricMissing
		sample.Metric.Value = nil
		sample.Metric.Detail = "channel missing"
		s.latest[key] = sample
	}
}

func (s *Store) markDevicesUnknown(sourceID string) {
	for key, device := range s.devices {
		if device.SourceID == sourceID {
			device.Presence = model.PresenceUnknown
			s.devices[key] = device
		}
	}
}

func (s *Store) updateSourceState(result CollectResult, now time.Time, degraded bool) {
	status := model.SourceOK
	switch {
	case result.PollFailed:
		status = model.SourceUnavailable
	case result.DiscoveryFailed || degraded:
		status = model.SourceDegraded
	}
	state := s.sources[result.Source.ID]
	state.Source = result.Source
	state.Status = status
	state.Capabilities = append([]model.Capability(nil), result.Capabilities...)
	state.Detail = result.Detail
	if !now.IsZero() {
		attempt := now
		state.LastAttemptAt = &attempt
		if status == model.SourceOK {
			state.LastSuccessAt = &attempt
		}
	}
	s.sources[result.Source.ID] = state
}

func (s *Store) markMissingDeviceSamples(sourceID string) {
	missingDevices := make(map[string]struct{})
	for _, device := range s.devices {
		if device.SourceID == sourceID && device.Presence == model.PresenceMissing {
			missingDevices[device.ID] = struct{}{}
		}
	}
	for key, sample := range s.latest {
		if sample.Source.ID != sourceID {
			continue
		}
		if _, missing := missingDevices[sample.DeviceID]; !missing {
			continue
		}
		sample.Metric.Status = model.MetricMissing
		sample.Metric.Value = nil
		sample.Metric.Detail = "device missing"
		s.latest[key] = sample
	}
}

func (s *Store) markStaleSamples(sourceID string) {
	for key, sample := range s.latest {
		if sample.Source.ID != sourceID {
			continue
		}
		if sample.Metric.Status == model.MetricValid {
			sample.Metric.Status = model.MetricStale
		}
		s.latest[key] = sample
	}
}

func (s *Store) updateHistoryTime(now time.Time) {
	if !now.IsZero() && (s.historyNow.IsZero() || now.After(s.historyNow)) {
		s.historyNow = now
	}
}

// Snapshot returns a deep, deterministically ordered copy of live state.
func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshotLocked()
}

// History returns retained samples in insertion order for diagnostics/tests.
func (s *Store) History() []model.Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]model.Sample, 0, s.count)
	for i := 0; i < s.count; i++ {
		result = append(result, cloneSample(s.ring[(s.start+i)%s.capacity]))
	}
	return result
}

func (s *Store) snapshotLocked() Snapshot {
	snapshot := Snapshot{
		Revision:         s.revision,
		Synthetic:        false,
		Sources:          make([]model.SourceState, 0, len(s.sources)),
		Devices:          make([]model.Device, 0, len(s.devices)),
		Samples:          make([]model.Sample, 0, len(s.latest)),
		HistoryCount:     s.count,
		HistoryTruncated: s.historyTruncated,
	}
	if s.updatedAt != nil {
		updated := *s.updatedAt
		snapshot.UpdatedAt = &updated
	}
	for _, state := range s.sources {
		if state.Source.Type == model.SourceTypeSynthetic {
			snapshot.Synthetic = true
		}
		snapshot.Sources = append(snapshot.Sources, cloneSourceState(state))
	}
	for _, device := range s.devices {
		snapshot.Devices = append(snapshot.Devices, cloneDevice(device))
	}
	for _, sample := range s.latest {
		snapshot.Samples = append(snapshot.Samples, cloneSample(sample))
	}
	sort.Slice(snapshot.Sources, func(i, j int) bool {
		return snapshot.Sources[i].Source.ID < snapshot.Sources[j].Source.ID
	})
	sort.Slice(snapshot.Devices, func(i, j int) bool {
		if snapshot.Devices[i].SourceID == snapshot.Devices[j].SourceID {
			return snapshot.Devices[i].ID < snapshot.Devices[j].ID
		}
		return snapshot.Devices[i].SourceID < snapshot.Devices[j].SourceID
	})
	sort.Slice(snapshot.Samples, func(i, j int) bool {
		if snapshot.Samples[i].Source.ID == snapshot.Samples[j].Source.ID {
			return snapshot.Samples[i].Channel.ID < snapshot.Samples[j].Channel.ID
		}
		return snapshot.Samples[i].Source.ID < snapshot.Samples[j].Source.ID
	})
	return snapshot
}

func (s *Store) pushHistory(sample model.Sample) {
	if s.count == s.capacity {
		s.ring[s.start] = cloneSample(sample)
		s.start = (s.start + 1) % s.capacity
		s.historyTruncated = true
		return
	}
	index := (s.start + s.count) % s.capacity
	s.ring[index] = cloneSample(sample)
	s.count++
}

func (s *Store) pruneHistoryLocked() {
	// Age-based retention expiry is not capacity truncation. HistoryTruncated
	// remains set only when the finite ring overwrites retained samples.
	if s.historyNow.IsZero() || s.count == 0 {
		return
	}
	cutoff := s.historyNow.Add(-s.retention)
	expired := false
	for i := 0; i < s.count; i++ {
		sample := s.ring[(s.start+i)%s.capacity]
		if sample.ReceivedAt.Before(cutoff) {
			expired = true
			break
		}
	}
	if !expired {
		return
	}
	// Out-of-order samples are unusual in live collection. Compact only when
	// an expired sample is found, preserving all remaining samples.
	kept := make([]model.Sample, 0, s.count)
	for i := 0; i < s.count; i++ {
		sample := s.ring[(s.start+i)%s.capacity]
		if !sample.ReceivedAt.Before(cutoff) {
			kept = append(kept, sample)
		}
	}
	newRing := make([]model.Sample, s.capacity)
	copy(newRing, kept)
	s.ring = newRing
	s.start = 0
	s.count = len(kept)
}

func cloneDevice(device model.Device) model.Device {
	device.Channels = append([]model.Channel(nil), device.Channels...)
	if device.Channels == nil {
		device.Channels = []model.Channel{}
	}
	device.Metadata = cloneMetadata(device.Metadata)
	return device
}

func cloneMetadata(metadata map[string]any) map[string]any {
	if metadata == nil {
		return nil
	}
	cloned := make(map[string]any, len(metadata))
	for key, value := range metadata {
		cloned[key] = cloneMetadataValue(value)
	}
	return cloned
}

func cloneMetadataValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneMetadata(typed)
	case []any:
		result := make([]any, len(typed))
		for i, item := range typed {
			result[i] = cloneMetadataValue(item)
		}
		return result
	case map[string]string:
		result := make(map[string]string, len(typed))
		for key, item := range typed {
			result[key] = item
		}
		return result
	case []string:
		return append([]string(nil), typed...)
	default:
		return value
	}
}

func cloneSample(sample model.Sample) model.Sample {
	if sample.Metric.Value != nil {
		value := *sample.Metric.Value
		sample.Metric.Value = &value
	}
	return sample
}

func cloneSourceState(state model.SourceState) model.SourceState {
	state.Capabilities = append([]model.Capability(nil), state.Capabilities...)
	if state.LastAttemptAt != nil {
		value := *state.LastAttemptAt
		state.LastAttemptAt = &value
	}
	if state.LastSuccessAt != nil {
		value := *state.LastSuccessAt
		state.LastSuccessAt = &value
	}
	return state
}

func deviceKey(sourceID, deviceID string) string  { return sourceID + "/" + deviceID }
func sampleKey(sourceID, channelID string) string { return sourceID + "/" + channelID }
