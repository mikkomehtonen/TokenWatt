# TokenWatt architecture

**Status:** Milestone 1 and Milestone 2A implemented; initial Milestone 2B target-hardware validation reported, with full verification still open

**Date:** 2026-12-27

**Scope:** live monitoring and, later, manually started measurement sessions for local LLM inference

## 1. Evidence and decision conventions

This document distinguishes verified repository state, supplied requirements, approved decisions, and items that still need verification:

- **[Repo]** — verified in the current repository.
- **[User]** — a requirement or target-environment statement supplied by the user.
- **[Decision]** — an approved architecture decision from the review.
- **[Proposal]** — a proposed detail for a later milestone, not implemented behavior.
- **[Open]** — requires hardware testing, an API contract check, or a later user decision.
- **[External]** — a reference to public documentation; it is not a claim about the installed system.

The existing `index.html` and `docs/UI_PROTO_SPEC.md` remain unchanged visual and functional references. They are not the production backend or a binding frontend implementation.

## 2. Target environment and hardware independence

### 2.1 Confirmed initial validation environment

**[User]** The initial development/validation machine is Ubuntu 26.04 LTS with an Intel Core i7-13700KF, 96 GB RAM, one NVIDIA RTX 4090 24 GB, two NVIDIA RTX 5070 Ti 16 GB GPUs, and a Corsair HX1500i digital power supply. Basalt 0.11.0 is already working on this hardware; both RTX 5070 Ti GPUs have been used successfully for NVFP4 inference in various multi-GPU configurations. Its endpoint is `http://127.0.0.1:1234`.

TokenWatt is a monitoring application. It must observe a running engine; it does not need to validate model support, GPU roles, NVFP4 support, or Basalt's own hardware compatibility. The fact that Basalt works here is not a permanent deployment assumption.

TokenWatt may listen on `127.0.0.1:8080`; Basalt uses port `1234`. The old example that used port 8080 for both is withdrawn.

### 2.2 Permanent design constraint

**[Decision]** TokenWatt is hardware-independent. The machine above is only an initial validation environment. A future workstation may have a different CPU, motherboard, GPU count, GPU architecture or vendor, PCIe topology, and power supply.

The core application must not hard-code hardware models, GPU counts or indices, CPU vendors, PCIe configurations, or PSU models. Hardware-specific parsing and capabilities belong in collectors. New collectors must not require changes to the measurement engine, storage architecture, or frontend fundamentals. Discovery is dynamic, heterogeneous devices are supported, and missing or unsupported sensors are normal conditions.

Future measurement records will include a hardware configuration snapshot sufficient to compare machines and configurations: stable device identities, kinds, vendor/model/serial/PCI metadata where available, channel identities and units, power scopes, engine/model generation and configuration hashes, and relevant topology/capability metadata. Historical records must retain those snapshots and source semantics so results remain interpretable after an upgrade or migration. The initial synthetic collector's indexed identities are simulation identities only, not a hardware discovery assumption.

## 3. Approved technology and implementation scope

**[Decision]** The approved stack is Go, SQLite, Svelte, TypeScript, Vite, and Apache ECharts. REST and Server-Sent Events are approved. The initial backend uses only the Go standard library where practical.

| Technology | Role and boundary |
|---|---|
| Go | Local executable, `net/http`, JSON, goroutines, lifecycle management, and deterministic tests. |
| NVML | Implemented in Milestone 2A through runtime-loaded NVML bindings. Cumulative energy is exposed when supported; support and reset behavior still require Milestone 2B hardware verification. |
| Linux hwmon | Implemented in Milestone 2A for supported Corsair PSUs, discovered by driver/device/channel metadata rather than fixed `hwmonX` paths. |
| Basalt | A future inference adapter for the verified local endpoint. TokenWatt does not control or validate the engine. |
| SQLite | Future durable measurement/history storage with migrations and transactional writes; not implemented in Milestones 1 or 2. |
| Svelte + TypeScript + Vite + ECharts | Future production frontend and charts; the HTML prototype is only a visual reference. |
| Embedded assets | Approved for the single-executable distribution, subject to documented system dependencies. The executable cannot embed the NVIDIA driver, kernel modules, or Basalt itself. |

