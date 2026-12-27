package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenwatt/internal/doctor"
)

func TestDoctorJSONAndHumanOutputWithoutHardware(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := `{
		"listen": "127.0.0.1:8080",
		"collectors": {
			"synthetic": {"enabled": false},
			"nvml": {"enabled": false},
			"hwmon": {"enabled": false}
		}
	}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var jsonOutput bytes.Buffer
	var stderr bytes.Buffer
	if err := runArgs([]string{"-config", path, "doctor", "-json"}, &jsonOutput, &stderr); err != nil {
		t.Fatal(err)
	}
	var report doctor.Report
	if err := json.Unmarshal(jsonOutput.Bytes(), &report); err != nil {
		t.Fatalf("doctor JSON = %s: %v", jsonOutput.String(), err)
	}
	if report.SchemaVersion != 1 || report.Status != "ok" || len(report.Sources) != 0 {
		t.Fatalf("doctor report = %+v", report)
	}

	var humanOutput bytes.Buffer
	if err := runArgs([]string{"doctor", "-config", path}, &humanOutput, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(humanOutput.String(), "TokenWatt doctor: ok") || !strings.Contains(humanOutput.String(), "No collectors are enabled") {
		t.Fatalf("human output = %s", humanOutput.String())
	}
}

func TestDoctorRejectsUnexpectedArguments(t *testing.T) {
	var output bytes.Buffer
	if err := runArgs([]string{"doctor", "unexpected"}, &output, &output); err == nil {
		t.Fatal("unexpected doctor argument was accepted")
	}
}
