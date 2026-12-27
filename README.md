# TokenWatt

TokenWatt is a local, hardware-independent monitoring application for LLM inference. This repository currently implements **Milestone 1: Foundation and synthetic live stream**. It provides a small Go backend, strict configuration, normalized telemetry, bounded live state, a deterministic backend simulator, and a minimal REST/SSE API.

The existing `index.html` and `docs/UI_PROTO_SPEC.md` are preserved as visual references; there is no production frontend yet.

## Current status

Implemented:

- Go application lifecycle, context cancellation, and graceful shutdown.
- Strict JSON configuration with loopback-only binding.
- Hardware-independent normalized device, channel, metric, unit, scope, timestamp, sequence, epoch, and quality types.
- Real and deterministic manual clocks.
- Collector lifecycle, dynamic discovery, collector-error degradation, bounded live history, latest-state projection, and nonblocking fan-out.
- Explicitly enabled synthetic GPU telemetry with scripted metric states and device removal/restoration.
- `GET /api/v1/health`, `/hardware`, `/live`, and `/events` (SSE).

Not implemented (Milestone 2 and later): real NVML/hwmon collectors, Basalt or other inference adapters, energy integration, baseline calibration, measurement sessions, SQLite, production frontend, pricing, task attribution, authentication for non-loopback binding, and automated benchmarks.

## Prerequisites

- Go 1.26.12 or newer.
- GNU Make, curl, and a POSIX-compatible shell for the development targets.
- A C compiler such as GCC or Clang when using the race detector with CGO enabled.
- No NVIDIA hardware, NVIDIA driver, Corsair PSU, or inference engine is needed for the default tests or synthetic run.
- The synthetic server binds to loopback only. Basalt, when used in a future adapter, is separate and uses `http://127.0.0.1:1234`; TokenWatt uses port 8080 in the example.

The initial development-tool installation and vulnerability checks require an internet connection. Pinned tools are installed in the ignored `.bin/` directory without adding dependencies to the application module.

## Build and run

From the repository root:

```sh
go build ./cmd/tokenwatt
./tokenwatt -config configs/synthetic.json
```

You can also run without building a separate binary:

```sh
go run ./cmd/tokenwatt -config configs/synthetic.json
```

With no `-config` argument, TokenWatt uses defaults and does **not** enable synthetic telemetry. Synthetic collection must be explicitly enabled in JSON; it never silently substitutes for real hardware.

The example listens on `127.0.0.1:8080`, simulates three generic GPUs at one-second intervals, and includes a script that temporarily marks power missing, removes one GPU, and restores it with a new epoch. The count and identities are simulation configuration, not hardware detection.

## Inspect the API

While the example is running:

```sh
curl -s http://127.0.0.1:8080/api/v1/health
curl -s http://127.0.0.1:8080/api/v1/hardware
curl -s http://127.0.0.1:8080/api/v1/live
curl -N http://127.0.0.1:8080/api/v1/events
```

`make smoke` performs these checks automatically with a temporary accelerated configuration; port 8080 must be free.

All successful responses have `schema_version: 1` and a `synthetic` label when synthetic sources are present. Live samples include observed/received timestamps, sequence/epoch, units, power scopes, status, and measurement nature. Missing, invalid, and unsupported values have `"value": null`, not zero. SSE starts with a `snapshot` event and then sends `frame` events. A slow consumer can receive a `resync_required` frame; fetch `/api/v1/live` to resynchronize.

Stop the process with Ctrl-C or SIGTERM for graceful shutdown.

## Tests and validation

```sh
make setup       # Install pinned tools and enable the pre-commit hook.
make fmt         # Format Go code and organize imports.
make check-fast  # Formatting, lint, vet, and race-enabled tests.
make check       # The full local and CI gate, including vulnerability checks and the synthetic smoke test.
make smoke       # Build and exercise the real synthetic application, REST, SSE, and graceful shutdown.
make coverage    # Write coverage/coverage.out and print per-function coverage.
```

Run `make help` for all commands. `make test` uses the race detector, randomized test order, and disables test-result caching. `make tidy-check` verifies that module files are up to date, while `make verify` checks downloaded module integrity. `make build` writes `bin/tokenwatt`.

The lint configuration enables staticcheck, errcheck, errorlint, govet, ineffassign, misspell, unused, and complexity/function-size checks. It also checks test code. Tool versions are pinned in `Makefile`; after changing a version, run `make tools` and then `make check`.

`make setup` or `make hooks` sets the repository's local `core.hooksPath` to `.githooks/`. The pre-commit hook runs `make check-fast` against a temporary copy of the staged content, so unstaged and untracked files do not affect the result. GitHub Actions runs the full `make check` gate on pushes and pull requests, and Dependabot proposes weekly Go module and GitHub Actions updates.

The tests use synthetic data and injected/manual clocks; they do not require physical hardware or real-time sleeps. See `docs/architecture.md` for the approved architecture, measurement-correctness rules, retention policy, open hardware/API verification items, and later roadmap.
