// Package model defines TokenWatt's hardware-independent normalized telemetry model.
package model

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// SchemaVersion is the version of the normalized in-memory telemetry model.
const SchemaVersion = 1

// SourceType identifies the kind of producer. It is intentionally open to new
// collector implementations rather than being an NVIDIA-specific concept.
type SourceType string

const (
	SourceTypeSynthetic SourceType = "synthetic"
	SourceTypeNVML      SourceType = "nvml"
	SourceTypeHWMon     SourceType = "hwmon"
)

// Source identifies a telemetry producer independently of any one device.
type Source struct {
	ID   string     `json:"id"`
	Type SourceType `json:"type"`
	Name string     `json:"name"`
}

// Validate checks the identity fields required of every source.
func (s Source) Validate() error {
	if s.ID == "" {
		return errors.New("source id is required")
	}
	if s.Type == "" {
		return errors.New("source type is required")
	}
	return nil
}

// Presence describes the latest discovery state of a device.
type Presence string

const (
	PresencePresent Presence = "present"
	PresenceMissing Presence = "missing"
	PresenceUnknown Presence = "unknown"
)

// IdentityQuality describes whether ID can be treated as a permanent device
// identity. Topology identities are host-local and degraded identities are
// never silently joined to a later device.
type IdentityQuality string

const (
	IdentityStable   IdentityQuality = "stable"
	IdentityTopology IdentityQuality = "topology"
	IdentityDegraded IdentityQuality = "degraded"
	IdentityUnknown  IdentityQuality = "unknown"
)

// Device is a discovered physical or synthetic entity. PCI addresses and
// indices are metadata only; ID is the stable identity used by TokenWatt.
// Metadata contains source-neutral, JSON-serializable hardware properties such
// as driver version, architecture, current index, and topology capabilities.
type Device struct {
	ID              string          `json:"id"`
	SourceID        string          `json:"source_id"`
	Kind            string          `json:"kind"`
	Name            string          `json:"name"`
	Serial          string          `json:"serial,omitempty"`
	PCIAddress      string          `json:"pci_address,omitempty"`
	Presence        Presence        `json:"presence"`
	IdentityQuality IdentityQuality `json:"identity_quality,omitempty"`
	IdentityReason  string          `json:"identity_reason,omitempty"`
	Metadata        map[string]any  `json:"metadata,omitempty"`
	Channels        []Channel       `json:"channels"`
}

// Validate checks a device and all of its channel identities.
func (d Device) Validate() error {
	if d.ID == "" || d.SourceID == "" || d.Kind == "" {
		return errors.New("device id, source id, and kind are required")
	}
	switch d.Presence {
	case PresencePresent, PresenceMissing, PresenceUnknown:
	default:
		return fmt.Errorf("invalid device presence %q", d.Presence)
	}
	switch d.IdentityQuality {
	case "", IdentityStable, IdentityTopology, IdentityDegraded, IdentityUnknown:
	default:
		return fmt.Errorf("invalid device identity quality %q", d.IdentityQuality)
	}
	for _, channel := range d.Channels {
		if err := channel.Validate(d.ID, d.SourceID); err != nil {
			return fmt.Errorf("device %q: %w", d.ID, err)
		}
	}
	return nil
}

// MetricKind names a normalized telemetry measurement, not a vendor API field.
type MetricKind string

const (
	MetricPower              MetricKind = "power"
	MetricUtilization        MetricKind = "utilization"
	MetricTemperature        MetricKind = "temperature"
	MetricMemory             MetricKind = "memory" // legacy synthetic metric
	MetricMemoryUsed         MetricKind = "memory_used"
	MetricMemoryTotal        MetricKind = "memory_total"
	MetricMemoryUtilization  MetricKind = "memory_utilization"
	MetricInputVoltage       MetricKind = "input_voltage"
	MetricOutputVoltage      MetricKind = "output_voltage"
	MetricCurrent            MetricKind = "current"
	MetricClock              MetricKind = "clock"
	MetricFanSpeed           MetricKind = "fan_speed"
	MetricEnergy             MetricKind = "energy"
	MetricPowerLimit         MetricKind = "power_limit"
	MetricPCIELinkGeneration MetricKind = "pcie_link_generation"
	MetricPCIELinkWidth      MetricKind = "pcie_link_width"
)

