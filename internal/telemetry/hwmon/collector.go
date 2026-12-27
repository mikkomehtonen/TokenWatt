package hwmon

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
	"tokenwatt/internal/telemetry"
)

const (
	// SourceID is the stable collector source identity.
	SourceID         = "hwmon"
	defaultSysfsRoot = "/sys/class/hwmon"
)

var (
	_ telemetry.Collector          = (*Collector)(nil)
	_ telemetry.TimeoutCollector   = (*Collector)(nil)
	_ telemetry.CapabilityReporter = (*Collector)(nil)
)

type cachedDevice struct {
	device model.Device
	specs  []channelSpec
	epoch  uint64
}

// Collector discovers and polls supported Corsair PSU hwmon devices.
type Collector struct {
	mu sync.Mutex

	clock  clock.Clock
	config config.HWMon
	fs     FS
	source model.Source

	devices          map[string]*cachedDevice
	epochs           map[string]uint64
	present          map[string]bool
	sequence         uint64
	degradedRevision uint64
	degradedAliases  map[string]string
	attempted        bool
	discovered       bool
	discoveryOK      bool
	closed           bool
}

// New constructs a collector backed by the operating system filesystem. An
// optional filesystem can be supplied for deterministic tests. Configuration
// should already have been validated by config.Load or Config.Validate.
func New(cfg config.HWMon, clockImpl clock.Clock, filesystems ...FS) *Collector {
	var fs FS = OSFS{}
	if len(filesystems) > 0 {
		fs = filesystems[0]
	}
	return NewWithFS(cfg, clockImpl, fs)
}

// NewWithFS constructs a collector with an injected filesystem. A nil filesystem
// selects OSFS, and a nil clock selects the real clock.
func NewWithFS(cfg config.HWMon, clockImpl clock.Clock, fs FS) *Collector {
	if clockImpl == nil {
		clockImpl = clock.NewReal()
	}
	if fs == nil {
		fs = OSFS{}
	}
	if cfg.SysfsRoot == "" {
		cfg.SysfsRoot = defaultSysfsRoot
	}
	return &Collector{
		clock:           clockImpl,
		config:          cfg,
		fs:              fs,
		source:          model.Source{ID: SourceID, Type: model.SourceTypeHWMon, Name: "Linux hwmon"},
		devices:         make(map[string]*cachedDevice),
		degradedAliases: make(map[string]string),
		epochs:          make(map[string]uint64),
		present:         make(map[string]bool),
	}
}

// Source returns the stable hwmon source identity.
func (c *Collector) Source() model.Source { return c.source }

// Interval returns the configured collection interval.
func (c *Collector) Interval() time.Duration { return c.config.Interval.Duration }

// DiscoveryTimeout returns the configured discovery budget.
func (c *Collector) DiscoveryTimeout() time.Duration {
	return c.config.DiscoveryTimeout.Duration
}

// PollTimeout returns the configured polling budget.
func (c *Collector) PollTimeout() time.Duration { return c.config.PollTimeout.Duration }

// Discover dynamically scans the hwmon class and atomically replaces the cached
// device set. A failed scan leaves the previous cache and epochs untouched.
func (c *Collector) Discover(ctx context.Context) ([]model.Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("hwmon collector is closed")
	}
	c.attempted = true
	found, scanErr := c.scan(ctx)
	if ctx.Err() != nil {
		c.discoveryOK = false
		return nil, ctx.Err()
	}
	if scanErr != nil {
		c.discoveryOK = false
		if len(found) > 0 {
			c.commitDiscovery(found, false)
			c.discovered = true
		}
		return c.cachedDevicesLocked(), scanErr
	}
	c.commitDiscovery(found, true)
	c.discovered = true
	c.discoveryOK = true
	return c.cachedDevicesLocked(), nil
}

func (c *Collector) commitDiscovery(found []discoveredDevice, complete bool) {
	current := make(map[string]struct{}, len(found))
	for i := range found {
		id := c.prepareDiscoveredDevice(&found[i])
		c.cacheDiscoveredDevice(&found[i], id)
		current[id] = struct{}{}
	}
	if complete {
		c.removeMissingDevices(current)
	}
}

func (c *Collector) prepareDiscoveredDevice(device *discoveredDevice) string {
	baseID := device.device.ID
	id := baseID
	if alias := c.degradedAliases[baseID]; alias != "" {
		id = alias
		device.setID(id)
	}
	if device.device.IdentityQuality != model.IdentityDegraded {
		return id
	}
	previous, exists := c.devices[id]
	if !exists || previous.device.IdentityQuality != model.IdentityDegraded ||
		previous.device.Metadata["resolved_path"] == device.device.Metadata["resolved_path"] {
		return id
	}
	previousID := id
	c.degradedRevision++
	id = fmt.Sprintf("%s:replacement:%d", id, c.degradedRevision)
	device.setID(id)
	c.degradedAliases[baseID] = id
	c.degradedAliases[previousID] = id
	delete(c.devices, previousID)
	c.present[previousID] = false
	return id
}

func (c *Collector) cacheDiscoveredDevice(device *discoveredDevice, id string) {
	epoch := c.epochs[id]
	if !c.present[id] {
		if epoch == 0 {
			epoch = 1
		} else {
			epoch++
		}
	}
	c.epochs[id] = epoch
	c.present[id] = true
	c.devices[id] = &cachedDevice{device: cloneDevice(device.device), specs: device.specs, epoch: epoch}
}

func (c *Collector) removeMissingDevices(current map[string]struct{}) {
	for id := range c.devices {
		if _, ok := current[id]; !ok {
			delete(c.devices, id)
		}
	}
	for id := range c.present {
		if _, ok := current[id]; !ok {
			c.present[id] = false
		}
	}
}

func cloneDevice(device model.Device) model.Device {
	device.Channels = append([]model.Channel(nil), device.Channels...)
	if device.Metadata != nil {
		metadata := make(map[string]any, len(device.Metadata))
		for key, value := range device.Metadata {
			metadata[key] = value
		}
		device.Metadata = metadata
	}
	return device
}

func (c *Collector) cachedDevicesLocked() []model.Device {
	ids := make([]string, 0, len(c.devices))
	for id := range c.devices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	devices := make([]model.Device, 0, len(ids))
	for _, id := range ids {
		devices = append(devices, cloneDevice(c.devices[id].device))
	}
	return devices
}

// Close prevents subsequent discovery and polling. It is idempotent.
func (c *Collector) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}
