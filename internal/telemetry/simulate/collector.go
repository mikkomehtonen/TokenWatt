// Package simulate implements the deterministic backend synthetic collector.
package simulate

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
)

const sourceID = "synthetic"

var metricDefinitions = []struct {
	kind  model.MetricKind
	unit  model.Unit
	scope model.PowerScope
}{
	{kind: model.MetricPower, unit: model.UnitWatts, scope: model.PowerScopeGPUBoard},
	{kind: model.MetricUtilization, unit: model.UnitPercent},
	{kind: model.MetricTemperature, unit: model.UnitCelsius},
	{kind: model.MetricMemory, unit: model.UnitMebibytes},
}

// Collector produces repeatable telemetry from a scripted tick timeline. It
// does not probe or substitute for real hardware.
type Collector struct {
	mu sync.Mutex

	clock    clock.Clock
	config   config.Synthetic
	source   model.Source
	present  []bool
	epochs   []uint64
	statuses map[model.MetricKind]model.MetricStatus

	tick         uint64
	sequence     uint64
	preparedTick uint64
	hasPrepared  bool
	scriptIndex  int
	closed       bool
}

// New constructs a synthetic collector. Configuration should already have
// been validated by config.Load or Config.Validate.
func New(cfg config.Synthetic, clock clock.Clock) *Collector {
	present := make([]bool, cfg.GPUCount)
	epochs := make([]uint64, cfg.GPUCount)
	for i := range present {
		present[i] = true
		epochs[i] = 1
	}
	return &Collector{
		clock:  clock,
		config: cfg,
		source: model.Source{
			ID:   sourceID,
			Type: model.SourceTypeSynthetic,
			Name: "Synthetic telemetry",
		},
		present:  present,
		epochs:   epochs,
		statuses: make(map[model.MetricKind]model.MetricStatus),
	}
}

// Source returns the stable synthetic source identity.
func (c *Collector) Source() model.Source { return c.source }

// Interval returns the configured collection interval.
func (c *Collector) Interval() time.Duration { return c.config.Interval.Duration }

// Discover returns the currently present synthetic devices and all channels.
func (c *Collector) Discover(ctx context.Context) ([]model.Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("synthetic collector is closed")
	}
	c.prepareLocked()
	devices := make([]model.Device, 0, c.config.GPUCount)
	for i := range c.present {
		if c.present[i] {
			devices = append(devices, c.deviceLocked(i))
		}
	}
	return devices, nil
}

// Poll returns one deterministic sample per present device and metric.
func (c *Collector) Poll(ctx context.Context) ([]model.Sample, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("synthetic collector is closed")
	}
	c.prepareLocked()
	now := c.clock.Now().UTC()
	c.sequence++
	sequence := c.sequence
	samples := make([]model.Sample, 0, len(c.present)*len(metricDefinitions))
	for i := range c.present {
		if !c.present[i] {
			continue
		}
		device := c.deviceLocked(i)
		for _, definition := range metricDefinitions {
			channel := channelFor(device, definition.kind, definition.unit, definition.scope)
			status := c.statuses[definition.kind]
			if status == "" {
				status = model.MetricValid
			}
			var value *float64
			if status == model.MetricValid || status == model.MetricStale {
				generated := deterministicValue(definition.kind, i, c.tick)
				value = &generated
			}
			detail := ""
			if status != model.MetricValid {
				detail = "scripted " + string(status)
			}
			samples = append(samples, model.Sample{
				SchemaVersion: model.SchemaVersion,
				Source:        c.source,
				DeviceID:      device.ID,
				Channel:       channel,
				ObservedAt:    now,
				ReceivedAt:    now,
				Sequence:      sequence,
				Epoch:         c.epochs[i],
				Metric: model.Metric{
					Value:      value,
					Unit:       definition.unit,
					PowerScope: definition.scope,
					Status:     status,
					Nature:     model.NatureSimulated,
					Detail:     detail,
				},
			})
		}
	}
	c.tick++
	c.hasPrepared = false
	return samples, nil
}

// Close prevents further discovery or polling.
func (c *Collector) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

func (c *Collector) prepareLocked() {
	if c.hasPrepared && c.preparedTick == c.tick {
		return
	}
	for c.scriptIndex < len(c.config.Script) && c.config.Script[c.scriptIndex].At <= c.tick {
		event := c.config.Script[c.scriptIndex]
		switch event.Action {
		case "metric_status":
			c.statuses[model.MetricKind(event.Metric)] = model.MetricStatus(event.Status)
		case "remove_last_gpu":
			for i := len(c.present) - 1; i >= 0; i-- {
				if c.present[i] {
					c.present[i] = false
					break
				}
			}
		case "restore_gpus":
			for i := range c.present {
				if !c.present[i] {
					c.epochs[i]++
					c.present[i] = true
				}
			}
		}
		c.scriptIndex++
	}
	c.preparedTick = c.tick
	c.hasPrepared = true
}

func (c *Collector) deviceLocked(index int) model.Device {
	id := fmt.Sprintf("synthetic:gpu:%d", index)
	device := model.Device{
		ID:       id,
		SourceID: sourceID,
		Kind:     "gpu",
		Name:     fmt.Sprintf("Synthetic GPU %d", index),
		Serial:   fmt.Sprintf("synthetic-%d", index),
		Presence: model.PresencePresent,
	}
	for _, definition := range metricDefinitions {
		device.Channels = append(device.Channels, channelFor(device, definition.kind, definition.unit, definition.scope))
	}
	return device
}

func channelFor(device model.Device, kind model.MetricKind, unit model.Unit, scope model.PowerScope) model.Channel {
	return model.Channel{
		ID:         device.ID + ":" + string(kind),
		DeviceID:   device.ID,
		SourceID:   device.SourceID,
		Metric:     kind,
		Unit:       unit,
		PowerScope: scope,
	}
}

func deterministicValue(kind model.MetricKind, deviceIndex int, tick uint64) float64 {
	switch kind {
	case model.MetricPower:
		return 80 + float64(deviceIndex*17) + float64(tick%5)*7
	case model.MetricUtilization:
		return float64((deviceIndex*13+int(tick%17)*7)%61) + 35
	case model.MetricTemperature:
		return 42 + float64((deviceIndex*5+int(tick%7)*3)%20)
	case model.MetricMemory:
		return 2048 + float64(deviceIndex*1024) + float64(tick%8)*256
	default:
		return 0
	}
}