The initial scope is local inference engines on the same host as TokenWatt. The initial sampling interval is **1 second, configurable**. The default network binding is loopback only. Non-loopback binding requires explicit configuration and network authentication; the current application rejects non-loopback listen addresses. Automated benchmarks are deferred until manual measurements are reliable.

## 4. Application architecture and repository

### 4.1 Data flow

```text
 synthetic collector       NVML / Linux hwmon collectors
              \                    |                     /
               \                   v                    /
                +-------- normalized samples ----------+
                                    |
                         +----------+----------+
                         |                     |
                         v                     v
                  bounded live state      bounded fan-out
                  + latest projection     + SSE clients
                         |                     |
                         + -------- REST API --+

 future inference adapters -> normalized inference snapshots -> same live state
 future measurement/storage consumers -> integration, coverage, SQLite, reports
```

Live collection runs independently of any future measurement session. A measurement will attach to the same stream rather than starting a second set of collectors. Collectors produce normalized samples; they do not combine energy scopes or perform inference calculations.

### 4.2 Current layout

**[Repo]** The implementation currently contains:

```text
cmd/tokenwatt/main.go                 CLI, doctor, signals, listener, startup/shutdown
internal/app/app.go                   dependency wiring and graceful lifecycle
internal/config/config.go             strict JSON defaults and validation
internal/model/telemetry.go           normalized domain model and validation
internal/clock/clock.go               real and deterministic manual clocks
internal/telemetry/collector contract, runner, store, broker
internal/telemetry/factory/           shared server/doctor collector construction
internal/telemetry/simulate/          deterministic backend synthetic collector
internal/telemetry/nvml/              runtime-loaded NVML collector and fake tests
internal/telemetry/hwmon/             Linux Corsair PSU collector and fake FS tests
internal/doctor/                      one-pass human/JSON diagnostics
internal/api/                         versioned REST DTOs and SSE transport
configs/synthetic.json                runnable hardware-independent synthetic example
```

Basalt, measurement sessions, SQLite, and the production frontend remain future components. The dependency direction remains collectors -> normalized model -> live state -> API/UI, with measurement and storage consumers added later.

## 5. Normalized telemetry model

### 5.1 Collector contract

The implemented Go contract is conceptually:

```go
type Collector interface {
    Source() Source
    Interval() time.Duration
    Discover(context.Context) ([]Device, error)
    Poll(context.Context) ([]Sample, error)
    Close() error
}
```

Discovery and polling are separate. Each successful discovery updates the current device set, so additions and removals do not require rebuilding the application. Collector calls have contexts and are isolated by the runner; hardware collectors can provide independent discovery and poll timeout budgets. Native NVML calls are synchronous and are not interrupted by context cancellation. A failed source is reported as degraded/unavailable without crashing other sources or the HTTP server. Partial discovery results remain visible as `unknown`, and polling is still attempted after a discovery failure.

### 5.2 Sample envelope and quality

Every normalized sample carries a schema version, source identity, stable device/channel identities, observed and received UTC timestamps, a source sequence, and an epoch where applicable. Observed time is the source's measurement time when available; received time is TokenWatt's receipt time. Monotonic in-process timing may be retained internally but is not serialized.

Value status and measurement nature are independent:

- Status: `valid`, `stale`, `missing`, `unsupported`, `invalid`.
- Nature: `measured`, `estimated`, `interpolated`, `simulated`.

A missing, unsupported, or invalid value has a null value, never numeric zero. A stale value remains explicitly stale. Estimated AC input is not measured AC input. Synthetic values are labelled `simulated` and all synthetic API responses/logs are labelled as synthetic. Simulation is explicitly enabled and never silently replaces unavailable real hardware.

### 5.3 Stable identities and dynamic discovery

Device IDs are stable identities, not array indices. GPU collectors should prefer NVML UUIDs; retain serial, PCI address, driver version, and current index only as secondary metadata. A changing `/sys/class/hwmon/hwmonX` path is only a discovery hint.

PSU/hwmon identities use the following priority order:

