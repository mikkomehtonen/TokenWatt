package nvml

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"tokenwatt/internal/model"
)

var errCollectorClosed = errors.New("NVML collector is closed")

func (c *Collector) acquire(ctx context.Context) error {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return errCollectorClosed
	}
	select {
	case c.calls <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return errCollectorClosed
	}
	c.mu.Lock()
	closed = c.closed
	c.mu.Unlock()
	if closed {
		c.release()
		return errCollectorClosed
	}
	return nil
}

func (c *Collector) release() { <-c.calls }

func (c *Collector) ensureInitialized() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errCollectorClosed
	}
	if c.initialized {
		c.mu.Unlock()
		return nil
	}
	backend := c.backend
	backendErr := c.backendErr
	c.mu.Unlock()
	if backendErr != nil {
		return backendErr
	}
	if backend == nil {
		return errors.New("NVML backend is unavailable")
	}
	if err := backend.Initialize(); err != nil {
		c.mu.Lock()
		c.initErr = err
		c.mu.Unlock()
		return err
	}
	c.mu.Lock()
	c.initialized = true
	c.initErr = nil
	c.mu.Unlock()
	return nil
}

// Close prevents new calls, waits for the current serialized native call, and
// releases NVML and the dynamic library exactly once. Concurrent callers wait
// for the same cleanup and receive the same result.
func (c *Collector) Close() error {
	c.mu.Lock()
	if c.closed {
		finished := c.closeFinished
		c.mu.Unlock()
		<-finished
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.closeErr
	}
	c.closed = true
	close(c.done)
	backend := c.backend
	c.mu.Unlock()

	// Do not use acquire here: done is already closed. The channel send waits
	// for an in-flight call rather than creating another native-call goroutine.
	c.calls <- struct{}{}
	var err error
	if backend != nil {
		err = backend.Shutdown()
	}
	<-c.calls
	c.mu.Lock()
	c.initialized = false
	c.closeErr = err
	close(c.closeFinished)
	c.mu.Unlock()
	return err
}

func (c *Collector) rememberError(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.appendErrorLocked(err)
}

func (c *Collector) appendErrorLocked(err error) {
	if err == nil {
		return
	}
	c.lastErrors = append(c.lastErrors, err)
	// Discovery can fail repeatedly; retain a bounded diagnostic tail.
	if len(c.lastErrors) > 32 {
		c.lastErrors = append([]error(nil), c.lastErrors[len(c.lastErrors)-32:]...)
	}
}

// DiagnosticDetails returns safe diagnostic metadata and the recent raw errors
// for the read-only doctor command. It does not start another collection pass.
func (c *Collector) DiagnosticDetails() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	available := false
	path := ""
	if status, ok := c.backend.(LibraryStatus); ok {
		available, path = status.LibraryStatus()
	}
	details := map[string]any{
		"library_available": available,
		"library_path":      path,
		"initialized":       c.initialized,
		"driver_version":    c.driverVersion,
		"discovered":        c.discovered,
	}
	if c.backendErr != nil {
		details["library_error"] = c.backendErr.Error()
	}
	if c.initErr != nil {
		details["initialization_error"] = c.initErr.Error()
	}
	errorsCopy := append([]error(nil), c.lastErrors...)
	return details, errorsCopy
}

// Capabilities implements telemetry.CapabilityReporter.
func (c *Collector) Capabilities() []model.Capability {
	c.mu.Lock()
	defer c.mu.Unlock()
	return []model.Capability{
		c.libraryCapabilityLocked(),
		c.initializedCapabilityLocked(),
		{ID: "driver_version", Status: capabilityStringStatus(c.driverVersion), Detail: c.driverVersion},
		c.gpuCapabilityLocked(),
		c.energyCapabilityLocked(),
	}
}

func (c *Collector) libraryCapabilityLocked() model.Capability {
	available := c.backend != nil && c.backendErr == nil
	if status, ok := c.backend.(LibraryStatus); ok {
		available, _ = status.LibraryStatus()
	}
	status := model.CapabilityUnknown
	if available {
		status = model.CapabilityAvailable
	} else if c.backendErr != nil {
		status = model.CapabilityUnavailable
	}
	return model.Capability{ID: "nvml_library", Status: status, Detail: "runtime NVML shared library"}
}

func (c *Collector) initializedCapabilityLocked() model.Capability {
	status := model.CapabilityUnavailable
	if c.initialized {
		status = model.CapabilityAvailable
	} else if c.initErr == nil && c.backendErr == nil && !c.closed {
		status = model.CapabilityUnknown
	}
	return model.Capability{ID: "nvml_initialized", Status: status, Detail: "NVML initialization"}
}

func (c *Collector) gpuCapabilityLocked() model.Capability {
	capability := model.Capability{ID: "gpu_count", Status: model.CapabilityUnknown, Detail: "discovery has not completed"}
	if c.discoveryOK {
		capability.Status = model.CapabilityAvailable
		capability.Detail = strconv.Itoa(len(c.presentStatesLocked())) + " present GPU(s)"
	} else if c.discovered {
		capability.Detail = "last discovery failed; showing cached identities"
	}
	return capability
}

func (c *Collector) energyCapabilityLocked() model.Capability {
	capability := model.Capability{ID: "cumulative_energy", Status: model.CapabilityUnknown, Detail: "cumulative energy support has not been established"}
	energyFailed := false
	energySupported := false
	for _, state := range c.states {
		energySupported = energySupported || state.energySupported
		energyFailed = energyFailed || state.energyFailed
		if !state.missing && state.energyAvailable {
			capability.Status = model.CapabilityAvailable
			capability.Detail = "at least one present GPU has a valid cumulative energy reading"
			return capability
		}
		if state.energySupported {
			capability.Status = model.CapabilityDegraded
			capability.Detail = "energy counter was supported, but the latest reading is unavailable"
		}
	}
	if capability.Status == model.CapabilityUnknown && energyFailed {
		capability.Status = model.CapabilityUnavailable
		capability.Detail = "cumulative energy query failed"
	} else if capability.Status == model.CapabilityUnknown && energySupported {
		capability.Status = model.CapabilityDegraded
		capability.Detail = "energy counter support was observed, but no present GPU has a valid reading"
	}
	return capability
}

func capabilityStringStatus(value string) model.CapabilityStatus {
	if value != "" {
		return model.CapabilityAvailable
	}
	return model.CapabilityUnknown
}

func (c *Collector) String() string {
	return fmt.Sprintf("NVML collector %s", c.source.ID)
}
