**Project name:** TokenWatt

**Goal:** Help an AI enthusiast understand how efficiently their multi-GPU workstation runs local language models, including energy consumed per generated token and the actual electricity cost of each inference session.

### Hardware configuration

The workstation contains:
- NVIDIA RTX 4090 24 GB
- NVIDIA RTX 5070 Ti 16 GB
- NVIDIA RTX 5060 Ti 16 GB
- Intel Core i7-13700KF
- 96 GB DDR5 RAM
- Corsair HX1500i PSU with whole-system power monitoring

The dashboard should visualize both individual GPU power consumption and total system power consumption.

### Main dashboard

Design a polished dark-mode interface with a sophisticated technical aesthetic, inspired by professional observability platforms and modern financial analytics tools.

At the top, display six prominent live metrics:

1. **System Power** — current total power consumption in watts.
2. **Generation Speed** — current generated tokens per second.
3. **Energy Efficiency** — joules consumed per generated token.
4. **Session Energy** — total energy consumed during the current session in Wh.
5. **Session Cost** — electricity cost in euros.
6. **Cost per Million Tokens** — estimated electricity cost per million generated tokens.

### Main visualization

Create a large, beautiful time-series chart showing:

- Total system power consumption (W)
- Individual GPU power consumption (W)
- Token generation throughput (tokens/s)
- Distinct inference phases: idle, prompt processing, and token generation

Use a dual-axis chart or clearly separated aligned charts so that power and throughput are easy to compare.

Provide time-range controls: 1 minute, 5 minutes, 15 minutes, 1 hour, and entire session.

### GPU monitoring

Show three GPU cards, each displaying:

- GPU name
- Current power consumption
- Utilization percentage
- VRAM usage
- Temperature
- Power consumption history as a small sparkline

Make the cards visually distinct while maintaining a consistent design system.

### Session analytics

Include a session summary showing:

- Model name: Qwen3.8-Flash-Next IQ3_S
- Inference engine: Strata
- Session duration
- Prompt tokens processed
- Generated tokens
- Average generation speed
- Total energy consumption
- Energy per generated token
- Total electricity cost

Include a comparison between idle power and active inference power. Clearly distinguish total system energy from incremental energy attributable to inference.

### Electricity pricing

Provide an electricity price configuration panel:

- Electricity price in €/kWh
- Grid transfer fee in €/kWh
- Electricity tax in €/kWh
- Optional fixed pricing or hourly spot pricing
- Estimated cost based on actual measured energy consumption

Use €0.15/kWh as the initial combined electricity price.

### Visual design requirements

- Dark charcoal background with subtle depth and gradients
- Excellent typography and information hierarchy
- Elegant charts with restrained, meaningful accent colors
- Crisp, compact numerical displays
- Subtle animations and hover interactions
- Responsive desktop-first layout
- Premium, technical, data-driven appearance
- Avoid excessive neon, clutter, and generic admin-dashboard styling

### Demonstration data

Populate the dashboard with realistic simulated live data:

- Idle system power: approximately 90 W
- Active inference power: 500–600 W
- Occasional power drops to approximately 180 W
- Generation throughput: approximately 120–140 tokens/s
- Electricity price: €0.15/kWh

Ensure the displayed metrics are mathematically consistent. Compute energy by integrating power over time, and calculate joules per token from measured energy and generated token counts.

### Implementation

Create a complete, self-contained HTML document with embedded CSS and JavaScript.

Use realistic simulated data, but structure the implementation so that real measurements can replace the simulator later.

Make the dashboard functional:
- Simulated live updates
- Interactive charts
- Working time-range selection
- Working electricity price controls
- Session reset functionality
- Responsive layout

Do not create a static mockup. Build a usable, interactive prototype.

Return only the complete HTML document.
