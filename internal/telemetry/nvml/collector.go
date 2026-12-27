package nvml

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
)

type deviceState struct {
	backendDevice   Device
	modelDevice     model.Device
	epoch           uint64
	missing         bool
	counterEpoch    string
	lastEnergy      *uint64
	energySupported bool
	energyAvailable bool
	energyFailed    bool
}

// Collector owns one serialized NVML lifecycle and the presence/counter state
// for dynamically discovered GPUs.
type Collector struct {
	config     config.Hardware
	clock      clock.Clock
	backend    Backend
	backendErr error
	source     model.Source

	calls         chan struct{}
	done          chan struct{}
	closeFinished chan struct{}
	mu            sync.Mutex

	closed           bool
	closeErr         error
	initialized      bool
	initErr          error
	discovered       bool
	discoveryOK      bool
	driverVersion    string
	sequence         uint64
	nextCounter      uint64
	degradedRevision uint64
	degradedAliases  map[string]string
	states           map[string]*deviceState
	lastErrors       []error
}

// Source returns the stable NVML source identity.
func (c *Collector) Source() model.Source { return c.source }

// Interval returns the configured polling interval.
func (c *Collector) Interval() time.Duration { return c.config.Interval.Duration }

// Discover initializes NVML when necessary and dynamically rediscover GPUs.
func (c *Collector) Discover(ctx context.Context) ([]model.Device, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}
	defer c.release()
	return c.discoverLocked(ctx)
}

func (c *Collector) discoverLocked(ctx context.Context) ([]model.Device, error) {
	if err := c.ensureInitialized(); err != nil {
		c.rememberError(err)
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	devices, discoveryErr := c.backend.Discover()
	var driverErr error
	driverVersion, driverErr := c.backend.DriverVersion()
	c.mu.Lock()
	if driverErr == nil {
		c.driverVersion = driverVersion
	}
	c.discovered = true
	c.discoveryOK = discoveryErr == nil
	present := c.applyDiscoveryLocked(devices, discoveryErr == nil)
	c.mu.Unlock()
	if driverErr != nil {
		c.rememberError(driverErr)
	}
	if discoveryErr != nil {
		c.rememberError(discoveryErr)
	}
	return present, discoveryErr
}

// Poll reads each supported metric independently. Individual query failures
// become metric states; source-level initialization/discovery errors are returned.
func (c *Collector) Poll(ctx context.Context) ([]model.Sample, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}
	defer c.release()
	if err := c.ensureInitialized(); err != nil {
		c.rememberError(err)
		return nil, err
	}
	c.mu.Lock()
	if !c.discovered || (!c.discoveryOK && len(c.presentStatesLocked()) == 0) {
		c.mu.Unlock()
		devices, err := c.discoverLocked(ctx)
		if err != nil {
			return nil, errors.Join(err, ctx.Err())
		}
		_ = devices
		c.mu.Lock()
	}
	states := c.presentStatesLocked()
	c.sequence++
	sequence := c.sequence
	now := c.clock.Now().UTC()
	c.mu.Unlock()

	samples := make([]model.Sample, 0, len(states)*(len(metricDefinitions)+1))
	for _, state := range states {
		for _, definition := range metricDefinitions {
			if err := ctx.Err(); err != nil {
				return samples, err
			}
			value, err := c.backend.Read(state.backendDevice, definition.key)
			samples = append(samples, c.makeSample(state, definition, value, err, now, sequence))
		}
		rawEnergy, err := c.backend.Energy(state.backendDevice)
		samples = append(samples, c.makeEnergySample(state, rawEnergy, err, now, sequence))
	}
	return samples, nil
}

func (c *Collector) presentStatesLocked() []*deviceState {
	states := make([]*deviceState, 0, len(c.states))
	for _, state := range c.states {
		if !state.missing {
			states = append(states, state)
		}
	}
	sort.Slice(states, func(i, j int) bool { return states[i].modelDevice.ID < states[j].modelDevice.ID })
	return states
}

