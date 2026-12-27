package nvml

import "tokenwatt/internal/model"

type metricDefinition struct {
	key   MetricKey
	id    string
	kind  model.MetricKind
	unit  model.Unit
	scope model.PowerScope
}

var metricDefinitions = []metricDefinition{
	{key: KeyPower, id: "power", kind: model.MetricPower, unit: model.UnitWatts, scope: model.PowerScopeGPUBoard},
	{key: KeyUtilization, id: "utilization", kind: model.MetricUtilization, unit: model.UnitPercent},
	{key: KeyMemoryUtilization, id: "memory_utilization", kind: model.MetricMemoryUtilization, unit: model.UnitPercent},
	{key: KeyMemoryUsed, id: "memory_used", kind: model.MetricMemoryUsed, unit: model.UnitMebibytes},
	{key: KeyMemoryTotal, id: "memory_total", kind: model.MetricMemoryTotal, unit: model.UnitMebibytes},
	{key: KeyTemperature, id: "temperature", kind: model.MetricTemperature, unit: model.UnitCelsius},
	{key: KeyGraphicsClock, id: "graphics_clock", kind: model.MetricClock, unit: model.UnitMegahertz},
	{key: KeyMemoryClock, id: "memory_clock", kind: model.MetricClock, unit: model.UnitMegahertz},
	{key: KeyPCIECurrentGeneration, id: "pcie_link_generation", kind: model.MetricPCIELinkGeneration, unit: model.UnitCount},
	{key: KeyPCIECurrentWidth, id: "pcie_link_width", kind: model.MetricPCIELinkWidth, unit: model.UnitCount},
	{key: KeyFanSpeed, id: "fan_speed", kind: model.MetricFanSpeed, unit: model.UnitPercent},
	{key: KeyConfiguredPowerLimit, id: "configured_power_limit", kind: model.MetricPowerLimit, unit: model.UnitWatts, scope: model.PowerScopeGPUBoard},
	{key: KeyEnforcedPowerLimit, id: "enforced_power_limit", kind: model.MetricPowerLimit, unit: model.UnitWatts, scope: model.PowerScopeGPUBoard},
}

var energyDefinition = metricDefinition{id: "energy_total", kind: model.MetricEnergy, unit: model.UnitWattHours, scope: model.PowerScopeGPUBoard}

func channelFor(deviceID string, definition metricDefinition) model.Channel {
	return model.Channel{
		ID: deviceID + ":" + definition.id, DeviceID: deviceID, SourceID: sourceID,
		Metric: definition.kind, Unit: definition.unit, PowerScope: definition.scope,
	}
}

func allChannels(deviceID string) []model.Channel {
	channels := make([]model.Channel, 0, len(metricDefinitions)+1)
	for _, definition := range metricDefinitions {
		channels = append(channels, channelFor(deviceID, definition))
	}
	channels = append(channels, channelFor(deviceID, energyDefinition))
	return channels
}