1. A device-specific serial with its USB vendor and product IDs produces `hwmon:usb:<vendor>:<product>:<serial>`, with identity quality `stable` and metadata `identity_method: serial`.
2. If the serial is unavailable, valid USB vendor/product IDs combined with the PCI USB controller and USB device path produce `hwmon:usb:<PCI-controller>:<USB-devpath>:<vendor>:<product>`, with identity quality `topology` and metadata `identity_method: usb_topology`. This distinguishes identical devices connected to different ports.
3. If neither identity can be established, the existing `hwmon:degraded:<hwmonX>` fallback is marked `degraded` rather than treating a reused index as the same device.

The collector resolves sysfs symbolic links before inspecting parents. It reads USB attributes only from the selected USB device directory, never from an ancestor hub or host controller. Topology IDs exclude the hwmon index, USB device number, USB bus enumeration number, and HID instance suffix. Topology IDs are **host-local**: they cannot guarantee physical device identity after port changes, hardware migration, or device replacement. They are not permanent cross-host identities; a port/topology change or replacement must not be assumed to be the same physical device without a device-specific serial.

Channel IDs combine stable device identity and normalized metric identity, for example `synthetic:gpu:0:power`. A device disappearing closes its future live coverage and marks its latest values missing; reappearance receives a new epoch and must not be joined across an unknown interval. The synthetic collector demonstrates stable identities, removal, and reappearance with epoch changes.

### 5.4 Units and physical power scopes

Every metric has an explicit unit and, for power, a physical scope. Scopes are exposed separately:

| Scope | Meaning and restriction |
|---|---|
| `gpu_board` | Individual GPU board power. |
| `gpu_board_combined` | Combined selected GPU board power; a subtotal, never whole-system power. |
| `psu_dc_output` | Total DC power delivered by the PSU; excludes conversion loss. |
| `psu_rail_output` | Power on an individual PSU rail; never added to the total DC output. |
| `psu_ac_input_estimated` | Estimated AC input derived by a supported PSU method; explicitly estimated and not produced by the Corsair hwmon collector. |
| `system_ac_measured` | A future suitable measured AC sensor; direct wall/AC input measurement. |

The Corsair hwmon mapping exposes `power1_input` as total DC output, `power2_input`–`power4_input` as rail outputs, and `in0_input` as AC input **voltage**. It does not expose AC input power; TokenWatt reports that capability as unavailable and never estimates AC power with a fixed efficiency.

Never add overlapping physical scopes together. Energy results use the same scope identifiers: combined selected-GPU energy is a subtotal of the explicitly selected GPU channels with common coverage, never a whole-system total, and must not be added to PSU or AC energy. GPU-board energy and PSU energy are different scopes, and a combined GPU subtotal must not be added to its individual members. The normalized model supports heterogeneous devices rather than assuming NVIDIA semantics for every source.

### 5.5 Normalized inference model

The future inference snapshot uses nullable, explicitly named fields and preserves source semantics, units, scope, epoch/generation, and aggregation window. It distinguishes newly processed input, cached/reused input, and actual generated output tokens. Engine-provided rates remain separate from TokenWatt-calculated rates. Request arrival, first-token, and completion timestamps and known GPU placement are retained where available; unknown placement remains null.

Optional speculative decoding metrics are part of the normalized model:

- draft token count;
- accepted draft token count;
- acceptance rate;
- draft length;
- verification window.

Each field retains its source definition, units, scope, and aggregation window. Missing speculative metrics remain unavailable. Only actual generated output tokens contribute to output-token efficiency denominators; rejected draft tokens must not inflate that denominator. The Basalt adapter must map these fields only where the verified Basalt API actually exposes them.

## 6. Measurement correctness and energy strategy

These are architecture requirements for later milestones. Milestones 1 and 2 do not implement energy integration, efficiency calculations, or measurement sessions. Milestone 2A only transports cumulative NVML counter readings and their quality/epoch metadata.

### 6.1 Time, boundaries, and sampling

Independent sources are not an atomic snapshot. Use UTC wall time for persisted/API timestamps and monotonic time for in-process durations where available. Retain both observed and received timestamps so delay and clock skew are visible. A backwards clock change ends the current integration segment; never integrate a negative duration.

