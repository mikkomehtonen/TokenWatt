package app

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"testing"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
)

func TestApplicationShutdownAndContextCancellation(t *testing.T) {
	cfg := config.Default()
	cfg.Listen = "127.0.0.1:8080"
	cfg.Collectors.Synthetic.Enabled = true
	cfg.Collectors.Synthetic.GPUCount = 1
	cfg.Collectors.Synthetic.Interval = config.Duration{Duration: time.Hour}
	application, err := New(cfg, clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveResult := make(chan error, 1)
	go func() { serveResult <- application.Serve(ctx, listener) }()
	response, err := http.Get("http://" + listener.Addr().String() + "/api/v1/health")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	var health struct {
		Synthetic bool `json:"synthetic"`
	}
	if err := json.NewDecoder(response.Body).Decode(&health); err != nil {
		response.Body.Close()
		cancel()
		t.Fatal(err)
	}
	response.Body.Close()
	if !health.Synthetic {
		t.Fatal("application health did not label synthetic telemetry")
	}
	// Keep an SSE connection active while cancellation shuts the server down.
	events, err := http.Get("http://" + listener.Addr().String() + "/api/v1/events")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	events.Body.Close()
	select {
	case err := <-serveResult:
		if err != nil {
			t.Fatalf("Serve() shutdown error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("application did not shut down after context cancellation")
	}
}
