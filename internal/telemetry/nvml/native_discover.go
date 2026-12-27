//go:build linux && (amd64 || arm64)

package nvml

import (
	"errors"
	"fmt"
)

// Discover implements Backend.
func (b *nativeBackend) Discover() ([]Device, error) {
	var count uint32
	if code := b.countFn(&count); code != nvmlSuccess {
		return nil, b.returnError(code)
	}
	devices := make([]Device, 0, count)
	var errs []error
	for index := uint32(0); index < count; index++ {
		var handle uintptr
		if code := b.handleFn(index, &handle); code != nvmlSuccess {
			errs = append(errs, fmt.Errorf("GPU index %d: %w", index, b.returnError(code)))
			continue
		}
		device := Device{Handle: handle, Index: index}
		b.populateIdentity(&device)
		devices = append(devices, device)
	}
	return devices, errors.Join(errs...)
}

func (b *nativeBackend) populateIdentity(device *Device) {
	b.populateString(device, b.uuidFn, &device.UUID)
	b.populateString(device, b.nameFn, &device.Name)
	b.populatePCI(device)
	b.populateMemory(device)
	b.populateOptionalIdentity(device)
}

func (b *nativeBackend) populateString(device *Device, query func(uintptr, *byte, uint32) uint32, destination *string) {
	if query == nil {
		return
	}
	buffer := make([]byte, 96)
	if code := query(device.Handle, &buffer[0], uint32(len(buffer))); code != nvmlSuccess {
		device.Errors = append(device.Errors, b.returnError(code))
		return
	}
	*destination = cString(buffer)
}

func (b *nativeBackend) populatePCI(device *Device) {
	if b.pciFn == nil {
		return
	}
	var info pciInfo
	if code := b.pciFn(device.Handle, &info); code != nvmlSuccess {
		device.Errors = append(device.Errors, b.returnError(code))
		return
	}
	device.PCI = pciAddress(info)
}

func (b *nativeBackend) populateMemory(device *Device) {
	if b.memoryFn == nil {
		return
	}
	var info memoryInfo
	if code := b.memoryFn(device.Handle, &info); code != nvmlSuccess {
		device.Errors = append(device.Errors, b.returnError(code))
		return
	}
	device.TotalVRAM = uint64Pointer(info.Total)
}

func (b *nativeBackend) populateOptionalIdentity(device *Device) {
	if b.architectureFn != nil {
		var architecture uint32
		if code := b.architectureFn(device.Handle, &architecture); code == nvmlSuccess {
			device.Architecture = architectureName(architecture)
		}
	}
	device.CurrentPCIELinkGeneration = b.optionalUint(device.Handle, b.currentGenFn)
	device.CurrentPCIELinkWidth = b.optionalUint(device.Handle, b.currentWidthFn)
	device.MaximumPCIELinkGeneration = b.optionalUint(device.Handle, b.maximumGenFn)
	device.MaximumPCIELinkWidth = b.optionalUint(device.Handle, b.maximumWidthFn)
	if b.powerLimitFn != nil {
		var limit uint32
		if code := b.powerLimitFn(device.Handle, &limit); code == nvmlSuccess {
			value := float64(limit) / 1000
			device.ConfiguredPowerLimitWatts = &value
		}
	}
}

func (b *nativeBackend) optionalUint(handle uintptr, query func(uintptr, *uint32) uint32) *uint32 {
	if query == nil {
		return nil
	}
	var value uint32
	if code := query(handle, &value); code != nvmlSuccess {
		return nil
	}
	return &value
}

func pciAddress(info pciInfo) string {
	if address := cString(info.BusID[:]); address != "" {
		return address
	}
	return fmt.Sprintf("%04x:%02x:%02x.0", info.Domain, info.Bus, info.Device)
}

func architectureName(value uint32) string {
	names := map[uint32]string{
		2: "Kepler", 3: "Maxwell", 4: "Pascal", 5: "Volta", 6: "Turing",
		7: "Ampere", 8: "Ada Lovelace", 9: "Hopper", 10: "Blackwell",
		11: "DLA", 12: "DLA2", 13: "Rubin", 15: "NPU3",
	}
	if name := names[value]; name != "" {
		return name
	}
	return fmt.Sprintf("unknown (%d)", value)
}