// Unit is an explicit unit of measure. It is never inferred from a display name.
type Unit string

const (
	UnitWatts     Unit = "W"
	UnitPercent   Unit = "%"
	UnitCelsius   Unit = "C"
	UnitMebibytes Unit = "MiB"
	UnitVolts     Unit = "V"
	UnitAmperes   Unit = "A"
	UnitMegahertz Unit = "MHz"
	UnitRPM       Unit = "RPM"
	UnitWattHours Unit = "Wh"
	UnitCount     Unit = "count"
)

// PowerScope identifies the physical boundary of a power measurement.
// GPU board, selected-GPU combined, PSU DC, estimated AC, and measured AC are
// distinct scopes and must never be added together.
type PowerScope string

const (
	PowerScopeGPUBoard            PowerScope = "gpu_board"
	PowerScopeGPUBoardCombined    PowerScope = "gpu_board_combined"
	PowerScopePSUDCOutput         PowerScope = "psu_dc_output"
	PowerScopePSURailOutput       PowerScope = "psu_rail_output"
	PowerScopePSUACInputEstimated PowerScope = "psu_ac_input_estimated"
	PowerScopeSystemACMeasured    PowerScope = "system_ac_measured"
)

// Channel is the stable identity and semantics of one metric on one device.
type Channel struct {
	ID         string     `json:"id"`
	DeviceID   string     `json:"device_id"`
	SourceID   string     `json:"source_id"`
	Metric     MetricKind `json:"metric"`
	Unit       Unit       `json:"unit"`
	PowerScope PowerScope `json:"power_scope,omitempty"`
}

// Validate checks channel identity, units, and physical power scope.
func (c Channel) Validate(deviceID, sourceID string) error {
	if c.ID == "" || c.DeviceID == "" || c.SourceID == "" {
		return errors.New("channel id, device id, and source id are required")
	}
	if c.DeviceID != deviceID || c.SourceID != sourceID {
		return errors.New("channel identity does not match its device")
	}
	expectedUnit, err := unitForMetric(c.Metric)
	if err != nil {
		return err
	}
	// Fan speed is reported by NVML as a percentage and by hwmon as RPM.
	// The channel unit, rather than the vendor, determines which is used.
	if c.Metric == MetricFanSpeed && c.Unit == UnitRPM {
		expectedUnit = UnitRPM
	}
	if c.Unit != expectedUnit {
		return fmt.Errorf("channel %q has unit %q, expected %q", c.ID, c.Unit, expectedUnit)
	}
	return c.validatePowerScope()
}

func (c Channel) validatePowerScope() error {
	switch c.Metric {
	case MetricPower, MetricEnergy, MetricPowerLimit:
		if !validPowerScope(c.PowerScope) {
			return fmt.Errorf("channel %q has invalid physical power scope %q", c.ID, c.PowerScope)
		}
	default:
		if c.PowerScope != "" {
			return fmt.Errorf("non-power channel %q must not have a power scope", c.ID)
		}
	}
	return nil
}

