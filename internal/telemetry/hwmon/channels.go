package hwmon

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"tokenwatt/internal/model"
)

type channelSpec struct {
	suffix string
	path   string
	metric model.MetricKind
	unit   model.Unit
	scope  model.PowerScope
	scale  float64
}

func readChannelSpecs(fs FS, devicePath string) ([]channelSpec, error) {
	entries, err := fs.ReadDir(devicePath)
	if err != nil {
		return nil, fmt.Errorf("read hwmon device directory %q: %w", devicePath, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	specs := make([]channelSpec, 0, len(entries))
	for _, entry := range entries {
		spec, ok := channelDefinition(entry.Name())
		if !ok {
			continue
		}
		spec.path = filepath.Join(devicePath, entry.Name())
		specs = append(specs, spec)
	}
	return specs, nil
}

func modelChannels(deviceID string, specs []channelSpec) []model.Channel {
	channels := make([]model.Channel, 0, len(specs))
	for _, spec := range specs {
		channels = append(channels, model.Channel{
			ID:         deviceID + ":" + spec.suffix,
			DeviceID:   deviceID,
			SourceID:   SourceID,
			Metric:     spec.metric,
			Unit:       spec.unit,
			PowerScope: spec.scope,
		})
	}
	return channels
}

func channelDefinition(name string) (channelSpec, bool) {
	base, ok := strings.CutSuffix(name, "_input")
	if !ok {
		return channelSpec{}, false
	}
	if spec, ok := powerChannel(base); ok {
		return spec, true
	}
	if spec, ok := voltageChannel(base); ok {
		return spec, true
	}
	if spec, ok := currentChannel(base); ok {
		return spec, true
	}
	if spec, ok := temperatureChannel(base); ok {
		return spec, true
	}
	if spec, ok := fanChannel(base); ok {
		return spec, true
	}
	return channelSpec{}, false
}

func powerChannel(base string) (channelSpec, bool) {
	number, ok := channelNumber(base, "power")
	if !ok || number < 1 || number > 4 {
		return channelSpec{}, false
	}
	spec := channelSpec{metric: model.MetricPower, unit: model.UnitWatts, scale: 1e6}
	if number == 1 {
		spec.suffix = "power_dc_output"
		spec.scope = model.PowerScopePSUDCOutput
		return spec, true
	}
	spec.suffix = fmt.Sprintf("power_rail_%d", number)
	spec.scope = model.PowerScopePSURailOutput
	return spec, true
}

func voltageChannel(base string) (channelSpec, bool) {
	number, ok := channelNumber(base, "in")
	if !ok || number < 0 || number > 3 {
		return channelSpec{}, false
	}
	spec := channelSpec{metric: model.MetricOutputVoltage, unit: model.UnitVolts, scale: 1e3}
	if number == 0 {
		spec.metric = model.MetricInputVoltage
		spec.suffix = "input_voltage"
		return spec, true
	}
	spec.suffix = fmt.Sprintf("output_voltage_%d", number)
	return spec, true
}

func currentChannel(base string) (channelSpec, bool) {
	number, ok := channelNumber(base, "curr")
	if !ok || number < 1 || number > 4 {
		return channelSpec{}, false
	}
	return channelSpec{
		suffix: fmt.Sprintf("current_%d", number),
		metric: model.MetricCurrent,
		unit:   model.UnitAmperes,
		scale:  1e3,
	}, true
}

func temperatureChannel(base string) (channelSpec, bool) {
	number, ok := channelNumber(base, "temp")
	if !ok || number < 1 || number > 2 {
		return channelSpec{}, false
	}
	return channelSpec{
		suffix: fmt.Sprintf("temperature_%d", number),
		metric: model.MetricTemperature,
		unit:   model.UnitCelsius,
		scale:  1e3,
	}, true
}

func fanChannel(base string) (channelSpec, bool) {
	number, ok := channelNumber(base, "fan")
	if !ok || number != 1 {
		return channelSpec{}, false
	}
	return channelSpec{
		suffix: "fan_speed",
		metric: model.MetricFanSpeed,
		unit:   model.UnitRPM,
		scale:  1,
	}, true
}

func channelNumber(base, prefix string) (int, bool) {
	if !strings.HasPrefix(base, prefix) {
		return 0, false
	}
	text := strings.TrimPrefix(base, prefix)
	if text == "" {
		return 0, false
	}
	for _, digit := range text {
		if digit < '0' || digit > '9' {
			return 0, false
		}
	}
	number, err := strconv.Atoi(text)
	if err != nil || strconv.Itoa(number) != text {
		return 0, false
	}
	return number, true
}
