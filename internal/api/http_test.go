package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tokenwatt/internal/clock"
	"tokenwatt/internal/config"
	"tokenwatt/internal/model"
	"tokenwatt/internal/telemetry"
	"tokenwatt/internal/telemetry/simulate"
)

func TestRESTResponsesAreVersionedAndSynthetic(t *testing.T) {
	handler, _, _, _ := newTestHandler(t, nil)
	for _, path := range []string{"/api/v1/health", "/api/v1/hardware", "/api/v1/live"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body=%s", path, recorder.Code, recorder.Body.String())
		}
		var envelope struct {
			SchemaVersion int  `json:"schema_version"`
			Synthetic     bool `json:"synthetic"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("GET %s returned invalid JSON: %v", path, err)
		}
		if envelope.SchemaVersion != 1 || !envelope.Synthetic {
			t.Fatalf("GET %s envelope = %+v", path, envelope)
		}
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/hardware", nil))
	var hardware hardwareDTO
	if err := json.Unmarshal(recorder.Body.Bytes(), &hardware); err != nil {
		t.Fatal(err)
	}
	if len(hardware.Devices) != 2 || len(hardware.Devices[0].Channels) != 4 {
		t.Fatalf("hardware devices = %+v", hardware.Devices)
	}
}

func TestLiveUnavailableValueIsNullNotZero(t *testing.T) {
	script := []config.ScriptEvent{{At: 0, Action: "metric_status", Metric: "power", Status: "missing"}}
	handler, _, _, _ := newTestHandler(t, script)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/live", nil))
	var live liveDTO
	if err := json.Unmarshal(recorder.Body.Bytes(), &live); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sample := range live.Samples {
		if sample.Channel.Metric == string(model.MetricPower) {
			found = true
			if sample.Metric.Value != nil || sample.Metric.Status != string(model.MetricMissing) {
				t.Fatalf("missing power projection = %+v", sample.Metric)
			}
		}
	}
	if !found || !strings.Contains(recorder.Body.String(), `"value":null`) {
		t.Fatalf("missing value was not represented as null: %s", recorder.Body.String())
	}
}

func TestAPIErrorsAreSafeAndMethodsAreChecked(t *testing.T) {
	handler, _, _, _ := newTestHandler(t, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/live", nil))
	if recorder.Code != http.StatusMethodNotAllowed || !strings.Contains(recorder.Body.String(), `"code":"method_not_allowed"`) {
		t.Fatalf("method response = %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/not-found", nil))
	if recorder.Code != http.StatusNotFound || strings.Contains(recorder.Body.String(), "internal") {
		t.Fatalf("not-found response = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestHealthReturns200WhileReportingSourceDegradation(t *testing.T) {
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	store := telemetry.NewStore(128, time.Hour)
	broker := telemetry.NewBroker(store.Snapshot(), 8)
	source := model.Source{ID: "synthetic", Type: model.SourceTypeSynthetic}
	store.Publish(telemetry.CollectResult{Source: source, PollFailed: true, ReceivedAt: manual.Now()})
	handler := New(store, broker, manual)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /health status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"status":"degraded"`) || !strings.Contains(recorder.Body.String(), `"status":"unavailable"`) {
		t.Fatalf("GET /health body = %s", recorder.Body.String())
	}
}

func TestSSEInitialSnapshotFramesHeartbeatAndDisconnect(t *testing.T) {
	handler, manual, runner, collector := newTestHandler(t, nil)
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := response.Body.Close(); err != nil {
			t.Errorf("close SSE response body: %v", err)
		}
	})
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE response = %d %s", response.StatusCode, response.Header.Get("Content-Type"))
	}
	reader := bufio.NewReader(response.Body)
	event, data := readEventAsync(t, reader)
	if event != "snapshot" || !strings.Contains(data, `"synthetic":true`) {
		t.Fatalf("initial SSE event = %s %s", event, data)
	}
	manual.Advance(time.Second)
	if err := runner.Collect(context.Background(), collector); err != nil {
		t.Fatal(err)
	}
	event, data = readEventAsync(t, reader)
	if event != "frame" || !strings.Contains(data, `"sequence":2`) {
		t.Fatalf("subsequent SSE event = %s %s", event, data)
	}
	assertSSEHeartbeat(t, manual, reader)
	cancel()
}

func assertSSEHeartbeat(t *testing.T, manual *clock.Manual, reader *bufio.Reader) {
	t.Helper()
	manual.Advance(heartbeatInterval)
	if line := readLineAsync(t, reader); line != ": heartbeat" {
		t.Fatalf("SSE heartbeat line = %q", line)
	}
	if line := readLineAsync(t, reader); line != "" {
		t.Fatalf("SSE heartbeat terminator = %q, want empty line", line)
	}
}

func TestRealHardwareMetadataAndCounterFieldsAreProjected(t *testing.T) {
	assertRealHardwareLive(t, realHardwareLive(t))
}

