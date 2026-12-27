package hwmon

import (
	"context"
	"errors"
	"sort"
	"time"

	"tokenwatt/internal/model"
)

// Poll reads the cached discovery set. It does not rescan sysfs or follow a
// changed hwmon class symlink to a potentially different device.
func (c *Collector) Poll(ctx context.Context) ([]model.Sample, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("hwmon collector is closed")
	}
	if !c.discovered {
		return nil, errors.New("hwmon collector has not been discovered")
	}
	now := c.clock.Now().UTC()
	c.sequence++
	sequence := c.sequence
	ids := make([]string, 0, len(c.devices))
	for id := range c.devices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	samples := make([]model.Sample, 0)
	for _, id := range ids {
		device := c.devices[id]
		for _, spec := range device.specs {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			samples = append(samples, c.sampleFor(device, spec, now, sequence))
		}
	}
	return samples, nil
}

func (c *Collector) sampleFor(device *cachedDevice, spec channelSpec, now time.Time, sequence uint64) model.Sample {
	value, status, detail := readMetric(c.fs, spec)
	channel := model.Channel{
		ID:         device.device.ID + ":" + spec.suffix,
		DeviceID:   device.device.ID,
		SourceID:   SourceID,
		Metric:     spec.metric,
		Unit:       spec.unit,
		PowerScope: spec.scope,
	}
	return model.Sample{
		SchemaVersion: model.SchemaVersion,
		Source:        c.source,
		DeviceID:      device.device.ID,
		Channel:       channel,
		ObservedAt:    now,
		ReceivedAt:    now,
		Sequence:      sequence,
		Epoch:         device.epoch,
		Metric: model.Metric{
			Value:      value,
			Unit:       spec.unit,
			PowerScope: spec.scope,
			Status:     status,
			Nature:     model.NatureMeasured,
			Detail:     detail,
		},
	}
}