The initial polling rate is 1 second for hardware and cumulative inference metrics, configurable after validation. Live UI frames are coalesced and clients do not trigger polls. Short inference requests cannot be accurately reconstructed from periodic polling alone; request events or explicit boundary sampling are required for reliable request-level reconstruction.

Measurement start/stop boundaries must be defined against both cumulative inference counters and energy counters:

- Prefer explicit boundary samples where a source supports them. At start, record the cumulative inference-counter and energy-counter baselines; at stop, subtract the corresponding stop values only within the same identity, epoch, and generation.
- Otherwise use the first/last valid samples and report uncovered boundary time; do not extrapolate silently. If an exact start or stop value is unavailable, the affected delta and efficiency are unavailable rather than assuming a zero starting counter.
- On a counter reset, engine restart, model generation change, or device identity change, close the old interval and mark the new starting delta unknown unless its exact starting value is known.
- Energy and token counts used in an efficiency calculation must cover compatible intervals.

### 6.2 Missing data and common coverage

A missing sample creates an unknown interval, not a zero/idle interval. Invalid, non-finite, negative-where-invalid, and implausible values are rejected with quality metadata. Adjacent valid samples may be joined only within the configured gap limit, identity, epoch, and clock-continuity rules. Long gaps, disappearance, and clock discontinuities are not silently integrated.

For a selected scope, common coverage is the **intersection** of the valid covered intervals of every required power channel and every inference counter used in the calculation. It is not an average, union, or best-channel coverage. If the required intervals are `I1, I2, ..., In`, then `common_covered = I1 ∩ I2 ∩ ... ∩ In`; `covered_seconds` is the duration of that intersection and `coverage_ratio = covered_seconds / session_duration`. A combined GPU energy result is incomplete if any selected GPU lacks coverage. Energy is integrated only over the common interval, and token deltas must use counters whose valid boundaries cover that same interval. Do not divide partial energy by full-session token counts without explicit, defensible coverage semantics. If compatible coverage cannot be established, return unavailable efficiency metrics with a coverage reason. Every integrated result records duration, covered time, coverage ratio, gaps, interpolation, and completeness.

### 6.3 Power integration

For each physical channel independently, use actual timestamps and the trapezoidal rule:

```text
E_interval_joules = (P0_watts + P1_watts) / 2 * (t1_seconds - t0_seconds)
E_wh = E_joules / 3600
```

Clip intervals to explicit measurement boundaries. Do not combine channels until their scope, coverage, and quality have been evaluated. Constant 100 W for 10 seconds is 1,000 J; a linear 100 W to 200 W ramp over 10 seconds is 1,500 J.

### 6.4 Cumulative GPU energy counters

**[Decision]** Milestone 2A uses `nvmlDeviceGetTotalEnergyConsumption()` when the runtime NVML library and device support it. Readings are converted from millijoules to watt-hours, labelled with a counter epoch, and invalidated when a counter decrease or query gap makes continuity unknown. No energy integration or integrated-power fallback is performed in Milestone 2.

Milestone 2B must verify support on the actual target hardware, including counter availability, resets and device/driver restarts, resolution/update frequency, measurement interval boundaries, and missing/invalid values. Cross-validation against integrated power and numerical integration remain later measurement-core work. Record the energy measurement method with every future result. Never add counter-derived energy and integrated power-derived energy together for the same physical scope and interval. Do not assume target GPU support until verified.

### 6.5 Idle states and baseline

Distinguish:

1. **System idle:** inference engine not running.
2. **Engine idle:** engine running without a loaded model.
3. **Model idle:** model loaded without active inference requests.
4. **Active inference.**

Model idle is the preferred reference for incremental inference energy measurements. User-initiated baseline calibration is a later milestone, initially with a configurable duration of approximately 30–60 seconds; it is not implemented in Milestones 1 or 2. Baseline metadata identifies relevant hardware, engine, loaded model, model configuration, and power scope where available. Changes in model placement, hardware configuration, or other relevant operating conditions may invalidate it. Energy during idle phases is not a substitute for an idle baseline.