func unitForMetric(metric MetricKind) (Unit, error) {
	switch metric {
	case MetricPower, MetricPowerLimit:
		return UnitWatts, nil
	case MetricUtilization, MetricMemoryUtilization, MetricFanSpeed:
		// Fan speed has a unit-specific channel definition. The common percent
		// unit is retained here for NVML's fan-speed query; PSU fans use RPM.
		if metric == MetricFanSpeed {
			return UnitPercent, nil
		}
		return UnitPercent, nil
	case MetricTemperature:
		return UnitCelsius, nil
	case MetricMemory, MetricMemoryUsed, MetricMemoryTotal:
		return UnitMebibytes, nil
	case MetricInputVoltage, MetricOutputVoltage:
		return UnitVolts, nil
	case MetricCurrent:
		return UnitAmperes, nil
	case MetricClock:
		return UnitMegahertz, nil
	case MetricEnergy:
		return UnitWattHours, nil
	case MetricPCIELinkGeneration, MetricPCIELinkWidth:
		return UnitCount, nil
	default:
		return "", fmt.Errorf("unsupported metric kind %q", metric)
	}
}

func validPowerScope(scope PowerScope) bool {
	switch scope {
	case PowerScopeGPUBoard, PowerScopeGPUBoardCombined, PowerScopePSUDCOutput, PowerScopePSURailOutput, PowerScopePSUACInputEstimated, PowerScopeSystemACMeasured:
		return true
	default:
		return false
	}
}

// MetricStatus describes availability and quality independently of value.
type MetricStatus string

const (
	MetricValid       MetricStatus = "valid"
	MetricStale       MetricStatus = "stale"
	MetricMissing     MetricStatus = "missing"
	MetricUnsupported MetricStatus = "unsupported"
	MetricInvalid     MetricStatus = "invalid"
)

// MeasurementNature distinguishes measured, estimated, interpolated, and
// simulated values. Synthetic telemetry is never labelled as measured hardware.
type MeasurementNature string

const (
	NatureMeasured     MeasurementNature = "measured"
	NatureEstimated    MeasurementNature = "estimated"
	NatureInterpolated MeasurementNature = "interpolated"
	NatureSimulated    MeasurementNature = "simulated"
)

// Metric is one normalized value. Value is nil for missing, unsupported, and
// invalid states; unavailable values are never represented as numeric zero.
type Metric struct {
	Value        *float64          `json:"value"`
	Unit         Unit              `json:"unit"`
	PowerScope   PowerScope        `json:"power_scope,omitempty"`
	Status       MetricStatus      `json:"status"`
	Nature       MeasurementNature `json:"nature"`
	Detail       string            `json:"detail,omitempty"`
	CounterEpoch string            `json:"counter_epoch,omitempty"`
	CounterReset bool              `json:"counter_reset,omitempty"`
}

// Validate checks value quality, units, scope, and numeric sanity.
func (m Metric) Validate(channel Channel) error {
	if (m.CounterEpoch != "" || m.CounterReset) && channel.Metric != MetricEnergy {
		return errors.New("counter metadata is only valid for energy channels")
	}
	if m.Unit != channel.Unit || m.PowerScope != channel.PowerScope {
		return errors.New("metric unit or power scope does not match its channel")
	}
	if err := m.validateStatus(); err != nil {
		return err
	}
	if err := m.validateNature(); err != nil {
		return err
	}
	if err := m.validateValuePresence(); err != nil {
		return err
	}
	if m.Value != nil {
		return validateMetricValue(*m.Value, channel.Metric)
	}
	return nil
}

func (m Metric) validateStatus() error {
	switch m.Status {
	case MetricValid, MetricStale, MetricMissing, MetricUnsupported, MetricInvalid:
		return nil
	default:
		return fmt.Errorf("invalid metric status %q", m.Status)
	}
}

func (m Metric) validateNature() error {
	switch m.Nature {
	case NatureMeasured, NatureEstimated, NatureInterpolated, NatureSimulated:
		return nil
	default:
		return fmt.Errorf("invalid measurement nature %q", m.Nature)
	}
}

func (m Metric) validateValuePresence() error {
	switch m.Status {
	case MetricValid:
		if m.Value == nil {
			return errors.New("valid metric must have a value")
		}
	case MetricMissing, MetricUnsupported, MetricInvalid:
		if m.Value != nil {
			return errors.New("unavailable metric must have a nil value")
		}
	}
	return nil
}

