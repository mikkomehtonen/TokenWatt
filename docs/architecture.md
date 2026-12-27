# TokenWatt architecture and implementation proposal

**Status:** proposal for review; no application implementation is included  
**Date:** 2026-12-27  
**Scope:** live monitoring and manually started measurement/benchmark sessions for local LLM inference

## Evidence conventions

This document uses five labels deliberately:

- **[Repo]** — verified by inspecting the current repository.
- **[External]** — verified from the linked public documentation on 2026-12-27; it is not a claim about the user's installed versions.
- **[User]** — a requirement or target-environment statement supplied in the request, not independently verified here.
- **[Proposal]** — a recommended design decision, not existing code or a settled requirement.
- **[Open]** — requires investigation or a user decision before implementation.

The current `index.html` and `doc/UI_PROTO_SPEC.md` are treated as a visual and functional reference only. They are not a production architecture or a binding technology decision.

---

## 1. Assessment of the current repository and HTML prototype

### 1.1 Verified repository inventory

**[Repo]** The tracked application consists of only three files:

| Path | Verified contents |
|---|---|
| `index.html` | 1,272-line self-contained HTML document with embedded CSS and JavaScript |
| `doc/UI_PROTO_SPEC.md` | 123-line UI and demonstration-data specification |
| `.gitignore` | Ignores `.opencode` only |

There is no Go module, backend, Svelte/TypeScript project, Vite configuration, database, migration, test suite, README, or deployment configuration in the tracked tree. **[Repo]** The ignored `.opencode` directory contains harness/agent configuration and its own dependencies; it is not TokenWatt application source.

The prototype is explicitly a simulator. Its footer says “simulated telemetry,” and its JavaScript generates power, GPU, phase, and token values locally. There is no real NVML, hwmon, Basalt, HTTP API, WebSocket/SSE, or SQLite integration in the current source. **[Repo]**

### 1.2 Useful prototype characteristics

The following are worth retaining as product requirements or visual guidance, not as code to copy architecturally:

- A dark, compact technical dashboard with clear numerical hierarchy and restrained accent colors.
- Six summary metrics, separate power and throughput charts, GPU cards, session analytics, and pricing controls.
- Responsive layouts and interactive time-range selection.
- A clear separation between total system energy and an “inference” comparison.
- A simulator is useful for developing the UI and deterministic tests, but it must be a collector implementation behind the same interfaces as real telemetry.

**[Repo/proposal]**

### 1.3 Prototype limitations that must not become production behavior

| Area | Verified prototype behavior | Required production response |
|---|---|---|
| Hardware | `index.html` hard-codes three GPUs and array indices, including an RTX 5060 Ti. | Discover devices dynamically and key them by stable hardware identity. |
| Engine/model | The UI displays Strata and a hard-coded model. | Configure engine instances and model generations; do not infer them from display strings. |
| Time and energy | The simulator assumes `dt = 1` second and integrates with that constant. | Use actual timestamps, monotonic in-process timing, clipping, and explicit gap handling. |
| Idle/incremental energy | `infWh = totalWh - idleWh` subtracts energy accrued during idle phases. | This is not energy above an idle baseline. Use a separate reference idle power/energy for the same scope and interval. |
| Efficiency | Energy per generated token is calculated from total system energy, without input/output alternatives or coverage semantics. | Make the energy scope and token denominator explicit; preserve input, cached input, and output counts separately. |
| Pricing | Spot pricing is a synthetic sinusoid, and the current rate is applied to all session energy. | Store tariff intervals and integrate cost over time; do not claim real spot pricing without a tariff source. |
| History | Reset clears samples and session totals; there is no persistent history. | Separate live rings from durable measurement history; resetting a view must not delete measurements. |
| Missing data | Values are generated continuously and missing hardware is not represented. | Use nullable values plus explicit status/quality; never substitute zero for unavailable telemetry. |
| Scalability | A single browser-side interval owns simulation, rendering, and all state. | Collect once in the backend, fan out to bounded consumers, and persist through a separate writer. |

There is also a requirement mismatch to resolve: **[Repo]** `doc/UI_PROTO_SPEC.md` lists an RTX 4090, RTX 5070 Ti, and RTX 5060 Ti, while **[User]** the initial target is an RTX 4090 and two RTX 5070 Ti GPUs. The new design must not encode either list as a fixed assumption.

### 1.4 External facts relevant to the design