### 6.6 Derived metrics and electricity cost

Efficiency formulas must name their energy scope and token denominator. New input, cached input, and actual output tokens remain distinct. Output efficiency uses only actual generated output tokens. Live efficiency uses a common window with sufficient coverage; otherwise it is unavailable.

Electricity cost calculations use AC input energy. Estimated AC input produces explicitly estimated electricity costs. If neither measured nor estimated AC input is available, electricity cost is unavailable; it must not be silently calculated from DC output or GPU board energy. Fixed and time-varying tariffs require their own effective intervals and coverage metadata.

### 6.7 Task and request energy attribution

The authoritative result is the energy consumed by the selected physical scope during a measurement session. Support isolated task measurements first. Even an isolated task measurement represents energy consumed within that scope and interval; it does not imply perfect attribution of all system energy to the inference workload.

Do not implement estimated per-request energy allocation for overlapping requests in the initial version. Estimated shared-energy attribution remains a possible future enhancement with explicit method, weights, overlap metadata, estimated quality, and reconciliation; it is not an initial requirement.

## 7. Basalt and future inference adapters

The future adapter contract normalizes engine snapshots and optional request events without assuming that every engine exposes prefill, TTFT, per-GPU placement, or request events. Basalt 0.11.0 is the initial target version and `http://127.0.0.1:1234` is the initial local endpoint.

Before implementing the adapter, capture sanitized fixtures for the actual `/health`, `/v1/models`, `/metrics`, `/slots`, and available request/response contracts. Verify counter names and semantics, cached versus new input tokens, persisted totals, engine generation/restart behavior, TTFT start points, speculative decoding fields, and request-event availability for short requests. Preserve source labels and leave unavailable fields null. Engine-specific diagnostics may be retained in versioned details, but are not silently used in calculations.

Future llama.cpp, Strata, vLLM, and other adapters use the same normalized contract. No adapter-specific semantics leak into the core measurement engine. Automated benchmark scheduling is not part of the adapter contract.

## 8. Persistence and retention

SQLite is a later milestone. The logical future schema includes stable devices/channels, engine instances/model generations, measurement summaries and selected channels, raw power/inference samples, rollups with coverage/quality, request/task metadata, scope energy, and optional attribution/tariff data. Measurement start records selected devices and engine/model generations so later changes do not rewrite old reports.

**[Decision]** Retention distinguishes continuous monitoring from explicitly recorded measurement sessions:

| Data | Default retention |
|---|---|
| In-memory live history | 2 hours, subject to a finite sample-capacity bound with explicit truncation metadata |
| Continuous monitoring raw telemetry | 24 hours |
| Long-term rollups | 1 year |
| Recorded measurement summaries | Indefinitely |
| Raw telemetry associated with recorded measurement sessions | Indefinitely |
| Recorded request and task metadata | Indefinitely |

Retention periods are configurable. Recorded raw data must be preserved so users can calculate new metrics, investigate anomalies, and reanalyse historical benchmarks after software updates. Avoid unnecessary duplication of raw samples associated with recorded measurements. Never automatically purge data required by an active measurement. Live reset/view operations do not delete recorded measurements.

Milestones 1 and 2 implement only the bounded in-memory live history; they do not implement SQLite or durable retention. In these milestones, `history_truncated` reports finite-capacity eviction only; ordinary age-based retention expiry does not set the flag.

## 9. HTTP, SSE, and security

All endpoints are under `/api/v1` and use schema-versioned JSON:

| Method/path | Current behavior |
|---|---|
| `GET /health` | Process/source health and synthetic status. |
| `GET /hardware` | Dynamically discovered devices, stable identities, channels, and presence. |
| `GET /live` | Latest normalized samples, source quality, timestamps, and history metadata. |
| `GET /events` | SSE initial snapshot followed by live frames. |

`GET /health` returns HTTP 200 whenever the API is reachable, even when source status is `pending` or `degraded`; clients inspect the response `status` and per-source statuses for health.