func validateMetricValue(value float64, kind MetricKind) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return errors.New("metric value must be finite")
	}
	switch kind {
	case MetricPower, MetricMemory, MetricMemoryUsed, MetricMemoryTotal, MetricEnergy,
		MetricPowerLimit, MetricInputVoltage, MetricOutputVoltage, MetricCurrent,
		MetricClock, MetricFanSpeed, MetricPCIELinkGeneration, MetricPCIELinkWidth:
		if value < 0 {
			return fmt.Errorf("%s values cannot be negative", kind)
		}
	case MetricUtilization, MetricMemoryUtilization:
		if value < 0 || value > 100 {
			return fmt.Errorf("%s must be between 0 and 100 percent", kind)
		}
	case MetricTemperature:
		if value < -273.15 {
			return errors.New("temperature cannot be below absolute zero")
		}
	}
	return nil
}

// Sample is the common envelope for normalized collector output.
type Sample struct {
	SchemaVersion int       `json:"schema_version"`
	Source        Source    `json:"source"`
	DeviceID      string    `json:"device_id"`
	Channel       Channel   `json:"channel"`
	ObservedAt    time.Time `json:"observed_at"`
	ReceivedAt    time.Time `json:"received_at"`
	Sequence      uint64    `json:"sequence"`
	Epoch         uint64    `json:"epoch"`
	Metric        Metric    `json:"metric"`
}

// Normalize converts wall-clock timestamps to UTC and removes monotonic clock
// data from the serializable representation.
func (s Sample) Normalize() Sample {
	s.ObservedAt = s.ObservedAt.UTC()
	s.ReceivedAt = s.ReceivedAt.UTC()
	return s
}

// Validate checks the complete sample envelope and its normalized metric.
func (s Sample) Validate() error {
	if s.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported schema version %d", s.SchemaVersion)
	}
	if err := s.Source.Validate(); err != nil {
		return err
	}
	if s.DeviceID == "" || s.DeviceID != s.Channel.DeviceID || s.Source.ID != s.Channel.SourceID {
		return errors.New("sample identity does not match its channel")
	}
	if s.ObservedAt.IsZero() || s.ReceivedAt.IsZero() {
		return errors.New("observed and received timestamps are required")
	}
	if s.Sequence == 0 {
		return errors.New("sample sequence must be greater than zero")
	}
	if s.Epoch == 0 {
		return errors.New("sample epoch must be greater than zero")
	}
	if err := s.Channel.Validate(s.DeviceID, s.Source.ID); err != nil {
		return err
	}
	return s.Metric.Validate(s.Channel)
}

// SourceStatus is the latest collection state for a source.
type SourceStatus string

const (
	SourcePending     SourceStatus = "pending"
	SourceOK          SourceStatus = "ok"
	SourceDegraded    SourceStatus = "degraded"
	SourceUnavailable SourceStatus = "unavailable"
)

// CapabilityStatus describes a source capability without exposing internal
// implementation errors to API clients.
type CapabilityStatus string

const (
	CapabilityAvailable   CapabilityStatus = "available"
	CapabilityUnavailable CapabilityStatus = "unavailable"
	CapabilityDegraded    CapabilityStatus = "degraded"
	CapabilityUnknown     CapabilityStatus = "unknown"
)

// Capability is a source-neutral hardware or collection capability.
type Capability struct {
	ID     string           `json:"id"`
	Status CapabilityStatus `json:"status"`
	Detail string           `json:"detail,omitempty"`
}

// SourceState is safe to project to API clients. Internal error details are
// deliberately kept out of this type and are logged only by the application.
type SourceState struct {
	Source        Source       `json:"source"`
	Status        SourceStatus `json:"status"`
	LastAttemptAt *time.Time   `json:"last_attempt_at,omitempty"`
	LastSuccessAt *time.Time   `json:"last_success_at,omitempty"`
	Capabilities  []Capability `json:"capabilities,omitempty"`
	Detail        string       `json:"detail,omitempty"`
}
