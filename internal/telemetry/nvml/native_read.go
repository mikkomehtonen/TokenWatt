//go:build linux && (amd64 || arm64)

package nvml

import "fmt"

// Read implements Backend. Values are normalized here at the NVIDIA boundary;
// the collector only attaches normalized model metadata.
func (b *nativeBackend) Read(device Device, key MetricKey) (float64, error) {
	switch key {
	case KeyPower:
		return b.readMilliwatts(device.Handle, b.powerUsageFn())
	case KeyUtilization, KeyMemoryUtilization:
		return b.readUtilization(device.Handle, key)
	case KeyMemoryUsed, KeyMemoryTotal:
		return b.readMemory(device.Handle, key)
	case KeyTemperature:
		return b.readTemperature(device.Handle)
	case KeyGraphicsClock, KeyMemoryClock:
		return b.readClock(device.Handle, key)
	case KeyPCIECurrentGeneration:
		return b.readOptionalUint(device.Handle, b.currentGenFn)
	case KeyPCIECurrentWidth:
		return b.readOptionalUint(device.Handle, b.currentWidthFn)
	case KeyFanSpeed:
		return b.readOptionalUint(device.Handle, b.fanFn)
	case KeyConfiguredPowerLimit:
		return b.readMilliwatts(device.Handle, b.powerLimitFn)
	case KeyEnforcedPowerLimit:
		return b.readMilliwatts(device.Handle, b.enforcedFn)
	default:
		return 0, fmt.Errorf("unknown NVML metric %q", key)
	}
}

// powerUsageFn is a variable rather than a field so the power query can use
// the same binding helper as the other optional uint32 queries.
func (b *nativeBackend) powerUsageFn() func(uintptr, *uint32) uint32 {
	return b.powerUsage
}

func (b *nativeBackend) readMilliwatts(handle uintptr, query func(uintptr, *uint32) uint32) (float64, error) {
	if query == nil {
		return 0, ErrUnsupported
	}
	var value uint32
	if code := query(handle, &value); code != nvmlSuccess {
		return 0, b.returnError(code)
	}
	return float64(value) / 1000, nil
}

func (b *nativeBackend) readOptionalUint(handle uintptr, query func(uintptr, *uint32) uint32) (float64, error) {
	if query == nil {
		return 0, ErrUnsupported
	}
	var value uint32
	if code := query(handle, &value); code != nvmlSuccess {
		return 0, b.returnError(code)
	}
	return float64(value), nil
}

func (b *nativeBackend) readUtilization(handle uintptr, key MetricKey) (float64, error) {
	if b.utilizationFn == nil {
		return 0, ErrUnsupported
	}
	var value utilizationInfo
	if code := b.utilizationFn(handle, &value); code != nvmlSuccess {
		return 0, b.returnError(code)
	}
	if key == KeyMemoryUtilization {
		return float64(value.Memory), nil
	}
	return float64(value.GPU), nil
}

func (b *nativeBackend) readMemory(handle uintptr, key MetricKey) (float64, error) {
	if b.memoryFn == nil {
		return 0, ErrUnsupported
	}
	var value memoryInfo
	if code := b.memoryFn(handle, &value); code != nvmlSuccess {
		return 0, b.returnError(code)
	}
	bytes := value.Used
	if key == KeyMemoryTotal {
		bytes = value.Total
	}
	return float64(bytes) / (1024 * 1024), nil
}

func (b *nativeBackend) readTemperature(handle uintptr) (float64, error) {
	if b.temperatureFn == nil {
		return 0, ErrUnsupported
	}
	var value uint32
	if code := b.temperatureFn(handle, nvmlTemperatureGPU, &value); code != nvmlSuccess {
		return 0, b.returnError(code)
	}
	return float64(value), nil
}

func (b *nativeBackend) readClock(handle uintptr, key MetricKey) (float64, error) {
	if b.clockFn == nil {
		return 0, ErrUnsupported
	}
	clockType := uint32(nvmlClockGraphics)
	if key == KeyMemoryClock {
		clockType = nvmlClockMemory
	}
	var value uint32
	if code := b.clockFn(handle, clockType, &value); code != nvmlSuccess {
		return 0, b.returnError(code)
	}
	return float64(value), nil
}

// Energy implements Backend. NVML reports millijoules since driver reload;
// the collector converts that counter to Wh and tracks its epoch.
func (b *nativeBackend) Energy(device Device) (uint64, error) {
	if b.energyFn == nil {
		return 0, ErrUnsupported
	}
	var energy uint64
	if code := b.energyFn(device.Handle, &energy); code != nvmlSuccess {
		return 0, b.returnError(code)
	}
	return energy, nil
}
