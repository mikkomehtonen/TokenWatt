//go:build linux && (amd64 || arm64)

package nvml

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	nvmlSuccess        = 0
	nvmlNotSupported   = 3
	nvmlNoPermission   = 4
	nvmlGPUIsLost      = 15
	nvmlNoData         = 19
	nvmlGPUNotFound    = 28
	nvmlClockGraphics  = 0
	nvmlClockMemory    = 1
	nvmlTemperatureGPU = 0
)

type pciInfo struct {
	BusIDLegacy    [16]byte
	Domain         uint32
	Bus            uint32
	Device         uint32
	PCIDeviceID    uint32
	PCISubSystemID uint32
	BusID          [32]byte
}

type utilizationInfo struct {
	GPU    uint32
	Memory uint32
}

type memoryInfo struct {
	Total uint64
	Free  uint64
	Used  uint64
}

type nativeBackend struct {
	mu     sync.RWMutex
	handle uintptr
	path   string

	initialized    bool
	initFn         func() uint32
	shutdownFn     func() uint32
	errorStringFn  func(uint32) string
	countFn        func(*uint32) uint32
	handleFn       func(uint32, *uintptr) uint32
	uuidFn         func(uintptr, *byte, uint32) uint32
	nameFn         func(uintptr, *byte, uint32) uint32
	pciFn          func(uintptr, *pciInfo) uint32
	memoryFn       func(uintptr, *memoryInfo) uint32
	driverFn       func(*byte, uint32) uint32
	architectureFn func(uintptr, *uint32) uint32
	utilizationFn  func(uintptr, *utilizationInfo) uint32
	temperatureFn  func(uintptr, uint32, *uint32) uint32
	clockFn        func(uintptr, uint32, *uint32) uint32
	currentGenFn   func(uintptr, *uint32) uint32
	currentWidthFn func(uintptr, *uint32) uint32
	maximumGenFn   func(uintptr, *uint32) uint32
	maximumWidthFn func(uintptr, *uint32) uint32
	fanFn          func(uintptr, *uint32) uint32
	powerUsage     func(uintptr, *uint32) uint32
	powerLimitFn   func(uintptr, *uint32) uint32
	enforcedFn     func(uintptr, *uint32) uint32
	energyFn       func(uintptr, *uint64) uint32
}

func newNativeBackend() (*nativeBackend, error) {
	var loadErrors []error
	for _, path := range []string{"libnvidia-ml.so.1", "libnvidia-ml.so"} {
		handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			loadErrors = append(loadErrors, fmt.Errorf("%s: %w", path, err))
			continue
		}
		backend := &nativeBackend{handle: handle, path: path}
		if err := backend.bindRequired(); err != nil {
			loadErrors = append(loadErrors, fmt.Errorf("%s: %w", path, err))
			_ = purego.Dlclose(handle)
			backend.handle = 0
			continue
		}
		backend.bindOptional()
		return backend, nil
	}
	return &nativeBackend{}, errors.Join(loadErrors...)
}

func (b *nativeBackend) bindRequired() error {
	required := []struct {
		names  []string
		target any
	}{
		{[]string{"nvmlInit_v2", "nvmlInit"}, &b.initFn},
		{[]string{"nvmlShutdown"}, &b.shutdownFn},
		{[]string{"nvmlErrorString"}, &b.errorStringFn},
		{[]string{"nvmlDeviceGetCount_v2", "nvmlDeviceGetCount"}, &b.countFn},
		{[]string{"nvmlDeviceGetHandleByIndex_v2", "nvmlDeviceGetHandleByIndex"}, &b.handleFn},
	}
	for _, item := range required {
		if err := bindFirst(b.handle, item.names, item.target); err != nil {
			return fmt.Errorf("bind NVML symbol: %w", err)
		}
	}
	return nil
}