The SSE stream has bounded per-client queues. A slow client causes intermediate frames to be coalesced/dropped and the newest frame to carry a resync indicator; collection and other clients never wait on it. Clients fetch `/live` and required history after a resync indicator. Heartbeats, write error handling, request cancellation, and application shutdown remove disconnected clients cleanly.

Errors use stable JSON codes and safe messages; internal implementation errors and secrets are not exposed. The default listener is loopback only. Non-loopback binding requires authentication before it is supported. No prompt or response bodies are collected by Milestones 1 or 2.

`tokenwatt doctor` is a separate one-pass CLI diagnostic. It performs discovery and one poll with independent timeouts, closes its collectors, and writes either human-readable text or JSON (`tokenwatt doctor -json`). JSON includes source status, discovered devices, normalized samples, capabilities, and local diagnostic errors. A completed diagnostic report is informational and exits successfully even when optional hardware is unavailable; configuration or output errors still fail the command.

Future history, measurement, request/task, settings, and pricing endpoints are proposals only and are not implemented in Milestones 1 or 2.

## 10. Frontend and deployment boundaries

The future frontend uses dynamic device arrays keyed by stable IDs, explicit status/quality rendering, scope-labelled metrics, and reconnect/resync handling. It must render unavailable values as an em dash plus an explanation, not zero. The prototype's dark visual language may guide design, but its fixed hardware, model, simulator state, and energy formulas must not be carried over.

A release build will embed frontend assets into the Go executable. Runtime system dependencies remain explicit: the NVIDIA driver and `libnvidia-ml.so.1` (or `libnvidia-ml.so`) for NVML collection, Linux hwmon driver/permissions for PSU collection, and Basalt's own runtime when a future adapter is configured. The NVML binding is loaded at runtime and does not require NVIDIA headers or CGO at build time. Missing libraries, drivers, sensors, or permissions degrade only their source. No external database, metrics service, CDN, cloud pricing service, or deployment infrastructure is required by Milestones 1 or 2.

## 11. Testing strategy

### 11.1 Implemented deterministic tests

The default test suite uses fake/manual clocks, fake NVML backends, fake sysfs filesystems, and synthetic data. It requires no NVIDIA hardware, NVIDIA driver, Corsair PSU, or inference engine. It covers:

- configuration defaults, strict JSON, invalid listen addresses/durations/scripts, and independent hardware/synthetic switches;
- stable device/channel identities, UTC timestamps, units, power scopes, and metric quality;
- missing, invalid, unsupported, and stale values, including JSON null rather than zero;
- deterministic synthetic values, scripts, dynamic counts, disappearance/reappearance, and epochs;
- heterogeneous NVML discovery, UUID/index changes, degraded identities, per-metric failures, energy conversion/reset/gap epochs, and lifecycle cleanup;
- hwmon driver filtering, serial and host-local topology USB identities, multiple identical devices, index/enumeration changes, ancestor-attribute isolation, missing attributes, degraded fallbacks, DC/rail/AC-voltage mapping, unavailable AC power, and isolated sensor errors;
- collector failures, partial discovery, stale/missing degradation, bounded history, retention, and concurrent access;
- bounded fan-out and slow-consumer coalescing;
- application cancellation/shutdown, REST responses, real-hardware DTO projection, doctor human/JSON output, and SSE behavior.

Validation commands are `gofmt`, `go test ./...`, `go test -race ./...`, `go vet ./...`, and `go build ./cmd/tokenwatt`, followed by `make smoke`, which runs the real synthetic application smoke test (discovery, changing live data, SSE snapshot/frame delivery, and graceful shutdown).

### 11.2 Optional Milestone 2B hardware tests

The `hardware` build tag includes opt-in physical NVML and Corsair hwmon tests. They also require `TOKENWATT_REAL_HARDWARE=1`; without both explicit opt-ins they are skipped. These tests validate actual discovery, normalized samples, identities, and channel semantics. They do not prove energy-counter reset behavior or integrated-power agreement; those require the separate manual M2B procedure below.

```sh
TOKENWATT_REAL_HARDWARE=1 go test -tags=hardware ./internal/telemetry/nvml -run TestRealNVMLHardware -v
TOKENWATT_REAL_HARDWARE=1 go test -tags=hardware ./internal/telemetry/hwmon -run TestRealHWMonHardware -v
```