func realHardwareLive(t *testing.T) liveDTO {
	t.Helper()
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	store := telemetry.NewStore(128, time.Hour)
	broker := telemetry.NewBroker(store.Snapshot(), 8)
	source := model.Source{ID: "nvml", Type: model.SourceTypeNVML, Name: "NVIDIA NVML"}
	device := model.Device{
		ID: "nvml:GPU-a", SourceID: source.ID, Kind: "gpu", Name: "Test GPU",
		Presence: model.PresencePresent, IdentityQuality: model.IdentityStable,
		Metadata: map[string]any{"uuid": "GPU-a", "architecture": "Ada Lovelace"},
	}
	device.Channels = []model.Channel{
		{ID: device.ID + ":power_limit", DeviceID: device.ID, SourceID: source.ID, Metric: model.MetricPowerLimit, Unit: model.UnitWatts, PowerScope: model.PowerScopeGPUBoard},
		{ID: device.ID + ":energy_total", DeviceID: device.ID, SourceID: source.ID, Metric: model.MetricEnergy, Unit: model.UnitWattHours, PowerScope: model.PowerScopeGPUBoard},
	}
	limit := 320.5
	energy := 2.5
	now := manual.Now().UTC()
	samples := []model.Sample{
		{SchemaVersion: model.SchemaVersion, Source: source, DeviceID: device.ID, Channel: device.Channels[0], ObservedAt: now, ReceivedAt: now, Sequence: 1, Epoch: 1, Metric: model.Metric{Value: &limit, Unit: model.UnitWatts, PowerScope: model.PowerScopeGPUBoard, Status: model.MetricValid, Nature: model.NatureMeasured}},
		{SchemaVersion: model.SchemaVersion, Source: source, DeviceID: device.ID, Channel: device.Channels[1], ObservedAt: now, ReceivedAt: now, Sequence: 1, Epoch: 1, Metric: model.Metric{Value: &energy, Unit: model.UnitWattHours, PowerScope: model.PowerScopeGPUBoard, Status: model.MetricValid, Nature: model.NatureMeasured, CounterEpoch: "counter-1"}},
	}
	store.Publish(telemetry.CollectResult{Source: source, Devices: []model.Device{device}, Samples: samples, ReceivedAt: now})
	handler := New(store, broker, manual)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/live", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /live status = %d", recorder.Code)
	}
	var live liveDTO
	if err := json.Unmarshal(recorder.Body.Bytes(), &live); err != nil {
		t.Fatal(err)
	}
	return live
}

func assertRealHardwareLive(t *testing.T, live liveDTO) {
	t.Helper()
	if live.Synthetic || len(live.Devices) != 1 || live.Devices[0].IdentityQuality != "stable" || live.Devices[0].Metadata["uuid"] != "GPU-a" {
		t.Fatalf("real hardware projection = %+v", live)
	}
	limit := findLiveSample(live.Samples, model.MetricPowerLimit)
	energy := findLiveSample(live.Samples, model.MetricEnergy)
	if limit.Channel.ID == "" || energy.Channel.ID == "" {
		t.Fatalf("hardware samples were not projected: %+v", live.Samples)
	}
	if limit.Metric.PowerScope != "gpu_board" || !dtoValueEqual(limit.Metric.Value, 320.5) {
		t.Fatalf("power-limit projection = %+v", limit.Metric)
	}
	if energy.Metric.CounterEpoch != "counter-1" || !dtoValueEqual(energy.Metric.Value, 2.5) {
		t.Fatalf("energy projection = %+v", energy.Metric)
	}
}

func findLiveSample(samples []sampleDTO, kind model.MetricKind) sampleDTO {
	for _, sample := range samples {
		if sample.Channel.Metric == string(kind) {
			return sample
		}
	}
	return sampleDTO{}
}

func dtoValueEqual(got *float64, want float64) bool {
	return got != nil && *got == want
}

func newTestHandler(t *testing.T, script []config.ScriptEvent) (*Handler, *clock.Manual, *telemetry.Runner, *simulate.Collector) {
	t.Helper()
	manual := clock.NewManual(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	cfg := config.Default().Collectors.Synthetic
	cfg.Enabled = true
	cfg.GPUCount = 2
	cfg.Script = script
	collector := simulate.New(cfg, manual)
	store := telemetry.NewStore(128, time.Hour)
	broker := telemetry.NewBroker(store.Snapshot(), 8)
	runner := telemetry.NewRunner(manual, store, broker, nil)
	if err := runner.Collect(context.Background(), collector); err != nil {
		t.Fatal(err)
	}
	return New(store, broker, manual), manual, runner, collector
}

func readLineAsync(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	type result struct {
		line string
		err  error
	}
	resultChannel := make(chan result, 1)
	go func() {
		line, err := reader.ReadString('\n')
		resultChannel <- result{line: strings.TrimSuffix(line, "\n"), err: err}
	}()
	select {
	case result := <-resultChannel:
		if result.err != nil {
			t.Fatal(result.err)
		}
		return result.line
	case <-time.After(2 * time.Second):
		t.Fatal("timed out reading SSE line")
		return ""
	}
}

func readEventAsync(t *testing.T, reader *bufio.Reader) (string, string) {
	t.Helper()
	type result struct {
		event string
		data  string
		err   error
	}
	resultChannel := make(chan result, 1)
	go func() {
		event, data, err := readEvent(reader)
		resultChannel <- result{event: event, data: data, err: err}
	}()
	select {
	case result := <-resultChannel:
		if result.err != nil {
			t.Fatal(result.err)
		}
		return result.event, result.data
	case <-time.After(2 * time.Second):
		t.Fatal("timed out reading SSE event")
		return "", ""
	}
}

func readEvent(reader *bufio.Reader) (string, string, error) {
	event := ""
	data := ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", "", err
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			return event, data, nil
		}
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimPrefix(line, "event: ")
		}
		if strings.HasPrefix(line, "data: ") {
			data += strings.TrimPrefix(line, "data: ")
		}
	}
}
