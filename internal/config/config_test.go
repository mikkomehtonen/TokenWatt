package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultConfiguration(t *testing.T) {
	cfg := Default()
	if cfg.Listen != "127.0.0.1:8080" {
		t.Fatalf("default listen = %q", cfg.Listen)
	}
	if cfg.Collectors.Synthetic.Enabled {
		t.Fatal("synthetic telemetry must be opt-in")
	}
	if cfg.Collectors.Synthetic.Interval.Duration != time.Second {
		t.Fatalf("default interval = %v", cfg.Collectors.Synthetic.Interval.Duration)
	}
	if !cfg.Collectors.NVML.Enabled || !cfg.Collectors.HWMon.Enabled {
		t.Fatal("real hardware collectors should be enabled independently by default")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("defaults are invalid: %v", err)
	}
}

func TestLoadConfigurationAndExplicitZeroGPUs(t *testing.T) {
	path := writeConfig(t, `{
		"listen": "127.0.0.1:8081",
		"collectors": {"synthetic": {"enabled": true, "gpu_count": 0, "interval": "250ms"}}
	}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Collectors.Synthetic.GPUCount != 0 || cfg.Collectors.Synthetic.Interval.Duration != 250*time.Millisecond {
		t.Fatalf("loaded synthetic config = %+v", cfg.Collectors.Synthetic)
	}
}

func TestLoadHardwareConfiguration(t *testing.T) {
	path := writeConfig(t, `{
		"collectors": {
			"nvml": {"enabled": false, "interval": "250ms", "discovery_timeout": "1s", "poll_timeout": "2s"},
			"hwmon": {"enabled": false, "sysfs_root": "/fake/hwmon"}
		}
	}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Collectors.NVML.Enabled || cfg.Collectors.NVML.Interval.Duration != 250*time.Millisecond || cfg.Collectors.NVML.PollTimeout.Duration != 2*time.Second {
		t.Fatalf("NVML config = %+v", cfg.Collectors.NVML)
	}
	if cfg.Collectors.HWMon.Enabled || cfg.Collectors.HWMon.SysfsRoot != "/fake/hwmon" || cfg.Collectors.HWMon.DiscoveryTimeout.Duration != 2*time.Second {
		t.Fatalf("hwmon config = %+v", cfg.Collectors.HWMon)
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "unknown field", content: `{"listen":"127.0.0.1:8080","unknown":true}`, want: "unknown field"},
		{name: "non loopback", content: `{"listen":"0.0.0.0:8080"}`, want: "loopback"},
		{name: "bad port", content: `{"listen":"127.0.0.1:0"}`, want: "port"},
		{name: "bad interval", content: `{"collectors":{"synthetic":{"interval":"0s"}}}`, want: "interval"},
		{name: "negative GPUs", content: `{"collectors":{"synthetic":{"gpu_count":-1}}}`, want: "gpu_count"},
		{name: "bad script action", content: `{"collectors":{"synthetic":{"script":[{"at":0,"action":"unknown"}]}}}`, want: "action"},
		{name: "bad script status", content: `{"collectors":{"synthetic":{"script":[{"at":0,"action":"metric_status","metric":"power","status":"zero"}]}}}`, want: "status"},
		{name: "multiple values", content: `{} {}`, want: "multiple JSON values"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, test.content))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Load() error = %v, want containing %q", err, test.want)
			}
		})
	}
}

func TestScriptOrderingIsValidated(t *testing.T) {
	cfg := Default()
	cfg.Collectors.Synthetic.Script = []ScriptEvent{{At: 2, Action: "restore_gpus"}, {At: 2, Action: "restore_gpus"}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "greater") {
		t.Fatalf("Validate() error = %v", err)
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