Without `TOKENWATT_REAL_HARDWARE=1`, the hardware-tagged tests skip. Record actual driver, GPU/PSU identities, doctor JSON, API output, and independent-tool comparisons in the M2B validation report. No physical-hardware result is claimed by the default suite.

### 11.3 Later deterministic measurement cases

Milestone 4 and later tests must cover constant power and ramps; irregular intervals and boundary clipping; duplicate/out-of-order samples; missing/long gaps/stale/invalid/non-finite values; device disappearance and clock discontinuities; counter increases/decreases/resets/restarts/model changes and unknown starting values; cached/new/output denominators; speculative accepted versus rejected drafts; common coverage across channels/counters; incomplete combined GPU results; unavailable efficiency on incompatible coverage; baseline scope/coverage matching; non-overlapping power scopes; AC cost availability; isolated versus overlapping tasks; retention of recorded raw data; and restart recovery.

## 12. Configuration

The application accepts an optional strict JSON file. Unknown fields, trailing JSON values, invalid durations, invalid scripts, negative GPU counts, and non-loopback listen addresses are rejected with field-specific errors. `collectors.nvml` and `collectors.hwmon` independently control real collectors and default to enabled; `collectors.synthetic.enabled` remains explicitly opt-in. Hardware settings include `interval`, `discovery_timeout`, and `poll_timeout`; hwmon also accepts `sysfs_root` for explicit test/embedding use.

The runnable example is `configs/synthetic.json`:

```json
{
  "listen": "127.0.0.1:8080",
  "collectors": {
    "synthetic": {
      "enabled": true,
      "gpu_count": 3,
      "interval": "1s",
      "script": [
        {"at": 5, "action": "metric_status", "metric": "power", "status": "missing"},
        {"at": 6, "action": "metric_status", "metric": "power", "status": "valid"},
        {"at": 10, "action": "remove_last_gpu"},
        {"at": 15, "action": "restore_gpus"}
      ]
    },
    "nvml": {"enabled": false},
    "hwmon": {"enabled": false}
  }
}
```

The example disables real collectors so it is a deterministic synthetic-only smoke test. To use physical hardware, omit that file or set the hardware collectors' `enabled` fields independently; synthetic telemetry never replaces failed real measurements.

Script ticks are zero-based collection ticks. `metric_status` supports `valid`, `stale`, `missing`, `unsupported`, and `invalid`; `remove_last_gpu` and `restore_gpus` demonstrate dynamic discovery. The synthetic count is configuration for a backend test tool, not a discovered hardware assumption.

A future engine configuration will use Basalt at `http://127.0.0.1:1234`, never TokenWatt's port 8080. Retention, measurement, and pricing options remain future work; real-collector options are implemented as described above.

## 13. Confirmed decisions versus open verification

### Confirmed

- The initial target environment and Basalt's working status are supplied by the user; TokenWatt does not validate Basalt model/GPU support.
- TokenWatt/Basalt ports are 8080/1234 respectively.
- Hardware discovery is dynamic and the core is hardware-independent.
- Power scopes, AC-cost rules, model-idle baseline preference, common-coverage requirements, speculative telemetry semantics, retention, isolated-task-first attribution, 1-second sampling, local-only scope, loopback binding, REST/SSE, and the approved stack are decisions.
- Milestone 1 contains the foundation and explicitly enabled synthetic live stream; Milestone 2A adds real NVML/hwmon collectors, diagnostics, and deterministic fake-backend tests.

### Open verification / later work

