package hwmon

import "tokenwatt/internal/model"

// Capabilities reports compatible-device availability and explicitly denies AC
// input power, which this collector neither measures nor estimates.
func (c *Collector) Capabilities() []model.Capability {
	c.mu.Lock()
	defer c.mu.Unlock()
	return []model.Capability{c.corsairCapabilityLocked(), acPowerCapability()}
}

func (c *Collector) corsairCapabilityLocked() model.Capability {
	capability := model.Capability{ID: "corsair-psu"}
	switch {
	case c.closed:
		capability.Status = model.CapabilityUnavailable
		capability.Detail = "collector is closed"
	case !c.attempted:
		capability.Status = model.CapabilityUnknown
		capability.Detail = "discovery has not been attempted"
	case !c.discoveryOK:
		capability.Status = model.CapabilityUnavailable
		capability.Detail = "last discovery failed"
		if len(c.devices) > 0 {
			capability.Status = model.CapabilityDegraded
			capability.Detail = "last discovery failed; cached devices remain available"
		}
	case len(c.devices) == 0:
		capability.Status = model.CapabilityUnavailable
		capability.Detail = "no compatible Corsair PSU hwmon device was found"
	default:
		capability.Status = model.CapabilityAvailable
		capability.Detail = "compatible Corsair PSU hwmon device discovered"
	}
	return capability
}

func acPowerCapability() model.Capability {
	return model.Capability{
		ID:     "psu-ac-input-power",
		Status: model.CapabilityUnavailable,
		Detail: "AC input is exposed as voltage only; AC power is not measured or estimated",
	}
}

// DiagnosticDetails returns non-secret discovery metadata for the doctor command.
func (c *Collector) DiagnosticDetails() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]any{
		"sysfs_root":       c.config.SysfsRoot,
		"discovered":       c.discovered,
		"discovery_ok":     c.discoveryOK,
		"device_count":     len(c.devices),
		"collector_closed": c.closed,
	}, nil
}
