// Package app wires configuration, collectors, HTTP transport, and lifecycle.
package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"tokenwatt/internal/api"
	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/telemetry"
	"tokenwatt/internal/telemetry/simulate"
)

const shutdownTimeout = 5 * time.Second

// App owns the Milestone 1 dependency graph and its cancellable HTTP server.
type App struct {
	config     config.Config
	clock      clock.Clock
	store      *telemetry.Store
	broker     *telemetry.Broker
	runner     *telemetry.Runner
	server     *http.Server
	collectors []telemetry.Collector

	mu     sync.Mutex
	cancel context.CancelFunc
}

// New validates configuration and constructs an application without starting
// network listeners or collector goroutines.
func New(cfg config.Config, clockImpl clock.Clock) (*App, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	if clockImpl == nil {
		clockImpl = clock.NewReal()
	}
	store := telemetry.NewStore(telemetry.DefaultHistoryCapacity, telemetry.DefaultHistoryRetention)
	broker := telemetry.NewBroker(store.Snapshot(), 8)
	runner := telemetry.NewRunner(clockImpl, store, broker, nil)
	application := &App{
		config: cfg,
		clock:  clockImpl,
		store:  store,
		broker: broker,
		runner: runner,
	}
	if cfg.Collectors.Synthetic.Enabled {
		application.collectors = append(application.collectors, simulate.New(cfg.Collectors.Synthetic, clockImpl))
	}
	handler := api.New(store, broker, clockImpl)
	application.server = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	return application, nil
}

// Serve runs the HTTP server until ctx is canceled or the server fails. The
// listener is supplied by the caller so tests can use an ephemeral loopback
// listener without changing production configuration validation.
func (a *App) Serve(ctx context.Context, listener net.Listener) error {
	if listener == nil {
		return errors.New("app: listener is required")
	}
	runContext, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	if a.cancel != nil {
		a.mu.Unlock()
		cancel()
		_ = listener.Close()
		return errors.New("app: Serve may only be called once")
	}
	a.cancel = cancel
	a.mu.Unlock()
	a.server.BaseContext = func(net.Listener) context.Context { return runContext }

	if err := a.runner.Start(runContext, a.collectors...); err != nil {
		cancel()
		_ = listener.Close()
		return fmt.Errorf("start telemetry: %w", err)
	}
	serveErrors := make(chan error, 1)
	go func() {
		serveErrors <- a.server.Serve(listener)
	}()

	select {
	case <-runContext.Done():
		cancel()
		shutdownContext, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
		shutdownErr := a.server.Shutdown(shutdownContext)
		shutdownCancel()
		serveErr := <-serveErrors
		collectorErr := a.runner.Close()
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		return errors.Join(shutdownErr, serveErr, collectorErr)
	case serveErr := <-serveErrors:
		cancel()
		collectorErr := a.runner.Close()
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		return errors.Join(serveErr, collectorErr)
	}
}

// Close requests cancellation. Serve performs the actual graceful HTTP and
// collector shutdown and reports any resulting errors.
func (a *App) Close() error {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// Handler returns the constructed API handler for embedding and focused tests.
func (a *App) Handler() http.Handler { return a.server.Handler }
