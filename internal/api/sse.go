package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"tokenwatt/internal/telemetry"
)

// heartbeatInterval is a transport policy, not a collector sampling setting.
const heartbeatInterval = 15 * time.Second

func (h *Handler) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !allowGet(w, r) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming_unavailable", "streaming is unavailable")
		return
	}
	queue, cancel := h.broker.Subscribe()
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	heartbeat := h.clock.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	// Subscribe always queues the current snapshot first, so this write is the
	// immediate initial snapshot and cannot race with a later live frame.
	initial, open := <-queue
	if !open {
		return
	}
	if !writeEvent(w, flusher, "snapshot", initial) {
		return
	}

	streamEvents(w, flusher, r.Context().Done(), heartbeat.C(), queue)
}

func streamEvents(w http.ResponseWriter, flusher http.Flusher, done <-chan struct{}, heartbeat <-chan time.Time, queue <-chan telemetry.Snapshot) {
	for {
		select {
		case <-done:
			return
		case <-heartbeat:
			if !writeHeartbeat(w, flusher) {
				return
			}
		case snapshot, open := <-queue:
			if !open || !writeEvent(w, flusher, "frame", snapshot) {
				return
			}
		}
	}
}

func writeHeartbeat(w http.ResponseWriter, flusher http.Flusher) bool {
	if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func writeEvent(w http.ResponseWriter, flusher http.Flusher, eventType string, snapshot telemetry.Snapshot) bool {
	payload := eventDTO{
		SchemaVersion:  schemaVersion,
		Type:           eventType,
		Synthetic:      snapshot.Synthetic,
		ResyncRequired: snapshot.ResyncRequired,
		Live:           makeLive(snapshot),
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", snapshot.Revision, eventType, encoded); err != nil {
		return false
	}
	flusher.Flush()
	return true
}
