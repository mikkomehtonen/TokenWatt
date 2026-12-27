package nvml

import (
	"fmt"
	"sort"

	"tokenwatt/internal/model"
)

func (c *Collector) applyDiscoveryLocked(devices []Device, complete bool) []model.Device {
	seen := make(map[string]struct{}, len(devices))
	present := make([]model.Device, 0, len(devices))
	for _, backendDevice := range devices {
		present = append(present, c.applyDeviceDiscoveryLocked(backendDevice, seen))
	}
	if complete {
		c.markMissingDevicesLocked(seen)
	}
	sort.Slice(present, func(i, j int) bool { return present[i].ID < present[j].ID })
	return present
}

func (c *Collector) applyDeviceDiscoveryLocked(backendDevice Device, seen map[string]struct{}) model.Device {
	baseID, quality, reason := identityFor(backendDevice)
	id := c.resolveDegradedAlias(baseID)
	_, duplicate := seen[id]
	if duplicate {
		id = c.resolveDegradedAlias(degradedDuplicateID(backendDevice, len(seen)))
		quality = model.IdentityDegraded
		reason = "duplicate stable identity; using a degraded discovery-specific identity"
	}
	seen[id] = struct{}{}
	previousID := id
	id, replacementReason := c.replacementIdentity(id, quality, backendDevice, seen)
	if replacementReason != "" {
		reason = replacementReason
		if duplicate {
			c.degradedAliases[previousID] = id
		} else {
			c.degradedAliases[baseID] = id
			c.degradedAliases[previousID] = id
		}
	}
	state, exists := c.states[id]
	if !exists {
		state = &deviceState{epoch: 1}
		c.states[id] = state
	} else if state.missing {
		c.resetReappearedDevice(state)
	}
	state.missing = false
	state.backendDevice = backendDevice
	state.modelDevice = c.modelDevice(backendDevice, id, quality, reason)
	for _, err := range backendDevice.Errors {
		c.appendErrorLocked(err)
	}
	return cloneDevice(state.modelDevice)
}

func (c *Collector) resetReappearedDevice(state *deviceState) {
	state.epoch++
	state.counterEpoch = ""
	state.lastEnergy = nil
	state.energySupported = false
	state.energyAvailable = false
	state.energyFailed = false
}

func (c *Collector) markMissingDevicesLocked(seen map[string]struct{}) {
	for id, state := range c.states {
		if _, ok := seen[id]; !ok {
			state.missing = true
			state.energyAvailable = false
		}
	}
}

func (c *Collector) resolveDegradedAlias(id string) string {
	if alias := c.degradedAliases[id]; alias != "" {
		return alias
	}
	return id
}

func (c *Collector) replacementIdentity(id string, quality model.IdentityQuality, device Device, seen map[string]struct{}) (string, string) {
	previous, exists := c.states[id]
	if !exists || quality != model.IdentityDegraded || previous.modelDevice.IdentityQuality != model.IdentityDegraded ||
		device.Handle == 0 || previous.backendDevice.Handle == 0 || previous.backendDevice.Handle == device.Handle {
		return id, ""
	}
	// An index/handle fallback cannot prove that a replacement is the same GPU.
	// Keep the old identity missing and allocate a new one.
	c.degradedRevision++
	previousID := id
	id = fmt.Sprintf("%s:replacement:%d", id, c.degradedRevision)
	delete(seen, previousID)
	seen[id] = struct{}{}
	previous.missing = true
	previous.energyAvailable = false
	return id, "degraded identity handle changed; treating the device as a replacement"
}

func identityFor(device Device) (string, model.IdentityQuality, string) {
	if device.UUID != "" {
		return "nvml:" + device.UUID, model.IdentityStable, ""
	}
	if device.PCI != "" {
		return "nvml:pci:" + device.PCI, model.IdentityDegraded, "UUID unavailable; PCI address fallback is degraded"
	}
	return fmt.Sprintf("nvml:index:%d", device.Index), model.IdentityDegraded, "UUID and PCI address unavailable; index fallback is informational only"
}

func degradedDuplicateID(device Device, discriminator int) string {
	id := fmt.Sprintf("nvml:degraded:index:%d", device.Index)
	if device.PCI != "" {
		id += ":pci:" + device.PCI
	}
	return fmt.Sprintf("%s:duplicate:%d", id, discriminator)
}

func (c *Collector) modelDevice(device Device, id string, quality model.IdentityQuality, reason string) model.Device {
	name := device.Name
	if name == "" {
		name = "NVIDIA GPU"
	}
	result := model.Device{
		ID: id, SourceID: sourceID, Kind: "gpu", Name: name, PCIAddress: device.PCI,
		Presence: model.PresencePresent, IdentityQuality: quality, IdentityReason: reason,
		Metadata: make(map[string]any), Channels: allChannels(id),
	}
	if c.driverVersion != "" {
		result.Metadata["driver_version"] = c.driverVersion
	}
	if device.UUID != "" {
		result.Metadata["uuid"] = device.UUID
	}
	result.Metadata["index"] = device.Index
	if device.TotalVRAM != nil {
		result.Metadata["total_vram_bytes"] = *device.TotalVRAM
	}
	if device.Architecture != "" {
		result.Metadata["architecture"] = device.Architecture
	}
	if device.CurrentPCIELinkGeneration != nil {
		result.Metadata["current_pcie_link_generation"] = *device.CurrentPCIELinkGeneration
	}
	if device.CurrentPCIELinkWidth != nil {
		result.Metadata["current_pcie_link_width"] = *device.CurrentPCIELinkWidth
	}
	if device.MaximumPCIELinkGeneration != nil {
		result.Metadata["maximum_pcie_link_generation"] = *device.MaximumPCIELinkGeneration
	}
	if device.MaximumPCIELinkWidth != nil {
		result.Metadata["maximum_pcie_link_width"] = *device.MaximumPCIELinkWidth
	}
	if device.ConfiguredPowerLimitWatts != nil {
		result.Metadata["configured_power_limit_watts"] = *device.ConfiguredPowerLimitWatts
	}
	return result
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
