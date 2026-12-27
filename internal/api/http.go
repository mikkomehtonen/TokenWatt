// Package api exposes the versioned Milestone 1 HTTP and SSE API.
package api

import (
	"encoding/json"
	"net/http"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/model"
	"tokenwatt/internal/telemetry"
)

// Handler routes the minimal versioned API.
type Handler struct {
	store  *telemetry.Store
	broker *telemetry.Broker
	clock  clock.Clock
	mux    *http.ServeMux
}

// New constructs an HTTP handler with no external web framework.
func New(store *telemetry.Store, broker *telemetry.Broker, clockImpl clock.Clock) *Handler {
	if clockImpl == nil {
		clockImpl = clock.NewReal()
	}
	handler := &Handler{store: store, broker: broker, clock: clockImpl, mux: http.NewServeMux()}
	handler.mux.HandleFunc("/api/v1/health", handler.handleHealth)
	handler.mux.HandleFunc("/api/v1/hardware", handler.handleHardware)
	handler.mux.HandleFunc("/api/v1/live", handler.handleLive)
	handler.mux.HandleFunc("/api/v1/events", handler.handleEvents)
	handler.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
	})
	return handler
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !allowGet(w, r) {
		return
	}
	snapshot := h.store.Snapshot()
	status := "ok"
	for _, source := range snapshot.Sources {
		switch source.Status {
		case model.SourceUnavailable, model.SourceDegraded:
			status = "degraded"
		case model.SourcePending:
			if status == "ok" {
				status = "pending"
			}
		}
	}
	response := healthDTO{
		SchemaVersion: schemaVersion,
		Status:        status,
		Synthetic:     snapshot.Synthetic,
		Sources:       make([]sourceStateDTO, 0, len(snapshot.Sources)),
	}
	for _, source := range snapshot.Sources {
		response.Sources = append(response.Sources, makeSourceState(source))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) handleHardware(w http.ResponseWriter, r *http.Request) {
	if !allowGet(w, r) {
		return
	}
	snapshot := h.store.Snapshot()
	writeJSON(w, http.StatusOK, hardwareDTO{
		SchemaVersion: schemaVersion,
		Synthetic:     snapshot.Synthetic,
		Devices:       makeDevices(snapshot.Devices),
	})
}

func (h *Handler) handleLive(w http.ResponseWriter, r *http.Request) {
	if !allowGet(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, makeLive(h.store.Snapshot()))
}

func makeDevices(devices []model.Device) []deviceDTO {
	result := make([]deviceDTO, 0, len(devices))
	for _, device := range devices {
		result = append(result, makeDevice(device))
	}
	return result
}

func allowGet(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet {
		return true
	}
	w.Header().Set("Allow", http.MethodGet)
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	return false
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorDTO{
		SchemaVersion: schemaVersion,
		Error:         errorDetail{Code: code, Message: message},
	})
}
