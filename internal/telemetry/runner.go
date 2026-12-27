package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/model"
)

// Collector is the common contract for synthetic and future hardware sources.
// Discover and Poll are separate so additions and removals do not require a
// new measurement or storage architecture.
type Collector interface {
	Source() model.Source
	Interval() time.Duration
	Discover(context.Context) ([]model.Device, error)
	Poll(context.Context) ([]model.Sample, error)
	Close() error
}

// Runner owns collector goroutines and serializes publication to the store and
// broker. A slow collector is isolated by its context and does not block HTTP.
type Runner struct {
	clock  clock.Clock
	store  *Store
	broker *Broker
	logger *slog.Logger

	mu         sync.Mutex
	publishMu  sync.Mutex
	collectors []Collector
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	started    bool
	closed     bool
}

// NewRunner wires a collector runner to live state and fan-out.
func NewRunner(clock clock.Clock, store *Store, broker *Broker, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{clock: clock, store: store, broker: broker, logger: logger}
}

// Start registers collectors and starts one independently cancellable loop per
// collector. Each loop performs an initial collection immediately.
func (r *Runner) Start(ctx context.Context, collectors ...Collector) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return errors.New("telemetry runner is already started")
	}
	if r.closed {
		return errors.New("telemetry runner is closed")
	}
	seen := make(map[string]struct{}, len(collectors))
	for _, collector := range collectors {
		if collector == nil {
			return errors.New("telemetry collector cannot be nil")
		}
		if collector.Interval() <= 0 {
			return fmt.Errorf("collector %q interval must be positive", collector.Source().ID)
		}
		if err := collector.Source().Validate(); err != nil {
			return fmt.Errorf("collector identity: %w", err)
		}
		if _, exists := seen[collector.Source().ID]; exists {
			return fmt.Errorf("duplicate collector source %q", collector.Source().ID)
		}
		seen[collector.Source().ID] = struct{}{}
	}
	runContext, cancel := context.WithCancel(ctx)
	r.cancel = cancel
	r.collectors = append([]Collector(nil), collectors...)
	r.started = true
	for _, collector := range collectors {
		r.store.RegisterSource(collector.Source())
	}
	r.broker.Publish(r.store.Snapshot())
	for _, collector := range collectors {
		r.wg.Add(1)
		go r.run(runContext, collector)
	}
	return nil
}

// Collect performs one synchronous collection pass. It is also useful for
// deterministic tests that advance a manual clock without waiting for a ticker.
func (r *Runner) Collect(ctx context.Context, collector Collector) error {
	if collector == nil {
		return errors.New("telemetry collector cannot be nil")
	}
	if collector.Interval() <= 0 {
		return fmt.Errorf("collector %q interval must be positive", collector.Source().ID)
	}
	r.store.RegisterSource(collector.Source())
	collectionContext, cancel := context.WithTimeout(ctx, collector.Interval())
	defer cancel()

	devices, discoveryErr := collector.Discover(collectionContext)
	samples, pollErr := collector.Poll(collectionContext)
	validDevices := make([]model.Device, 0, len(devices))
	var sampleErrors []error
	for _, device := range devices {
		if device.SourceID != collector.Source().ID {
			sampleErrors = append(sampleErrors, fmt.Errorf("device %q belongs to another source", device.ID))
			continue
		}
		validDevices = append(validDevices, device)
	}
	normalized := make([]model.Sample, 0, len(samples))
	for _, sample := range samples {
		sample = sample.Normalize()
		if sample.Source.ID != collector.Source().ID || sample.Source.Type != collector.Source().Type {
			sampleErrors = append(sampleErrors, fmt.Errorf("sample %q belongs to another source", sample.Channel.ID))
			continue
		}
		if err := sample.Validate(); err != nil {
			sampleErrors = append(sampleErrors, fmt.Errorf("sample %q: %w", sample.Channel.ID, err))
			continue
		}
		normalized = append(normalized, sample)
	}
	result := CollectResult{
		Source:          collector.Source(),
		Devices:         validDevices,
		Samples:         normalized,
		ReceivedAt:      r.clock.Now().UTC(),
		DiscoveryFailed: discoveryErr != nil,
		PollFailed:      pollErr != nil,
		Degraded:        len(sampleErrors) > 0,
	}

	r.publishMu.Lock()
	snapshot := r.store.Publish(result)
	r.broker.Publish(snapshot)
	r.publishMu.Unlock()

	err := errors.Join(discoveryErr, pollErr, errors.Join(sampleErrors...))
	if err != nil {
		r.logger.Warn("telemetry collection degraded",
			"collector", collector.Source().ID,
			"synthetic", collector.Source().Type == model.SourceTypeSynthetic,
			"error", err,
		)
	}
	return err
}

// Close cancels collection, waits for goroutines, and closes all collectors.
func (r *Runner) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	if r.cancel != nil {
		r.cancel()
	}
	collectors := append([]Collector(nil), r.collectors...)
	r.mu.Unlock()

	r.wg.Wait()
	var errs []error
	for _, collector := range collectors {
		if err := collector.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close collector %q: %w", collector.Source().ID, err))
		}
	}
	return errors.Join(errs...)
}

func (r *Runner) run(ctx context.Context, collector Collector) {
	defer r.wg.Done()
	ticker := r.clock.NewTicker(collector.Interval())
	defer ticker.Stop()
	_ = r.Collect(ctx, collector)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C():
			_ = r.Collect(ctx, collector)
		}
	}
}
