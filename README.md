# TokenWatt

TokenWatt is a local, hardware-independent monitoring application for LLM inference. This repository implements **Milestone 1** and **Milestone 2A**: a Go backend, strict configuration, normalized telemetry, bounded live state, deterministic synthetic telemetry, real NVIDIA NVML and Linux Corsair PSU collectors, a diagnostic CLI, and a minimal REST/SSE API. An initial **Milestone 2B** target-hardware validation has also been reported; see the validation notes below.

The default development environment does not provide physical hardware, so fake-backend and fake-filesystem tests do not constitute hardware validation. The initial target run discovered all three NVIDIA GPUs, 42 valid GPU telemetry metrics, and cumulative energy counters, and confirmed idle energy-counter deltas against board power over 60 seconds. It also discovered the Corsair HX1500i with 14 valid telemetry samples. The PSU had no device serial, so its identity now uses the documented host-local USB topology fallback rather than the degraded hwmon-index identity. Full M2B verification remains open.

The existing `index.html` and `docs/UI_PROTO_SPEC.md` are preserved as visual references; there is no production frontend yet.

## Current status

Implemented:

- Go application lifecycle, context cancellation, and graceful shutdown.
- Strict JSON configuration with loopback-only binding and independent collector switches.
- Hardware-independent normalized device, channel, metric, unit, power-scope, timestamp, sequence, epoch, identity-quality, capability, and counter metadata.
- Real and deterministic manual clocks.
- Collector lifecycle, dynamic discovery, partial-discovery degradation, bounded live history, latest-state projection, and nonblocking fan-out.
- Explicitly enabled synthetic GPU telemetry with scripted metric states and device removal/restoration.
- **M2A NVML collector:** runtime-loaded NVML through `purego`, dynamic heterogeneous GPU discovery, UUID-preferred identities, live metrics, optional capabilities, and cumulative energy readings when supported. It does not invoke `nvidia-smi` and does not require NVIDIA headers or CGO at build time.
- **M2A hwmon collector:** dynamic Linux driver/device discovery for supported Corsair PSUs, serial-preferred stable USB identities with host-local topology fallback, per-channel errors, DC output/rail output/voltage units, and explicit unavailability of AC input power.
- `tokenwatt doctor` with human-readable and JSON reports.
- `GET /api/v1/health`, `/hardware`, `/live`, and `/events` (SSE), including real-hardware metadata and energy counter fields.

Not implemented: Basalt or other inference adapters, energy integration or efficiency calculations, baseline calibration, measurement sessions, SQLite, production frontend, pricing, task attribution, authentication for non-loopback binding, and automated benchmarks. Integrated-power fallback is also later measurement-core work, not part of M2A.

## Prerequisites

- Go 1.26.12 or newer.
- GNU Make, curl, and a POSIX-compatible shell for the development targets.
- A C compiler such as GCC or Clang when using the race detector with CGO enabled.
- No NVIDIA hardware, NVIDIA driver, Corsair PSU, or inference engine is needed for the default tests or synthetic run.
- NVML collection uses Linux AMD64/ARM64 and the runtime NVIDIA driver library `libnvidia-ml.so.1` or `libnvidia-ml.so`. Missing libraries/drivers degrade only the NVML source. The hwmon collector uses Linux sysfs and appropriate read permissions.
- The synthetic server binds to loopback only. Basalt, when a future adapter is added, is separate and uses `http://127.0.0.1:1234`; TokenWatt uses port 8080 in the example.

The initial development-tool installation and vulnerability checks require an internet connection. Pinned tools are installed in the ignored `.bin/` directory without adding dependencies to the application module.

## Build and run

From the repository root:

```sh
go build ./cmd/tokenwatt
./tokenwatt
```

With no `-config` argument, TokenWatt uses defaults: NVML and hwmon collection are enabled independently, while synthetic telemetry is **disabled**. On a machine without supported hardware, the HTTP server still starts and reports those sources as unavailable/degraded.

To run the deterministic synthetic example:

```sh
./tokenwatt -config configs/synthetic.json
```

Or without building a separate binary:

```sh
go run ./cmd/tokenwatt -config configs/synthetic.json
```

The example explicitly disables NVML and hwmon, simulates three generic GPUs at one-second intervals, and includes a script that temporarily marks power missing, removes one GPU, and restores it with a new epoch. The count and identities are simulation configuration, not hardware detection. Synthetic telemetry is never silently substituted for failed real measurements.

Hardware collection can also be configured independently in JSON:

```json
{
  "listen": "127.0.0.1:8080",
  "collectors": {
    "synthetic": {"enabled": false},
    "nvml": {
      "enabled": true,
      "interval": "1s",
      "discovery_timeout": "2s",
      "poll_timeout": "5s"
    },
    "hwmon": {
      "enabled": true,
      "interval": "1s",
      "discovery_timeout": "2s",
      "poll_timeout": "5s",
      "sysfs_root": "/sys/class/hwmon"
    }
  }
}
```

## Diagnose hardware

Run a one-pass diagnostic without starting the HTTP server:

```sh
./tokenwatt doctor
./tokenwatt doctor -json
./tokenwatt doctor -config /path/to/config.json -json
```

The global configuration form `./tokenwatt -config /path/to/config.json doctor -json` is also accepted. The report includes source status, discovered devices, normalized samples, capabilities, and local errors. Device identity quality and any identity reason are included in JSON and human output; topology identities are explicitly labelled as host-local. Discovery and polling have separate timeout budgets, polling is attempted after discovery failure, and collectors are closed before the command exits. A completed report is informational and exits successfully even when optional hardware is unavailable; configuration and output errors fail the command.

NVML energy values are exposed in watt-hours with a counter epoch. A counter decrease or a query gap starts a new epoch instead of joining readings across an unknown interval. Actual NVML energy support, reset behavior, resolution, and driver-reload semantics remain M2B checks.

The Corsair hwmon mapping is deliberately narrow:

- `power1_input` → total PSU DC output (`psu_dc_output`);
- `power2_input`–`power4_input` → individual rail outputs (`psu_rail_output`);
- `in0_input` → AC input voltage;
- AC input power → unavailable, because this collector neither measures nor estimates it.

When a PSU exposes valid USB vendor/product IDs but no device serial, the collector uses `hwmon:usb:<PCI-controller>:<USB-devpath>:<vendor>:<product>` with `identity_quality: topology` and `identity_method: usb_topology`. For example, a PSU at PCI controller `0000:00:14.0`, USB devpath `12.2`, vendor `1b1c`, and product `1c1f` receives `hwmon:usb:0000:00:14.0:12.2:1b1c:1c1f`. The identity excludes hwmon indices, USB device numbers, bus enumeration numbers, and HID instance suffixes. It distinguishes identical devices on different ports, but is **host-local** and cannot guarantee physical identity after port changes, hardware migration, or device replacement. Serial-based identities remain preferred and stable; incomplete identities retain the degraded fallback.

## Inspect the API

While the synthetic example is running:

```sh
curl -s http://127.0.0.1:8080/api/v1/health
curl -s http://127.0.0.1:8080/api/v1/hardware
curl -s http://127.0.0.1:8080/api/v1/live
curl -N http://127.0.0.1:8080/api/v1/events
```

`make smoke` performs these checks automatically with a temporary accelerated configuration; port 8080 must be free.

All successful responses have `schema_version: 1` and a `synthetic` label when synthetic sources are present. Live samples include observed/received timestamps, sequence/epoch, units, power scopes, status, measurement nature, and energy counter metadata where applicable. Missing, invalid, and unsupported values have `"value": null`, not zero. SSE starts with a `snapshot` event and then sends `frame` events. A slow consumer can receive a `resync_required` frame; fetch `/api/v1/live` to resynchronize.

Stop the process with Ctrl-C or SIGTERM for graceful shutdown.

## Tests and validation

