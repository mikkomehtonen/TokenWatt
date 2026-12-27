// Package config loads and validates TokenWatt's application configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"time"
)

// Config is the complete application configuration.
type Config struct {
	Listen     string     `json:"listen"`
	Collectors Collectors `json:"collectors"`
}

// Collectors contains the implemented synthetic and hardware collectors.
type Collectors struct {
	Synthetic Synthetic `json:"synthetic"`
	NVML      Hardware  `json:"nvml"`
	HWMon     HWMon     `json:"hwmon"`
}

// Hardware configures a real hardware collector. Hardware collection is
// independent of the explicitly enabled synthetic collector.
type Hardware struct {
	Enabled          bool     `json:"enabled"`
	Interval         Duration `json:"interval"`
	DiscoveryTimeout Duration `json:"discovery_timeout"`
	PollTimeout      Duration `json:"poll_timeout"`
}

// HWMon configures Linux hwmon discovery. SysfsRoot is injectable for tests;
// production uses /sys/class/hwmon by default.
type HWMon struct {
	Hardware
	SysfsRoot string `json:"sysfs_root"`
}

// Synthetic configures the explicitly enabled backend simulator.
type Synthetic struct {
	Enabled  bool          `json:"enabled"`
	GPUCount int           `json:"gpu_count"`
	Interval Duration      `json:"interval"`
	Script   []ScriptEvent `json:"script,omitempty"`
}

// Duration is a JSON duration such as "1s" or "500ms".
type Duration struct {
	time.Duration
}

// UnmarshalJSON decodes a duration string.
func (d *Duration) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return fmt.Errorf("duration must be a string: %w", err)
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", value, err)
	}
	d.Duration = parsed
	return nil
}

// MarshalJSON encodes a duration string.
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.String())
}

// ScriptEvent changes synthetic telemetry at a zero-based collection tick.
type ScriptEvent struct {
	At     uint64 `json:"at"`
	Action string `json:"action"`
	Metric string `json:"metric,omitempty"`
	Status string `json:"status,omitempty"`
}

// Default returns configuration defaults. Synthetic telemetry is opt-in and
// uses one generic simulated GPU when enabled without an explicit count.
func Default() Config {
	return Config{
		Listen: "127.0.0.1:8080",
		Collectors: Collectors{
			Synthetic: Synthetic{
				Enabled:  false,
				GPUCount: 1,
				Interval: Duration{Duration: time.Second},
			},
			NVML: Hardware{
				Enabled:          true,
				Interval:         Duration{Duration: time.Second},
				DiscoveryTimeout: Duration{Duration: 2 * time.Second},
				PollTimeout:      Duration{Duration: 5 * time.Second},
			},
			HWMon: HWMon{
				Hardware: Hardware{
					Enabled:          true,
					Interval:         Duration{Duration: time.Second},
					DiscoveryTimeout: Duration{Duration: 2 * time.Second},
					PollTimeout:      Duration{Duration: 5 * time.Second},
				},
				SysfsRoot: "/sys/class/hwmon",
			},
		},
	}
}

// Load reads a strict JSON configuration file. An empty path returns defaults.
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		if err := cfg.Validate(); err != nil {
			return Config{}, err
		}
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config %q: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, fmt.Errorf("decode config %q: multiple JSON values", path)
		}
		return Config{}, fmt.Errorf("decode config %q: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid config %q: %w", path, err)
	}
	return cfg, nil
}

// Validate rejects unsafe or ambiguous configuration with field-specific errors.
func (c Config) Validate() error {
	if err := validateListen(c.Listen); err != nil {
		return err
	}
	if err := validateSynthetic(c.Collectors.Synthetic); err != nil {
		return err
	}
	if err := validateHardware("nvml", c.Collectors.NVML); err != nil {
		return err
	}
	if err := validateHardware("hwmon", c.Collectors.HWMon.Hardware); err != nil {
		return err
	}
	if c.Collectors.HWMon.SysfsRoot == "" {
		return errors.New("collectors.hwmon.sysfs_root cannot be empty")
	}
	return validateScript(c.Collectors.Synthetic.Script)
}

func validateSynthetic(synthetic Synthetic) error {
	if synthetic.Interval.Duration <= 0 {
		return errors.New("collectors.synthetic.interval must be greater than zero")
	}
	if synthetic.GPUCount < 0 {
		return errors.New("collectors.synthetic.gpu_count cannot be negative")
	}
	return nil
}

func validateHardware(name string, hardware Hardware) error {
	if hardware.Interval.Duration <= 0 {
		return fmt.Errorf("collectors.%s.interval must be greater than zero", name)
	}
	if hardware.DiscoveryTimeout.Duration <= 0 {
		return fmt.Errorf("collectors.%s.discovery_timeout must be greater than zero", name)
	}
	if hardware.PollTimeout.Duration <= 0 {
		return fmt.Errorf("collectors.%s.poll_timeout must be greater than zero", name)
	}
	return nil
}

func validateScript(script []ScriptEvent) error {
	var previousAt uint64
	for i, event := range script {
		if i > 0 && event.At <= previousAt {
			return fmt.Errorf("collectors.synthetic.script[%d].at must be greater than the previous event", i)
		}
		if err := validateScriptEvent(event, i); err != nil {
			return err
		}
		previousAt = event.At
	}
	return nil
}

func validateScriptEvent(event ScriptEvent, index int) error {
	switch event.Action {
	case "metric_status":
		if !validMetric(event.Metric) {
			return fmt.Errorf("collectors.synthetic.script[%d].metric is invalid", index)
		}
		if !validStatus(event.Status) {
			return fmt.Errorf("collectors.synthetic.script[%d].status is invalid", index)
		}
	case "remove_last_gpu", "restore_gpus":
		if event.Metric != "" || event.Status != "" {
			return fmt.Errorf("collectors.synthetic.script[%d] does not accept metric or status", index)
		}
	default:
		return fmt.Errorf("collectors.synthetic.script[%d].action %q is invalid", index, event.Action)
	}
	return nil
}

func validateListen(listen string) error {
	host, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("listen must be a host:port loopback address: %w", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("listen port must be between 1 and 65535")
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("listen host must be loopback; non-loopback binding requires authentication")
	}
	return nil
}

func validMetric(metric string) bool {
	switch metric {
	case "power", "utilization", "temperature", "memory":
		return true
	default:
		return false
	}
}

func validStatus(status string) bool {
	switch status {
	case "valid", "stale", "missing", "unsupported", "invalid":
		return true
	default:
		return false
	}
}