func (c *Collector) makeSample(state *deviceState, definition metricDefinition, value float64, queryErr error, now time.Time, sequence uint64) model.Sample {
	metric := model.Metric{Unit: definition.unit, PowerScope: definition.scope, Status: model.MetricValid, Nature: model.NatureMeasured}
	switch {
	case queryErr != nil:
		metric.Status, metric.Detail = unavailableStatus(queryErr)
	case !finite(value):
		metric.Status, metric.Detail = model.MetricInvalid, "NVML returned a non-finite value"
	default:
		metric.Value = floatPointer(value)
	}
	sample := model.Sample{
		SchemaVersion: model.SchemaVersion, Source: c.source, DeviceID: state.modelDevice.ID,
		Channel: channelFor(state.modelDevice.ID, definition), ObservedAt: now, ReceivedAt: now,
		Sequence: sequence, Epoch: state.epoch, Metric: metric,
	}
	if err := sample.Validate(); err != nil {
		sample.Metric.Status = model.MetricInvalid
		sample.Metric.Value = nil
		sample.Metric.Detail = "NVML returned an invalid value: " + err.Error()
	}
	return sample
}

func (c *Collector) makeEnergySample(state *deviceState, raw uint64, queryErr error, now time.Time, sequence uint64) model.Sample {
	c.mu.Lock()
	defer c.mu.Unlock()
	metric := model.Metric{
		Unit: energyDefinition.unit, PowerScope: energyDefinition.scope,
		Status: model.MetricValid, Nature: model.NatureMeasured, CounterEpoch: state.counterEpoch,
	}
	switch {
	case queryErr != nil:
		metric.Status, metric.Detail = unavailableStatus(queryErr)
		metric.CounterEpoch = ""
		// A gap makes the old counter baseline unusable. The next successful
		// reading starts a new epoch instead of joining across that gap.
		state.counterEpoch = ""
		state.lastEnergy = nil
		state.energyAvailable = false
		state.energyFailed = true
	case state.counterEpoch == "":
		state.counterEpoch = c.newCounterEpochLocked(state.modelDevice.ID)
		metric.CounterEpoch = state.counterEpoch
		state.lastEnergy = uint64Pointer(raw)
		state.energySupported = true
		state.energyAvailable = true
		state.energyFailed = false
		metric.Value = energyValue(raw)
	case state.lastEnergy != nil && raw < *state.lastEnergy:
		state.counterEpoch = c.newCounterEpochLocked(state.modelDevice.ID)
		state.lastEnergy = nil
		state.energySupported = true
		state.energyAvailable = false
		state.energyFailed = false
		metric.CounterEpoch = state.counterEpoch
		metric.CounterReset = true
		metric.Status, metric.Detail = model.MetricInvalid, "NVML energy counter decreased; starting a new counter epoch"
	default:
		state.lastEnergy = uint64Pointer(raw)
		state.energySupported = true
		state.energyAvailable = true
		state.energyFailed = false
		metric.Value = energyValue(raw)
	}
	return model.Sample{
		SchemaVersion: model.SchemaVersion, Source: c.source, DeviceID: state.modelDevice.ID,
		Channel: channelFor(state.modelDevice.ID, energyDefinition), ObservedAt: now, ReceivedAt: now,
		Sequence: sequence, Epoch: state.epoch, Metric: metric,
	}
}

func unavailableStatus(err error) (model.MetricStatus, string) {
	switch {
	case errors.Is(err, ErrUnsupported):
		return model.MetricUnsupported, err.Error()
	case errors.Is(err, ErrDeviceUnavailable):
		return model.MetricMissing, err.Error()
	default:
		return model.MetricInvalid, err.Error()
	}
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func floatPointer(value float64) *float64 { return &value }
func uint64Pointer(value uint64) *uint64  { return &value }
func energyValue(millijoules uint64) *float64 {
	value := float64(millijoules) / 3_600_000 // NVML mJ -> Wh
	return &value
}

func (c *Collector) newCounterEpochLocked(deviceID string) string {
	c.nextCounter++
	return fmt.Sprintf("%s:counter:%d", deviceID, c.nextCounter)
}