| Item | Required verification |
|---|---|
| NVML cumulative energy API | **M2B pending:** verify actual availability, resets/driver reloads, resolution, boundaries, invalid values, and cross-validation against integrated power. M2A only detects and transports the counter. |
| PSU telemetry | **M2B pending:** verify the actual Ubuntu kernel/driver, USB connection, permissions, channel labels, DC/rail semantics, and AC voltage. The Corsair mapping does not estimate AC power. |
| Basalt API contract | Pin/verify Basalt 0.11.0 response schemas, counter semantics, generations, speculative fields, and short-request events with sanitized fixtures and a separate smoke test. |
| Hardware identity/topology | Verify serial-based identities across driver restarts and replacement; treat PCI/USB topology identities as host-local and recheck them after port changes, hardware migration, or device replacement. |
| Sampling and coverage | Validate 1-second collection and gap/staleness thresholds on real sources; prove common coverage before deriving efficiency. |
| Resource use/security | Soak-test queues, history, and future SQLite writes; add authentication before any non-loopback deployment. |

Basalt hardware compatibility is deliberately not an open TokenWatt question: Basalt already works in the supplied environment, and TokenWatt only observes it.

## 14. Incremental roadmap

### Milestone 0 — Architecture review and decisions

Record the approved environment, scopes, baseline preference, coverage rules, retention, attribution, and security defaults. **Exit:** reviewed decisions and verification plan; completed by this document.

### Milestone 1 — Foundation and synthetic live stream

Implement the Go module, strict configuration, normalized model, clocks, collector runner, bounded live state/fan-out, deterministic synthetic collector, REST/SSE API, tests, and documentation. **Exit:** all required validation commands pass without hardware and a synthetic application smoke test confirms discovery, changing live data, SSE, and graceful shutdown.

### Milestone 2A — Hardware collectors and counter transport (implemented)

Implement NVML/hwmon collectors behind the existing contract, dynamic capabilities, hot add/remove handling, graceful degradation, doctor diagnostics, and deterministic fake-backend/filesystem tests. Expose cumulative NVML energy readings and counter epochs without integrating energy. **M2A exit:** hardware-independent tests and synthetic smoke validation pass.

### Milestone 2B — Physical-hardware validation (initial target run reported; full verification open)

The initial target run reported discovery of three NVIDIA GPUs, 42 valid GPU telemetry metrics, cumulative energy counters on every GPU, and a 60-second idle check consistent with board power. It also reported discovery of the Corsair HX1500i with 14 valid telemetry samples. That PSU had no device serial, so the collector now provides the host-local topology identity described above instead of relying on the degraded hwmon-index fallback. These are reported hardware results, not results from the deterministic default suite.

Complete validation of driver/library behavior, identities, channel semantics, energy-counter availability/resets, and independent-tool comparisons remains open. Record results separately; do not claim full M2B from fake tests or from the supplied hardware description. Integrated-power fallback and energy integration remain Milestone 4 work.

### Milestone 3 — Basalt adapter

Implement the verified Basalt HTTP adapter, explicit normalized/speculative mappings, engine generations, reset handling, and optional request observation. **Exit:** deterministic sanitized fixtures pass; a real Basalt smoke test is separately documented.

### Milestone 4 — Measurement core and persistence

Implement boundary-aware per-channel integration, common coverage, baseline/above-idle calculations, derived metrics, session lifecycle, and SQLite migrations. **Exit:** deterministic end-to-end tests verify exact energy, tokens, coverage, scopes, resets, and restart recovery.

### Milestone 5 — Embedded live frontend

Build the Svelte/TypeScript/Vite/ECharts frontend, embed it, and connect REST/SSE with dynamic devices and quality/resync handling. **Exit:** frontend tests and production-build smoke tests pass without physical GPUs.

### Milestone 6 — History, comparison, isolated tasks, and pricing

Add persistent history/report screens, filters, comparison, isolated task measurements, configurable retention, rollups, and AC-input-based pricing. Any future shared attribution is separately designed and labelled estimated. **Exit:** persistent records retain raw data and active measurements are never purged.

### Milestone 7 — Hardening and deployment

Add optional network authentication, sanitized operational tooling, backup/recovery documentation, release packaging, and optional systemd configuration. Run long synthetic soak tests and real hardware/Basalt validation. **Exit:** documented single-executable deployment works with missing sensors and hardware-specific verification is recorded.

### Milestone 8 — Automated benchmarks (later phase)

Only after manual measurements are trusted, add benchmark definitions, isolation/reproducibility controls, scheduled execution, and comparative reports with explicit hardware/configuration snapshots and energy scopes.