func (b *nativeBackend) bindOptional() {
	optional := []struct {
		names  []string
		target any
	}{
		{[]string{"nvmlDeviceGetUUID"}, &b.uuidFn},
		{[]string{"nvmlDeviceGetName"}, &b.nameFn},
		{[]string{"nvmlDeviceGetPciInfo_v2", "nvmlDeviceGetPciInfo_v3", "nvmlDeviceGetPciInfo"}, &b.pciFn},
		{[]string{"nvmlDeviceGetMemoryInfo"}, &b.memoryFn},
		{[]string{"nvmlSystemGetDriverVersion"}, &b.driverFn},
		{[]string{"nvmlDeviceGetArchitecture"}, &b.architectureFn},
		{[]string{"nvmlDeviceGetUtilizationRates"}, &b.utilizationFn},
		{[]string{"nvmlDeviceGetTemperature"}, &b.temperatureFn},
		{[]string{"nvmlDeviceGetClockInfo"}, &b.clockFn},
		{[]string{"nvmlDeviceGetCurrPcieLinkGeneration"}, &b.currentGenFn},
		{[]string{"nvmlDeviceGetCurrPcieLinkWidth"}, &b.currentWidthFn},
		{[]string{"nvmlDeviceGetMaxPcieLinkGeneration"}, &b.maximumGenFn},
		{[]string{"nvmlDeviceGetMaxPcieLinkWidth"}, &b.maximumWidthFn},
		{[]string{"nvmlDeviceGetFanSpeed"}, &b.fanFn},
		{[]string{"nvmlDeviceGetPowerUsage"}, &b.powerUsage},
		{[]string{"nvmlDeviceGetPowerManagementLimit"}, &b.powerLimitFn},
		{[]string{"nvmlDeviceGetEnforcedPowerLimit"}, &b.enforcedFn},
		{[]string{"nvmlDeviceGetTotalEnergyConsumption"}, &b.energyFn},
	}
	for _, item := range optional {
		_ = bindFirst(b.handle, item.names, item.target)
	}
}

func bindFirst(handle uintptr, names []string, target any) error {
	var errs []error
	for _, name := range names {
		if err := bindSymbol(handle, name, target); err == nil {
			return nil
		} else {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func bindSymbol(handle uintptr, name string, target any) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("register %s: %v", name, recovered)
		}
	}()
	address, err := purego.Dlsym(handle, name)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	purego.RegisterFunc(target, address)
	return nil
}

// LibraryStatus implements LibraryStatus.
func (b *nativeBackend) LibraryStatus() (bool, string) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.handle != 0, b.path
}

// Initialize implements Backend.
func (b *nativeBackend) Initialize() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.handle == 0 || b.initFn == nil {
		return errors.New("NVML library is not loaded")
	}
	if b.initialized {
		return nil
	}
	if code := b.initFn(); code != nvmlSuccess {
		return b.returnError(code)
	}
	b.initialized = true
	return nil
}

// Shutdown implements Backend.
func (b *nativeBackend) Shutdown() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var err error
	if b.initialized && b.shutdownFn != nil {
		err = b.returnError(b.shutdownFn())
	}
	b.initialized = false
	if b.handle != 0 {
		if closeErr := purego.Dlclose(b.handle); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		b.handle = 0
	}
	return err
}

// DriverVersion implements Backend.
func (b *nativeBackend) DriverVersion() (string, error) {
	if b.driverFn == nil {
		return "", ErrUnsupported
	}
	buffer := make([]byte, 96)
	if code := b.driverFn(&buffer[0], uint32(len(buffer))); code != nvmlSuccess {
		return "", b.returnError(code)
	}
	return cString(buffer), nil
}

func (b *nativeBackend) returnError(code uint32) error {
	if code == nvmlSuccess {
		return nil
	}
	message := fmt.Sprintf("NVML return code %d", code)
	if b.errorStringFn != nil {
		message += ": " + b.errorStringFn(code)
	}
	switch code {
	case nvmlNotSupported:
		return fmt.Errorf("%w: %s", ErrUnsupported, message)
	case nvmlNoPermission:
		return fmt.Errorf("%w: %s", ErrPermission, message)
	case nvmlGPUIsLost, nvmlNoData, nvmlGPUNotFound:
		return fmt.Errorf("%w: %s", ErrDeviceUnavailable, message)
	default:
		return errors.New(message)
	}
}

func cString(buffer []byte) string {
	if index := strings.IndexByte(string(buffer), 0); index >= 0 {
		buffer = buffer[:index]
	}
	return string(buffer)
}