| Fact | Source and implication |
|---|---|
| Basalt documents OpenAI/Anthropic APIs, `/health`, `/metrics`, `/slots`, `/v1/models`, JSON and Prometheus metrics, request/slot details, and per-GPU history. | [Basalt README](https://github.com/jesdga95/basalt), [API](https://github.com/jesdga95/basalt/blob/main/docs/api.md), [running](https://github.com/jesdga95/basalt/blob/main/docs/running.md), and [metrics](https://github.com/jesdga95/basalt/blob/main/docs/metrics.md). The adapter must map semantics explicitly and retain unavailable fields as unavailable. |
| Current Basalt documentation describes a Blackwell main GPU as a requirement; older Ada/Ampere cards can be peers only in specially built configurations and for selected models. | [Basalt platforms](https://github.com/jesdga95/basalt/blob/main/docs/platforms.md) and [GPU configuration](https://github.com/jesdga95/basalt/blob/main/docs/configuration/gpus.md). **[Open]** The proposed RTX 4090 + two RTX 5070 Ti configuration and the exact Basalt release/build must be checked; a 4090 must not be assumed to be a supported main card. |
| NVML provides GPU identity, board power, utilization, temperature, memory, and process information; `go-nvml` wraps the driver's `libnvidia-ml.so`. | [NVIDIA NVML API](https://docs.nvidia.com/deploy/nvml-api/latest/) and [go-nvml](https://github.com/NVIDIA/go-nvml). Use NVML directly rather than spawning `nvidia-smi`; keep the binding behind an interface. |
| Linux's `corsair-psu` driver supports HX1500i variants and exposes hwmon entries. | [Kernel hwmon documentation](https://docs.kernel.org/hwmon/corsair-psu.html). **[Open]** Confirm the Ubuntu 26.04 kernel, USB connection, driver, and permissions on the actual machine. |
| The liquidctl Corsair documentation describes `power1_input` as total power **output** and input power as an estimate derived from output power, input voltage, and an efficiency curve. | [liquidctl Corsair HXi/RMi guide](https://github.com/liquidctl/liquidctl/blob/main/docs/corsair-hxi-rmi-psu-guide.md). Do not label the hwmon total as measured AC input. |

---

## 2. Recommended technology stack

The candidates are acceptable, with the following concrete recommendations. **[Proposal]**

| Technology | Recommendation | Justification and trade-off |
|---|---|---|
| Go | Use a current supported Go release, standard `net/http`, JSON, and goroutines for the backend. | Good fit for a single local executable, concurrent collectors, SSE, and transactional SQLite access. Avoid a large web framework until a concrete need appears. |
| NVML | Use NVIDIA's Go NVML bindings behind a collector interface; query in-process. | Avoids subprocess overhead and gives stable GPU UUIDs and the required telemetry. The driver/library remains a runtime dependency; isolate cgo/build concerns so synthetic tests do not need a GPU. |
| Linux hwmon | Read and validate `/sys/class/hwmon` directly with the standard library. | No daemon or additional service is needed. Discover channels by device name, labels, and units rather than fixed paths or GPU indices. |
| SQLite | Use SQLite with WAL, foreign keys, busy timeout, transactional migrations, and a single writer. A pure-Go driver such as `modernc.org/sqlite` is the preferred default for portable builds. | Embedded, durable, and sufficient for local history. A pure-Go driver avoids a CGO SQLite dependency; its binary/build size and maintenance should be checked during milestone 1. |
| REST + SSE | Use versioned REST for configuration, commands, and history; SSE for one-way live telemetry. | SSE is simpler than WebSocket for this one-way use case and has native browser reconnect support. Add WebSocket only if bidirectional features later justify it. |
| Svelte + TypeScript + Vite | Use Svelte components, typed API DTOs, and Vite for development/build. | Provides a maintainable dynamic UI without adding a large application framework. |
| Apache ECharts | Use ECharts for time-series charts and sparklines. | Suitable for dense telemetry, dynamic series, tooltips, and downsampling. Keep the bundle limited to required chart modules. |
| Embedded assets | Build the frontend and embed it with Go's `embed` package. | Production has one TokenWatt executable and no separate frontend server. The frontend build is still a release-build step. |

**[Proposal] The single-executable goal has boundaries:** TokenWatt can embed its UI and SQLite database, but it cannot embed the NVIDIA driver, Linux kernel modules, or the separately running Basalt engine. Those are system/inference dependencies, not additional TokenWatt services. No external database, metrics service, CDN, or cloud pricing service is required initially.

---

## 3. Proposed application architecture and component responsibilities

### 3.1 Data flow

```text
 NVML collector       hwmon collector       synthetic collector
        \                   |                       /
         \                  v                      /
          +------------ normalized sample bus ----+
                             |
                 +-----------+-----------+
                 |           |           |
                 v           v           v
           bounded live   power        persistence
           ring/projection integrators   writer
                 |           |           |
                 v           v           v
               SSE/API    measurement   SQLite
                                      |
                                      v
                               history/report API

 Basalt/other inference adapters -> inference normalizer -> sample bus
                                                       |
                                                       v
                                             request/task events
```

Live collection runs whether or not a measurement is active. A measurement attaches to the same stream; it does not start a second set of collectors. **[Proposal]**

### 3.2 Responsibilities

| Component | Owns | Must not own |
|---|---|---|
| `app` | Configuration validation, dependency wiring, startup/shutdown, lifecycle, and error propagation | Sensor-specific parsing or metric formulas |
| `telemetry` | Collector interfaces, discovery, polling, source timestamps, sample envelopes, bounded live ring, and fan-out | Energy integration, inference semantics, or database writes |
| NVML/hwmon/simulate collectors | Reading one source and converting units/capabilities into normalized samples | Combining GPU and PSU energy or inventing missing values |
| `inference` | Engine protocol clients, counter/request normalization, engine generation tracking, and adapter-specific details | NVML/hwmon collection or physical energy accounting |
| `measurement` | Session state, per-channel integration, baseline calculation, coverage, derived metrics, and attribution policy | Collector polling or HTTP presentation |
| `storage` | SQLite schema/migrations, transactions, queries, retention, and backup-safe persistence | Live aggregation policy or sensor access |
| `api` | Versioned REST/SSE DTOs, validation, authentication, reconnect behavior, and sanitized errors | Domain calculations or direct collector access |
| `web` | Presentation, client state, charts, forms, and reconnect/stale-state rendering | Trusting the API without quality/status fields |

Keep the first implementation deliberately small: one active measurement per TokenWatt instance is sufficient for the manual start/stop requirement. The measurement manager can be extended later if concurrent sessions are required. **[Proposal]**

---

## 4. Proposed repository and package structure

```text
cmd/tokenwatt/
  main.go                         # CLI entry point only
internal/
  app/                            # wiring and graceful shutdown
  config/                         # JSON config, environment, validation
  model/                          # normalized domain types and identities
  telemetry/
    collector.go                  # collector contract
    bus.go                        # fan-out and lifecycle
    ring.go                       # bounded live history
    nvml/                         # NVML discovery and polling
    hwmon/                        # sysfs discovery and polling
    simulate/                     # deterministic synthetic telemetry
  inference/
    adapter.go                    # engine adapter contract
    basalt/                       # Basalt HTTP adapter and fixtures
  measurement/
    integrator.go                 # trapezoidal integration and coverage
    session.go                    # start/stop/finalization state
    metrics.go                    # normalized derived metrics
    baseline.go                   # idle reference handling
    attribution.go                # request/task overlap policy
  storage/
    sqlite.go                     # connection and transactions
    migrations/                   # embedded, versioned SQL migrations
    queries.go                    # persistence and history queries
  api/
    http.go                       # router and middleware
    handlers.go                   # REST handlers
    sse.go                        # live stream and backpressure
    dto.go                        # API-only representations
web/
  embed.go                        # Go embed for production assets
  package.json
  vite.config.ts
  tsconfig.json
  src/
    api/                          # typed REST/SSE client
    components/                   # cards, charts, forms, status
    screens/                      # live, measurement, history, compare, tasks
    stores/                       # small Svelte stores; no large state framework
  dist/                           # generated assets; tracked build placeholder
 docs/
  architecture.md                 # this proposal
```

The exact file split may be simplified during implementation, but the dependency direction should remain: collectors/adapters produce domain samples; measurement and storage consume them; API and UI consume projected results. Do not introduce a generic plugin framework or a universal event-sourcing system before there is a demonstrated need. **[Proposal]**

For embedding, `web/embed.go` can use `//go:embed dist`. A small tracked placeholder under `web/dist/` allows Go tests to compile before a frontend build; release builds regenerate the assets. Generated frontend assets should not be treated as hand-written source. **[Proposal]**

---

## 5. Telemetry collection interfaces and normalized data model

### 5.1 Collector contract

The following is a conceptual Go interface, not an implementation requirement for every method to be identical across source types:

```go
type PowerCollector interface {
    Name() string
    Discover(context.Context) ([]Device, error)
    Poll(context.Context) ([]Sample, error)
    Close() error
}

type Sample struct {
    Source       string
    EntityID     string
    ObservedAt   time.Time // source time when available
    ReceivedAt   time.Time // TokenWatt receive time
    Sequence     uint64
    Epoch        uint64    // collector/device generation where applicable
    Metrics      []Metric
    Quality      Quality
}
```

A separate inference adapter contract is defined in section 7. Discovery and polling should be separate so device additions/removals can be handled without rebuilding the application. Collectors return errors/capability states; they do not crash the whole process when one source is unavailable. **[Proposal]**

### 5.2 Common envelope and quality

Every sample has a schema version, source, stable entity/channel identity, observed and received timestamps, a per-source sequence, and quality metadata. In-memory monotonic timestamps may be retained for integration but are not serialized. **[Proposal]**

Use two independent concepts:

- **Value status:** `valid`, `stale`, `missing`, `unsupported`, or `invalid`.
- **Measurement nature:** `measured`, `estimated`, or `interpolated`.

A stale value is not zero; an unsupported metric is not zero; an estimated AC input value is not a measured AC input value. Each derived result carries its own coverage and quality rather than inheriting an unconditional “ok.”

### 5.3 Devices, channels, and stable identity

| Entity | Recommended identity and metadata |
|---|---|
| GPU | Prefer NVML UUID as the stable ID. Retain name, serial, PCI address, driver version, and current index as secondary metadata. PCI address and index can change and are not sole identifiers. |
| PSU/hwmon device | Use a stable device/USB identity where available, plus hwmon name and channel label. A `/sys/class/hwmon/hwmonX` path is only a discovery hint because `X` can change. |
| Power channel | Stable ID such as `nvml:<gpu-uuid>:board` or `hwmon:<device-id>:power1`; includes source, physical scope, unit, and active state. |
| Engine instance | Configured stable ID, adapter type, and sanitized endpoint reference. API keys are references to files/environment variables, never API DTOs or logs. |
| Model generation | Engine instance + model identity + quantization/configuration hash + engine process generation. This handles model changes and restarts without losing history. |

If NVML cannot provide a UUID, use the best available identity and mark it `identity_degraded`; do not silently treat a reused index as the same device. On reappearance, close the old channel interval and mark a gap rather than integrating across an unknown interval. **[Proposal]**

### 5.4 Power scopes

A power value must always carry a physical scope. **[Proposal]**

| Scope | Source/example | Meaning and restriction |
|---|---|---|
| `gpu_board` | NVML board power per GPU | GPU board and associated circuitry. A sum of selected GPUs is a GPU-board subtotal, not whole-system power. |
| `psu_dc_output` | Corsair hwmon total/rail output | DC power delivered by the PSU. It excludes conversion loss and is not AC input. |
| `psu_ac_input_estimated` | Derived from PSU output/voltage/efficiency data | Explicitly estimated; never present it as a precision electricity-meter reading. |
| `system_ac_measured` | A future true AC power meter | Whole-system AC input, if a supported sensor is added. This is the only proposed scope that directly measures wall/AC input. |
| `custom` | A future explicitly documented source | Requires a scope definition and units; never mix it with the scopes above. |

Never add GPU-board energy and PSU energy together. Reports choose one scope, or show separate scope-labelled results. **[Proposal]**

### 5.5 Normalized inference data

The normalized inference snapshot should contain nullable, explicitly named fields rather than forcing every engine into one rigid shape:

```json
{
  "schema_version": 1,
  "engine_instance_id": "basalt-local",
  "engine_generation": 3,
  "model": {
    "id": "model-generation-id",
    "name": "example-model",
    "quantization": "example-quantization",
    "config_hash": "..."
  },
  "observed_at": "2026-12-27T12:00:00Z",
  "received_at": "2026-12-27T12:00:00.100Z",
  "counters": {
    "input_new": {
      "value": 123456,
      "semantics": "new_uncached_input_tokens",
      "epoch": 3
    },
    "input_cached": {
      "value": 45678,
      "semantics": "reused_or_cached_input_tokens",
      "epoch": 3
    },
    "output": {
      "value": 23456,
      "semantics": "generated_output_tokens",
      "epoch": 3
    }
  },
  "active_requests": [],
  "rates": [],
  "quality": {"status": "valid"},
  "engine_details": {}
}
```

The example field names are normalized names, not claims about Basalt's current JSON keys. Adapters must explicitly map actual source fields. **[Proposal]**

Important normalized distinctions:

- `input_new` / newly processed input tokens, `input_cached` / reused input tokens, and total input tokens.
- `output` / generated tokens, kept separate from input tokens.
- Aggregate counters and per-request/slot counters, with their scope and labels.
- Engine-provided rates with their window and semantics, kept separate from rates calculated by TokenWatt.
- Request arrival, first-token, and completion timestamps; queue delay and TTFT basis.
- Known GPU placement and model/engine generation. Unknown placement remains null.
- Engine-specific details are retained for diagnostics, but are not silently used in calculations unless a documented mapping exists.

High-frequency time series should not use request IDs or other unbounded label sets. Request-level data belongs in request events/tables. **[Proposal]**

---

## 6. Measurement and energy integration strategy

### 6.1 Timestamp and sampling policy

Independent sources are not an atomic snapshot. Each source is stamped when it is read; the API frame includes per-source timestamps and statuses. **[Proposal]**

- Use UTC wall time for persisted/API timestamps.
- Use Go monotonic time for in-process durations and integration where available.
- If a source supplies epoch time, retain it as `observed_at`; always retain TokenWatt's `received_at` so delay and clock skew are visible.
- Do not interpolate between independent power and inference sources to manufacture an instantaneous ratio. Calculate live efficiency over a common window only when both sides have sufficient coverage.
- If the system clock moves backwards, never integrate a negative duration. End the current integration segment, record a clock-quality event, and start a new segment.
- Delayed samples may be used for historical ordering only within a bounded lateness window. Do not silently rewrite an already finalized measurement.

Suggested initial polling rates, all configurable after measurement: **[Proposal]**

| Source | Initial rate | Notes |
|---|---:|---|
| NVML | 1 s | Newer NVML power readings may already be 1-second averages. Avoid faster polling until overhead is measured. |
| hwmon | 1 s | Read related channels in one pass; honor driver update semantics. |
| Basalt | 1 s for cumulative metrics | Use request events where available for short requests and TTFT; polling alone can miss request-level details. |
| Live UI | 1 s coalesced frames | Clients do not trigger collector polls. |
| Historical charts | 1-minute rollups | Native samples are used for active measurement and recent raw history. |

### 6.2 Missing, stale, invalid, and delayed samples

A stale threshold and maximum integration gap should be configurable, initially around three missed sampling intervals, then validated on hardware. **[Proposal]**

- Invalid, non-finite, negative-where-invalid, and implausible values are rejected with a quality reason; they are never converted to zero.
- A missing sample creates an unknown interval, not an idle/zero interval.
- For power integration, adjacent valid samples from the same channel may be joined with a trapezoid only when their gap is within the configured limit. Mark such an interval `interpolated` if a sample was absent between them.
- Do not integrate across a longer gap, a device identity change, a counter epoch change where relevant, or a clock discontinuity.
- Do not extrapolate before the first sample or after the last sample to the session boundaries. Report uncovered time instead.
- Every integrated result includes `duration_seconds`, `covered_seconds`, `coverage_ratio`, gap count, interpolated duration, and a completeness status. A partial result is labelled partial, not silently presented as a complete session total.

### 6.3 Per-channel integration

For each physical power channel independently, integrate valid adjacent samples using the trapezoidal rule:

```text
E_interval_joules = (P0_watts + P1_watts) / 2 * (t1_seconds - t0_seconds)
E_wh = E_joules / 3600
```

Clip intervals to the measurement start/end. Use the actual timestamps, not a fixed polling assumption. Constant 100 W for 10 seconds therefore produces 1,000 J; a linear 100 W to 200 W ramp over 10 seconds produces 1,500 J. **[Proposal]**

The integrator maintains previous sample, current segment, accumulated joules, covered time, and quality per channel. It does not combine channels. A session-scope total is calculated only from channels explicitly selected for that same scope, and GPU/PSU scopes are never added together.

### 6.4 Absolute energy and energy above idle

For a selected scope `s` and interval `I`:

```text
absolute_energy[s] = integral of measured power over I
baseline_energy[s] = integral of the reference idle power over the same covered interval
above_idle_energy[s] = absolute_energy[s] - baseline_energy[s]
```

The baseline must use the **same physical scope**, hardware configuration where relevant, units, and coverage. A fixed measured idle power is the simplest initial baseline; optional pre/post idle calibration can be added later. Do not subtract energy accumulated only during idle phases: that measures a different quantity and can produce misleading “inference” energy. Above-idle energy may legitimately be negative if the measured power is below the reference; do not clamp it without labelling a different metric. **[Proposal]**

If no valid baseline exists, `above_idle_energy` is null with a reason. Energy during idle phases may be reported separately, but is not a substitute for the baseline.

### 6.5 Derived metrics and denominators

Let `E` be energy in joules over the same scope/window, `I` newly processed input tokens, `C` cached/reused input tokens, `O` generated output tokens, and `D` the explicitly selected token denominator. **[Proposal]**

| Metric | Formula | Required semantics |
|---|---|---|
| Prefill tokens/s | `ΔI_new / Δt` | Use newly processed tokens for the usual prefill rate; report cached tokens separately. An engine's net read-time rate may be shown separately with its own basis. |
| Generation tokens/s | `ΔO / Δt` | Wall-clock interval rate; preserve any engine-specific decode-active rate separately. |
| Input tokens/J | `I / E` | Input-only efficiency; not interchangeable with output efficiency. |
| Output tokens/J | `O / E` | Generated-token efficiency. |
| Total tokens/J | `(I + O) / E` | Only when total processed tokens are the intended denominator. |
| Joules/1,000 output tokens | `E / O * 1000` | Label output tokens; provide an input/total variant only with an explicit name. |
| kWh/million output tokens | `(E_wh / 1000) / (O / 1,000,000)` | Same energy scope and output denominator as the other report metrics. |
| Electricity cost/million tokens | `cost / (D / 1,000,000)` | `D` must be named in the API/UI; cost uses the same energy scope. |
| Wh/completed task | task-attributed energy in Wh | Only after the overlap/attribution rules below; mark estimated attribution. |
| Time to first token | `first_token_at - request_arrival_at` | Also retain queue delay and engine-reported TTFT if their start points differ. |
| Average power | `E_joules / covered_seconds` | Use covered time, not a simple average across gaps. |
| Peak power | maximum valid sample | Report the scope and quality; do not include invalid/stale values. |

For live efficiency, use a configurable window (for example 5–15 seconds) and calculate `Δenergy` and `Δtokens` over that window. Do not divide instantaneous power by instantaneous token rate and call it session efficiency. If the windows do not overlap sufficiently, return null with a coverage reason. **[Proposal]**

For fixed tariffs, cost is `energy_kwh * rate`. For time-varying tariffs, integrate each energy interval using the tariff effective at that interval; multiplying total energy by the current rate is not correct for spot pricing. **[Proposal]**

### 6.6 Overlapping requests and task attribution

Aggregate GPU/PSU sensors cannot generally provide exact energy for each request, especially when requests overlap or share GPUs. **[Proposal]**

- Session energy for a selected physical scope is the authoritative measurement.
- If exactly one request is active on a scope during an interval, that request can be associated with the interval's above-idle energy, while background/unattributed energy remains separate.
- If multiple requests overlap, never assign the full interval energy to each request. Either leave per-request energy null or allocate the shared energy once using an explicit policy.
- A reasonable initial estimated policy is interval-based allocation of above-idle energy by declared weights (for example newly processed input plus output tokens, with phase/GPU placement considered where known). Store `attribution_method`, weights, overlap count, and `estimated=true`. Include an `unattributed`/shared bucket so allocated amounts reconcile to the session total.
- For exact task-level energy, require an isolated measurement or per-request energy instrumentation. TokenWatt should not claim exact per-task energy from aggregate sensors.
- A coding-agent task is a grouping of request events. Preserve request IDs, start/end times, model generation, task ID, and overlap information; do not store prompt/response bodies by default.

This is one of the most important product decisions: **[Open]** the user must choose between estimated shared allocation and isolated-run-only exact task reporting.

### 6.7 Session lifecycle and recovery

A measurement records its start/end, selected channels/scopes, engine instances/model generations, baseline, tariff configuration, and a configuration snapshot. Start/stop is a manual API action. Finalization is transactional so a crash cannot leave a half-written report without quality metadata. **[Proposal]**

If TokenWatt restarts during a measurement, mark the session interrupted, finalize the covered portion, and require a new session for subsequent work. Do not silently join telemetry across downtime. Live monitoring can continue independently.

---

## 7. Inference engine adapter interfaces

### 7.1 Adapter contract

```go
type Adapter interface {
    ID() string
    Capabilities(context.Context) (Capabilities, error)
    Snapshot(context.Context) (InferenceSnapshot, error)
    Close() error
}

// Optional, for engines that can provide request-level events:
type RequestObserver interface {
    Observe(context.Context, func(RequestEvent) error) error
}
```

An adapter translates engine-specific APIs into the normalized model and records source semantics. It does not calculate energy or assume that every engine exposes prefill, TTFT, per-GPU placement, or request events. Capabilities drive the UI; missing capabilities produce null fields, not fabricated values. **[Proposal]**

### 7.2 Initial Basalt adapter

**[External/Proposal]** Basalt currently documents the following useful contracts:

| Basalt surface | Initial use | Caveat |
|---|---|---|
| `/health`, `/v1/models` | Availability, loaded model identity, and configuration discovery | Verify the selected release's exact response schema. |
| `/metrics` | Cumulative token/request counters, active counts, and engine state | JSON is documented and avoids adding a Prometheus parser initially; pin and fixture-test the schema. Prometheus can be added later if needed. |
| `/slots` | Current/last request and slot details | Polling can miss short requests; use cumulative counters for totals and request events for detailed attribution. |
| OpenAI/Anthropic response `usage` and timings | Optional request observer when TokenWatt observes requests it proxies or initiates | Do not persist prompt/response content; record counts and timing metadata only. |
| Engine GPU history | Optional diagnostic cross-check | NVML should normally be the canonical hardware collector; do not collect and sum both sources as independent energy. |

The adapter should configure an engine instance ID, base URL, API-key file reference, timeout, and expected Basalt version. It should record the engine process/model generation and preserve source labels. **[Proposal]**

Counter handling is critical:

1. Counters are scoped by engine instance, model generation, counter semantic, and any source labels such as slot/replica.
2. A decreasing value normally starts a new counter epoch; never calculate a negative delta. If the counter's starting value at the new epoch is not known exactly, discard that interval's delta and mark it unknown rather than assuming it started at zero.
3. A server restart or model change increments the engine generation and closes the old token interval. Do not subtract counters across generations.
4. Basalt documentation says saved totals can span previous runs. Therefore a lower value alone is not sufficient proof of a reset; use process/generation information and documented counter semantics where available, and mark uncertainty otherwise.
5. Preserve cached versus newly read prompt tokens. Basalt documentation distinguishes prompt reads from reused prefixes; using total prompt tokens for prefill throughput would overstate new prefill work.
6. Verify TTFT start-point semantics against the selected release. Preserve queue delay separately if the engine's TTFT starts after admission rather than at request arrival.

**[Open]** Before implementing the Basalt mapping, pin a specific Basalt release/build and capture sanitized fixtures for its actual `/metrics`, `/slots`, model, and request responses. The current target hardware also needs a compatibility check because current Basalt documentation requires a Blackwell main GPU, with limited older-card peer exceptions. **[External/Open]**

### 7.3 Future adapters

llama.cpp, Strata, vLLM, and other engines implement the same adapter contract. Each adapter declares which counters, rates, request events, and GPU placement it can provide. Shared measurement code remains unchanged. No adapter-specific fields should leak into the database's core metric definitions; retain them in a versioned engine-details payload for diagnostics. **[Proposal]**

Automated benchmark execution is a later phase. The adapter interface should not be designed around a benchmark scheduler now; it only needs to expose reliable telemetry and request events. **[Proposal]**

---

## 8. Database schema and data retention strategy

### 8.1 Proposed schema

Use versioned SQL migrations and foreign keys. The following is the logical schema; exact column types/constraints are an implementation detail. **[Proposal]**

| Table | Purpose and important columns |
|---|---|
| `schema_migrations` | `version`, `applied_at`; migrations run transactionally in order. |
| `devices` | Stable `id`, `kind`, `name`, `vendor`, `serial`, `pci_address`, `nvml_uuid`, `hwmon_identity`, `first_seen_at`, `last_seen_at`, `active`. |
| `power_channels` | Stable `id`, `device_id`, `source`, `scope`, `metric`, `unit`, `active`; one row per physical measurement channel. |
| `engine_instances` | Stable `id`, `adapter`, sanitized endpoint/configuration reference, `active`; secrets are not stored here. |
| `model_generations` | `id`, `engine_instance_id`, model name, quantization, `config_json`, `config_hash`, `started_at`, `ended_at`, `end_reason`. |
| `measurements` | `id`, `started_at`, `ended_at`, `status`, selected scope/configuration snapshot, baseline, `quality_json`, interruption/recovery metadata. |
| `measurement_channels` | Join measurement to selected power channels and their role; preserves the exact scope at start. |
| `power_samples` | `id`, `channel_id`, `observed_at`, `received_at`, `sequence`, `epoch`, `watts`, `quality`, `nature`; indexed by channel/time. Unique source sequence/epoch prevents duplicates. |
| `power_rollups` | `channel_id`, `bucket_start`, `bucket_seconds`, average/min/max watts, `energy_joules`, `covered_seconds`, sample count, gap/interpolation/quality metadata. |
| `inference_samples` | Engine instance/generation, observed/received time, sequence, nullable new/cached/output counters, active request counts, quality, engine details. |
| `requests` | Stable request key plus engine generation, measurement/task references, start/first-token/end times, input new/cached/output counts, TTFT/prefill/decode fields, finish reason, GPU placement, quality. |
| `tasks` | `id`, measurement, user label, start/end, quality; no prompt or response body by default. |
| `task_requests` | Join table for task/request membership. |
| `session_channel_energy` | Measurement/channel, integrated joules/Wh, covered/duration seconds, average/peak power, baseline and quality. |
| `session_scope_energy` | Measurement/scope, absolute/baseline/above-idle energy, coverage, attribution/quality; this is the report-level total. |
| `task_energy` | Optional task/channel or task/scope allocation, method, weights/overlap metadata, `estimated` quality. Null when exact attribution is unavailable. |
| `tariffs` | Currency, component, rate, `valid_from`, `valid_to`; supports fixed and time-varying local tariffs. |
| `settings` | Versioned key/value JSON for UI preferences and retention/pricing settings; never secrets. |

A measurement's selected devices and engine/model generations are stored at start, so later hardware or model changes do not rewrite old reports. Request IDs are deduplicated within engine generation, not assumed globally unique across engines. **[Proposal]**

### 8.2 Retention

A practical initial policy is: **[Proposal]**

| Data | Default retention | Reason |
|---|---|---|
| Live ring | 2 hours in memory | Recent charts and reconnects; not the durable history store. |
| Raw power/inference samples | Active measurement plus 24 hours after it stops | Enough for audit/reintegration and recent charts without indefinite growth. |
| One-minute rollups | 1 year | Long-term charts while preserving energy and coverage metadata. |
| Measurement summaries, requests, tasks | Indefinite by default, with explicit purge/export controls | Persistent measurement history is a primary requirement. |

Retention is configurable and must never delete an active measurement. Rollups must carry coverage and quality, not just average values. A future longer raw-retention option can be added without changing the API. Back up SQLite using SQLite's backup mechanism or a consistent stopped-database copy; do not copy a live WAL file as the only backup. **[Proposal]**

---

## 9. API and live telemetry transport design

### 9.1 REST API

All endpoints are versioned under `/api/v1`. **[Proposal]**

| Method and path | Purpose |
|---|---|
| `GET /health` | Process health and collector/engine status summary. |
| `GET /hardware` | Discovered devices, stable identities, capabilities, and current status. |
| `GET /engines` | Configured engine instances and model/generation state, without secrets. |
| `GET /live` | Latest normalized snapshot and per-source quality/timestamps. |
| `GET /events` | SSE live stream; immediate snapshot followed by coalesced frames. |
| `GET /history?from=&to=&bucket=` | Bounded historical power/inference queries with pagination and explicit buckets. |
| `GET /measurements` | Persistent measurement list with filters. |
| `POST /measurements` | Start a manually controlled measurement; returns its ID and selected scope/configuration. |
| `GET /measurements/{id}` | Measurement state and current/final report. |
| `POST /measurements/{id}/stop` | Finalize a measurement; idempotent/conflict behavior is documented. |
| `GET /measurements/{id}/report` | Absolute, baseline, above-idle, token, power, cost, and quality results by scope. |
| `GET /requests` and `GET /tasks` | Request/task history and overlap/attribution details. |
| `GET/PUT /settings/pricing` | Local currency/tariff configuration. |
| `GET/PUT /settings/baseline` | Idle reference configuration/calibration. |
| `GET /config` | Sanitized effective configuration and capability information. |

Use bounded time ranges and page sizes. Return standard JSON errors with a stable code and safe message; use 400 for validation, 404 for missing resources, 409 for invalid state transitions, and 503 for unavailable required telemetry. **[Proposal]**

### 9.2 SSE frames and backpressure

The stream sends an immediate `snapshot` event and then `frame` events containing a schema version, monotonically increasing event ID, receive time, source statuses, dynamic GPU/channel arrays, normalized inference state, and current measurement summary. It is a projection, not a requirement that all sources share one timestamp. **[Proposal]**

- Each client has a small bounded queue. If it falls behind, coalesce/drop intermediate live frames and send the latest state plus a resync indicator; never block collectors or other clients.
- Support `Last-Event-ID` or a simple resync handshake. If an event is unavailable, the client fetches `/live` and the required history rather than silently using a gap.
- Send heartbeat comments, use write deadlines, and remove disconnected clients.
- Persistence and measurement-critical queues are separate from browser queues. If the durable writer cannot keep up, retain what is safe in memory, mark the measurement degraded, and surface an error; never silently discard measurement-critical data.
- Collector calls have timeouts and isolated failure handling. One slow engine or disconnected PSU must not stall NVML or the HTTP server.

### 9.3 Security defaults

Bind to `127.0.0.1` by default and serve the UI same-origin without permissive CORS. Network binding requires an explicit user choice and authentication; API keys for Basalt are read from files/environment variables and never returned or logged. Do not store prompts or responses by default. **[Proposal]**

---

## 10. Frontend architecture and proposed screens

### 10.1 Structure

Use Svelte screens and reusable components with a small typed API client and Svelte stores for connection, live snapshot, selected scope, and measurement state. ECharts receives only projected, bounded series. **[Proposal]**

The UI must render dynamic device arrays keyed by stable IDs, not fixed GPU indexes. Every value has a status: valid, stale, missing, unsupported, invalid, estimated, or partial. Show an em dash plus an explanation rather than a misleading zero. Reconnects fetch a fresh snapshot before resuming charts.

Retain the prototype's dark charcoal visual language, compact monospace numbers, restrained accents, and responsive layout as a reference. Do not carry over its hard-coded hardware, model, engine, simulator state, or energy formulas. **[Repo/Proposal]**

### 10.2 Screens

| Screen | Contents |
|---|---|
| **Live overview** | Connection/source status; selectable energy scope; system/PSU and per-GPU power; prefill and generation throughput; current windowed efficiency with coverage; recent power/throughput charts; dynamic GPU cards with utilization, temperature, and VRAM; manual measurement start/stop. |
| **Measurement** | Active duration and state; absolute and above-idle energy by scope; baseline editor/calibration status; input new/cached/output counts; prefill/generation rates; TTFT; average/peak power; coverage/gaps; request/task timeline. |
| **History** | Persistent measurement list, filters for model, quantization, engine, hardware, and configuration hash; report detail and charts; export JSON/CSV when implemented. |
| **Compare** | Side-by-side selected measurements with normalized denominators and scope labels, deltas, and quality warnings. Never compare incompatible energy scopes without an explicit warning. |
| **Tasks** | Task grouping, request timeline, token counts, TTFT, overlap count, attributed energy method, and estimated/unattributed energy. |
| **Devices & settings** | Hardware identities/capabilities, engine endpoints, pricing/currency/tariffs, baseline, retention, and sanitized configuration. Simulation is a development/config option, not a hidden production data source. |

The frontend should support narrow screens and keyboard-accessible controls, but desktop-first is sufficient initially because the target is a workstation dashboard. No external font or CDN dependency is needed. **[Proposal]**

---

## 11. Testing strategy, including synthetic and deterministic measurement tests

### 11.1 Test pyramid

1. **Pure Go unit tests** for normalized types, units, identities, counter epochs, integration, baselines, formulas, attribution, retention, and API validation. Use a fake clock and scripted samples; no real sleeps or hardware.
2. **Collector contract tests** with fake NVML/hwmon readers and recorded Basalt responses. Test missing libraries, unsupported metrics, malformed values, timeouts, device removal, and duplicate/out-of-order samples.
3. **SQLite integration tests** using temporary databases: migrations, constraints, transactions, crash/restart recovery, rollups, retention, and concurrent read/write behavior.
4. **API tests** using `httptest`: start/stop conflicts, history filters, sanitized configuration, SSE reconnect, heartbeat, slow-client coalescing, and error statuses.
5. **Frontend tests** with Vitest/Testing Library and a small browser smoke suite: dynamic GPU addition/removal, stale/missing rendering, reconnect, forms, charts with mocked data, and responsive/accessibility checks.
6. **Optional real-hardware integration tests** behind explicit environment flags for NVML, the Corsair driver, and Basalt. They are not required for the default test suite.

### 11.2 Deterministic measurement cases

At minimum, cover: **[Proposal]**

- Constant power: 100 W for 10 s = 1,000 J.
- Linear ramp: 100 W to 200 W over 10 s = 1,500 J.
- Irregular sample intervals and session-boundary clipping.
- Duplicate and out-of-order samples; no double integration.
- Missing samples, long gaps, stale samples, invalid/NaN/Inf values, and device disappearance; verify uncovered time and partial status.
- Clock backwards/forwards and delayed samples; no negative integration or silent rewrite.
- Counter increase, decrease/reset, restart, model change, persisted totals, and unknown starting values.
- Cached versus new input tokens; output-only, input-only, and total-token denominators.
- Baseline subtraction, negative above-idle energy, missing baseline, and mismatched scope/coverage.
- GPU-board versus PSU-DC versus estimated-AC scopes; verify they are never added.
- Overlapping requests/tasks: allocation sums to the shared interval total, with no double counting and explicit estimated/unattributed buckets.
- Fixed and time-varying tariffs, including a tariff change in the middle of a measurement.
- Restart recovery: interrupted sessions are finalized with quality metadata and never silently continued.

### 11.3 Synthetic end-to-end scenario

Enable the synthetic collector through configuration and feed a scripted timeline containing idle, prefill, generation, concurrent requests, a counter reset, a GPU removal, and a PSU gap. Start a measurement through the API, advance a fake clock deterministically, stop it, and assert the exact integrated energy, token counts, coverage, baseline result, persisted report, and API/SSE output. Repeat after a process restart using a temporary database. **[Proposal]**

Add an accelerated soak test for long-running 1 Hz synthetic collection to measure memory, queue growth, SQLite write latency, and CPU use. Establish overhead thresholds only after measuring the real collectors; do not invent a performance target now. **[Proposal]**

---

## 12. Deployment and configuration strategy

### 12.1 Configuration

Use a validated JSON file plus environment/CLI overrides to avoid another configuration dependency. Suggested Linux defaults: **[Proposal]**

- Config: `~/.config/tokenwatt/config.json`.
- Data: `~/.local/share/tokenwatt/tokenwatt.db`.
- Listen: `127.0.0.1:8080`.
- NVML and hwmon enabled when available; simulation disabled by default.
- One engine entry with a stable ID, adapter type `basalt`, local base URL, and API-key file reference.
- Initial sampling interval 1 s, configurable gap/staleness limits, and explicit retention settings.

Example shape (values are illustrative, not hardware detection): **[Proposal]**

```json
{
  "listen": "127.0.0.1:8080",
  "data_dir": "~/.local/share/tokenwatt",
  "collectors": {
    "nvml": {"enabled": true, "interval": "1s"},
    "hwmon": {"enabled": true, "interval": "1s"},
    "simulate": {"enabled": false}
  },
  "engines": [
    {
      "id": "basalt-local",
      "type": "basalt",
      "url": "http://127.0.0.1:8080",
      "api_key_file": "~/.config/tokenwatt/basalt-key"
    }
  ],
  "measurement": {"max_gap": "3s", "live_window": "10s"},
  "retention": {"raw_hours": 24, "rollup_years": 1},
  "pricing": {"currency": "EUR", "fixed_rate_per_kwh": 0.15}
}
```

Validate unknown fields, durations, URLs, scopes, and paths at startup. Avoid hot-reloading collector topology initially; require a restart for structural changes. Pricing and display preferences can be updated through the API later. **[Proposal]**

### 12.2 Build and runtime

A release build runs the frontend build and then compiles `cmd/tokenwatt`; the resulting TokenWatt executable serves the embedded UI and API. A `tokenwatt doctor` command is useful later to report NVML, hwmon, engine, database, and permission status without starting the dashboard. **[Proposal]**

Runtime requirements are documented explicitly:

- NVIDIA driver and `libnvidia-ml.so` for NVML; absence degrades only GPU collection.
- Linux `corsair-psu` kernel driver, USB connection, and suitable hwmon permissions for the PSU; absence degrades only PSU collection.
- Basalt and its own runtime dependencies when that engine is configured; TokenWatt does not need to bundle or control the engine for basic monitoring.
- Writable data directory and readable key files with restrictive permissions.

A systemd unit, log rotation, backup instructions, and network authentication can be added as deployment documentation later; no external infrastructure is required for the initial local deployment. **[Proposal]**

---

## 13. Potential technical risks and unresolved questions

| Risk / question | Why it matters | Required investigation or decision |
|---|---|---|
| **Basalt hardware compatibility** | Current documentation requires a Blackwell main GPU and restricts older peer cards. The requested 4090 + two 5070 Ti setup may not be a supported main/peer combination. | **[Open]** Confirm exact Basalt release/build, model, GPU roles, driver, and a real smoke test before promising support. Confirm whether the prototype's 5060 Ti or the request's second 5070 Ti is correct. |
| **PSU power semantics** | HX1500i hwmon total is described as DC output; AC input is estimated, not directly measured. | **[Open]** Confirm the actual driver and whether the user wants DC energy, estimated AC energy, or a true AC meter. Do not call estimated AC “measured system power.” |
| **Headline energy scope** | GPU board, PSU output, and AC input answer different questions and cannot be summed. | **[Open]** Choose the default scope for each report and whether users may select alternatives. Recommended: show all available scopes separately and require an explicit scope for efficiency/cost. |
| **Idle baseline method** | A fixed baseline can be affected by ambient temperature, other workloads, and hardware changes. | **[Open]** Choose fixed versus pre/post calibration, minimum calibration duration, and whether baseline drift is allowed. |
| **Task attribution under overlap** | Aggregate sensors cannot exactly attribute shared energy to each request. | **[Open]** Approve estimated weighted allocation with reconciliation, or require isolated task runs for exact values. |
| **Basalt API/counter contract** | JSON schemas, counter names, cached-token semantics, TTFT start points, and persisted totals vary by release. | **[Open]** Pin a version and create sanitized contract fixtures; verify request-event availability for short requests and multi-GPU placement. |
| **Sampling and gap tolerance** | Too-fast polling can affect benchmarks; too-large gaps can invalidate energy totals. | **[Open]** Validate 1-second collection on the target and choose maximum gap/stale thresholds and partial-report policy. |
| **Hardware identity/topology changes** | GPU indices and hwmon paths can change; Basalt itself configures cards by index. | **[Open]** Verify UUID/serial availability and define behavior when indices or GPU count change during a measurement. |
| **Time synchronization** | Remote engines or clock adjustments can invalidate cross-source windows. | **[Open]** Initial scope can be local engines on one host; if remote engines are required, define clock-skew limits and resync behavior. |
| **Long-running resource use** | Per-client queues, raw samples, and SQLite writes can grow without bounds. | **[Open]** Validate queue limits, retention, disk-full behavior, and monitoring overhead with a soak test. |
| **NVML build portability** | `go-nvml` uses cgo and the driver library; a single binary still has system dependencies. | **[Open]** Confirm the selected binding/build tags and pure-Go SQLite driver during milestone 1. |
| **Network security/privacy** | A self-hosted API may be exposed beyond loopback; request metadata can be sensitive. | **[Open]** Confirm authentication requirements, allowed bind addresses, retention of request metadata, and whether any prompt data is ever permitted. |
| **Automated benchmarks** | Benchmark orchestration has different isolation and reproducibility requirements. | Keep it out of the initial implementation; revisit only after manual measurements are reliable. |

---

## 14. Incremental implementation roadmap

Each milestone has an independently testable exit criterion. **[Proposal]**

### Milestone 0 — Architecture review and decisions

Resolve the hardware/Basalt compatibility question, energy scopes, baseline method, task-attribution policy, and initial retention/security defaults. Record the chosen Basalt version and target configuration. **Exit:** reviewed decisions and a compatibility test plan; no application code required.

### Milestone 1 — Foundation and synthetic live stream

Create the Go module, configuration validation, normalized model, sample bus/ring, fake clock, deterministic simulator, and a minimal health/live API. Add unit tests for identities, timestamps, units, and synthetic samples. **Exit:** `go test ./...` passes without NVIDIA hardware and a synthetic live snapshot is available.

### Milestone 2 — Hardware collectors and discovery

Implement NVML and hwmon collectors behind interfaces, stable device/channel identities, capability reporting, hot add/remove handling, and graceful degradation. Add fake-reader contract tests and optional real-hardware smoke tests. **Exit:** synthetic tests pass with zero GPUs/PSU and fixture tests cover partial/unavailable sensors.

### Milestone 3 — Basalt adapter

Implement the pinned Basalt HTTP adapter, explicit counter mappings, engine generations, reset handling, and optional request observer. Add sanitized response fixtures and restart/model-change tests. **Exit:** normalized inference snapshots and counter deltas pass deterministic fixtures; a real Basalt smoke test is separately documented.

### Milestone 4 — Measurement core and persistence

Implement per-channel trapezoidal integration, coverage/gaps, baseline/above-idle calculations, derived metrics, session lifecycle, SQLite migrations, and measurement start/stop/report APIs. **Exit:** deterministic synthetic end-to-end tests verify exact energy and metrics, including gaps, resets, scope separation, and restart recovery.

### Milestone 5 — Embedded live frontend

Build the Svelte/TypeScript/Vite frontend and ECharts projections, embed it in Go, and connect SSE/REST. Implement dynamic GPU cards, source quality states, charts, scope selection, and measurement controls. **Exit:** frontend tests and a production-build smoke test pass with synthetic telemetry and no physical GPUs.

### Milestone 6 — History, comparison, tasks, and pricing

Add persistent history/report screens, filters, comparison, request/task grouping, the approved attribution policy, tariff intervals, rollups, retention, and export. **Exit:** database/API/frontend tests verify persistent reports, overlap reconciliation, tariff changes, and retention without deleting active data.

### Milestone 7 — Hardening and deployment

Add network authentication if needed, sanitized logging, backup/recovery documentation, `doctor`, release packaging, and optional systemd configuration. Run long synthetic soak tests and real NVML/hwmon/Basalt validation. **Exit:** documented single-executable deployment works with missing sensors and the target hardware has a verified compatibility report.

### Milestone 8 — Automated benchmarks (later phase)

Only after manual measurement is trusted, add benchmark definitions, isolation/reproducibility controls, scheduled execution, and comparative reports. **Exit:** each benchmark produces a persistent measurement with explicit configuration, quality, and energy-scope metadata.
