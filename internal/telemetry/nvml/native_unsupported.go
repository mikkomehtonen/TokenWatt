//go:build !linux || (!amd64 && !arm64)

package nvml

import "errors"

// nativeBackend is an explicit unavailable implementation on platforms where
// the runtime binding is not supported. It keeps builds and API startup working.
type nativeBackend struct{}

func newNativeBackend() (*nativeBackend, error) {
	return &nativeBackend{}, errors.New("NVML runtime binding supports only Linux amd64 and arm64")
}

func (*nativeBackend) Initialize() error                       { return errors.New("NVML is unavailable on this platform") }
func (*nativeBackend) Shutdown() error                         { return nil }
func (*nativeBackend) DriverVersion() (string, error)          { return "", ErrUnsupported }
func (*nativeBackend) Discover() ([]Device, error)             { return nil, ErrUnsupported }
func (*nativeBackend) Read(Device, MetricKey) (float64, error) { return 0, ErrUnsupported }
func (*nativeBackend) Energy(Device) (uint64, error)           { return 0, ErrUnsupported }
func (*nativeBackend) LibraryStatus() (bool, string)           { return false, "" }