```sh
make setup       # Install pinned tools and enable the pre-commit hook.
make fmt         # Format Go code and organize imports.
make check-fast  # Formatting, lint, vet, and race-enabled tests.
make check       # Full local/CI gate, including vulnerability checks and synthetic smoke.
make smoke       # Build and exercise the real synthetic application, REST, SSE, and shutdown.
make coverage    # Write coverage/coverage.out and print per-function coverage.
```

Run `make help` for all commands. `make test` uses the race detector, randomized test order, and disables test-result caching. `make tidy-check` verifies module files, while `make verify` checks downloaded module integrity. `make build` writes `bin/tokenwatt`.

The default tests use fake/manual clocks, fake NVML backends, fake sysfs filesystems, and synthetic data. They do not require physical hardware or real-time sleeps. See `docs/architecture.md` for the complete architecture, measurement-correctness rules, retention policy, open verification items, and roadmap.

### Optional M2B physical-hardware tests

The hardware integration tests are excluded by default. Enable both the build tag and explicit environment opt-in:

```sh
TOKENWATT_REAL_HARDWARE=1 go test -tags=hardware ./internal/telemetry/nvml -run TestRealNVMLHardware -v
TOKENWATT_REAL_HARDWARE=1 go test -tags=hardware ./internal/telemetry/hwmon -run TestRealHWMonHardware -v
```

Without the environment variable, the hardware-tagged tests skip. These tests check actual discovery and normalized samples; they do not by themselves prove energy reset behavior or integrated-power agreement.

### M2B manual validation procedure

On the target machine with the NVIDIA GPUs and Corsair PSU, build and capture a diagnostic report:

```sh
make build
mkdir -p /tmp/opencode
./bin/tokenwatt doctor -json > /tmp/opencode/tokenwatt-doctor.json
python3 -m json.tool /tmp/opencode/tokenwatt-doctor.json
```

Start the server and capture the API projections:

```sh
./bin/tokenwatt > /tmp/opencode/tokenwatt-server.log 2>&1 &
server_pid=$!
sleep 2
curl -fsS http://127.0.0.1:8080/api/v1/health > /tmp/opencode/tokenwatt-health.json
curl -fsS http://127.0.0.1:8080/api/v1/hardware > /tmp/opencode/tokenwatt-hardware.json
curl -fsS http://127.0.0.1:8080/api/v1/live > /tmp/opencode/tokenwatt-live.json
python3 -m json.tool /tmp/opencode/tokenwatt-health.json
python3 -m json.tool /tmp/opencode/tokenwatt-hardware.json
python3 -m json.tool /tmp/opencode/tokenwatt-live.json
kill -TERM "$server_pid"
wait "$server_pid"
```

Compare nearby NVML readings with an independent tool (the collector itself never shells out to it):

```sh
nvidia-smi --query-gpu=index,uuid,name,power.draw,temperature.gpu,utilization.gpu,memory.used --format=csv,noheader
nvidia-smi --query-gpu=uuid,power.limit --format=csv,noheader
```

For the PSU, record `sensors` output and the actual sysfs attributes discovered under `/sys/class/hwmon`, then compare DC output, rail outputs, and AC input voltage with `tokenwatt-live.json`. Do not infer AC input power from voltage or assume a fixed efficiency. Record driver versions, GPU/PSU identities, any unsupported metrics, energy-counter behavior across a driver reload if safely testable, and independent-tool timestamps in the M2B report.

No physical-hardware results are claimed in this repository's default validation.

## Development tooling

The lint configuration enables staticcheck, errcheck, errorlint, govet, ineffassign, misspell, unused, and complexity/function-size checks. It also checks test code. Tool versions are pinned in `Makefile`; after changing a version, run `make tools` and then `make check`.

`make setup` or `make hooks` sets the repository's local `core.hooksPath` to `.githooks/`. The pre-commit hook runs `make check-fast` against a temporary copy of the staged content, so unstaged and untracked files do not affect the result. GitHub Actions runs the full `make check` gate on pushes and pull requests, and Dependabot proposes weekly Go module and GitHub Actions updates.
