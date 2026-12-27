// Package nvml implements NVIDIA GPU discovery and telemetry through a
// runtime-loaded NVML binding. NVIDIA-specific code is confined to this package.
package nvml

import (
	"errors"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
)

const sourceID = "nvml"

var (
	// ErrUnsupported means that the NVML library or device does not implement a
	// requested query. It is not a collection failure for unrelated metrics.
	ErrUnsupported = errors.New("NVML query is unsupported")
	// ErrPermission means that the NVML query was denied by the driver.
	ErrPermission = errors.New("NVML query permission denied")
	// ErrDeviceUnavailable means that the device disappeared or is inaccessible.
	ErrDeviceUnavailable = errors.New("NVML device is unavailable")
)

// MetricKey identifies an NVML query without leaking that API into the
// normalized model. Energy has a separate method to preserve its uint64 counter.
type MetricKey string

const (
	KeyPower                 MetricKey = "power"
	KeyUtilization           MetricKey = "utilization"
	KeyMemoryUtilization     MetricKey = "memory_utilization"
	KeyMemoryUsed            MetricKey = "memory_used"
	KeyMemoryTotal           MetricKey = "memory_total"
	KeyTemperature           MetricKey = "temperature"
	KeyGraphicsClock         MetricKey = "graphics_clock"
	KeyMemoryClock           MetricKey = "memory_clock"
	KeyPCIECurrentGeneration MetricKey = "pcie_current_generation"
	KeyPCIECurrentWidth      MetricKey = "pcie_current_width"
	KeyFanSpeed              MetricKey = "fan_speed"
	KeyConfiguredPowerLimit  MetricKey = "configured_power_limit"
	KeyEnforcedPowerLimit    MetricKey = "enforced_power_limit"
)

// Device is the backend's opaque NVML device handle and discovered identity
// metadata. Optional capability fields are nil when their query is unsupported.
type Device struct {
	Handle                    uintptr
	UUID                      string
	Name                      string
	PCI                       string
	Index                     uint32
	TotalVRAM                 *uint64
	Architecture              string
	CurrentPCIELinkGeneration *uint32
	CurrentPCIELinkWidth      *uint32
	MaximumPCIELinkGeneration *uint32
	MaximumPCIELinkWidth      *uint32
	ConfiguredPowerLimitWatts *float64
	Errors                    []error
}

// Backend is the small NVML boundary used by the collector and fake tests.
// Implementations must be safe to call serially; the collector serializes calls.
type Backend interface {
	Initialize() error
	Shutdown() error
	DriverVersion() (string, error)
	Discover() ([]Device, error)
	Read(Device, MetricKey) (float64, error)
	Energy(Device) (uint64, error)
}

// LibraryStatus is optionally implemented by backends that can report dynamic
// library loading details for the diagnostic command.
type LibraryStatus interface {
	LibraryStatus() (available bool, path string)
}

// New constructs a collector using the production runtime-loaded binding.
func New(cfg config.Hardware, clockImpl clock.Clock) *Collector {
	backend, err := newNativeBackend()
	return newCollector(cfg, clockImpl, backend, err)
}

// NewWithBackend constructs a collector with an injected NVML boundary. It is
// intended for deterministic tests and embedders that provide their own binding.
func NewWithBackend(cfg config.Hardware, clockImpl clock.Clock, backend Backend) *Collector {
	return newCollector(cfg, clockImpl, backend, nil)
}

func newCollector(cfg config.Hardware, clockImpl clock.Clock, backend Backend, backendErr error) *Collector {
	if clockImpl == nil {
		clockImpl = clock.NewReal()
	}
	collector := &Collector{
		config:          cfg,
		clock:           clockImpl,
		backend:         backend,
		backendErr:      backendErr,
		source:          model.Source{ID: sourceID, Type: model.SourceTypeNVML, Name: "NVIDIA NVML"},
		calls:           make(chan struct{}, 1),
		done:            make(chan struct{}),
		closeFinished:   make(chan struct{}),
		degradedAliases: make(map[string]string),
		states:          make(map[string]*deviceState),
		lastErrors:      make([]error, 0),
	}
	if backendErr != nil {
		collector.lastErrors = append(collector.lastErrors, backendErr)
	}
	return collector
}

// DiscoveryTimeout and PollTimeout implement telemetry.TimeoutCollector.
func (c *Collector) DiscoveryTimeout() time.Duration { return c.config.DiscoveryTimeout.Duration }
func (c *Collector) PollTimeout() time.Duration      { return c.config.PollTimeout.Duration }
