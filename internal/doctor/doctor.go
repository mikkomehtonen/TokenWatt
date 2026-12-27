// Package doctor implements one-pass, read-only hardware diagnostics.
package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"tokenwatt/internal/model"
	"tokenwatt/internal/telemetry"
)

const schemaVersion = 1

// Report is the JSON-serializable result of one diagnostic collection pass.
type Report struct {
	SchemaVersion int            `json:"schema_version"`
	Status        string         `json:"status"`
	Synthetic     bool           `json:"synthetic"`
	Sources       []SourceReport `json:"sources"`
	Errors        []string       `json:"errors,omitempty"`
}

// SourceReport contains the discovered devices and normalized samples from one
// source. Errors are local diagnostic details and are not used by the HTTP API.
type SourceReport struct {
	Source          model.Source       `json:"source"`
	Synthetic       bool               `json:"synthetic"`
	Status          string             `json:"status"`
	Devices         []model.Device     `json:"devices"`
	Samples         []model.Sample     `json:"samples"`
	Capabilities    []model.Capability `json:"capabilities,omitempty"`
	Details         map[string]any     `json:"details,omitempty"`
	Errors          []string           `json:"errors,omitempty"`
	DiscoveryFailed bool               `json:"discovery_failed"`
	PollFailed      bool               `json:"poll_failed"`
}

type diagnosticReporter interface {
	DiagnosticDetails() (map[string]any, []error)
}

// Run performs discovery and one poll for each collector, then closes all
// collectors. Discovery and polling have independent timeout budgets. A failed
// discovery does not prevent the polling attempt.
func Run(ctx context.Context, collectors []telemetry.Collector) Report {
	report := Report{SchemaVersion: schemaVersion, Status: "ok", Sources: make([]SourceReport, 0, len(collectors))}
	for _, collector := range collectors {
		if collector == nil {
			report.Errors = append(report.Errors, "nil collector")
			continue
		}
		sourceReport := collect(ctx, collector)
		report.Synthetic = report.Synthetic || sourceReport.Synthetic
		report.Sources = append(report.Sources, sourceReport)
	}
	for _, collector := range collectors {
		if collector == nil {
			continue
		}
		if err := collector.Close(); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("close %s: %v", collector.Source().ID, err))
		}
	}
	report.Status = overallStatus(report)
	return report
}

func collect(ctx context.Context, collector telemetry.Collector) SourceReport {
	result := SourceReport{
		Source: collector.Source(), Synthetic: collector.Source().Type == model.SourceTypeSynthetic,
		Devices: []model.Device{}, Samples: []model.Sample{},
	}
	discoveryContext, cancelDiscovery := context.WithTimeout(ctx, timeoutFor(collector, true))
	devices, discoveryErr := collector.Discover(discoveryContext)
	cancelDiscovery()
	pollContext, cancelPoll := context.WithTimeout(ctx, timeoutFor(collector, false))
	samples, pollErr := collector.Poll(pollContext)
	cancelPoll()
	result.DiscoveryFailed = discoveryErr != nil
	result.PollFailed = pollErr != nil
	if discoveryErr != nil {
		result.Errors = append(result.Errors, "discovery: "+discoveryErr.Error())
	}
	if pollErr != nil {
		result.Errors = append(result.Errors, "poll: "+pollErr.Error())
	}
	for _, device := range devices {
		if err := device.Validate(); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("device %s: %v", device.ID, err))
			continue
		}
		result.Devices = append(result.Devices, device)
	}
	for _, sample := range samples {
		sample = sample.Normalize()
		if err := sample.Validate(); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("sample %s: %v", sample.Channel.ID, err))
			continue
		}
		result.Samples = append(result.Samples, sample)
	}
	if reporter, ok := collector.(telemetry.CapabilityReporter); ok {
		result.Capabilities = reporter.Capabilities()
	}
	result.Status = sourceStatus(result, discoveryErr, pollErr)
	if reporter, ok := collector.(diagnosticReporter); ok {
		details, diagnosticErrors := reporter.DiagnosticDetails()
		result.Details = details
		for _, err := range diagnosticErrors {
			if err != nil {
				result.Errors = append(result.Errors, err.Error())
			}
		}
	}
	return result
}

func timeoutFor(collector telemetry.Collector, discovery bool) time.Duration {
	if timed, ok := collector.(telemetry.TimeoutCollector); ok {
		candidate := timed.PollTimeout()
		if discovery {
			candidate = timed.DiscoveryTimeout()
		}
		if candidate > 0 {
			return candidate
		}
	}
	return collector.Interval()
}

func sourceStatus(result SourceReport, discoveryErr, pollErr error) string {
	if pollErr != nil {
		return string(model.SourceUnavailable)
	}
	if discoveryErr != nil {
		return string(model.SourceDegraded)
	}
	if result.Source.Type != model.SourceTypeSynthetic && len(result.Devices) == 0 {
		return string(model.SourceUnavailable)
	}
	for _, sample := range result.Samples {
		switch sample.Metric.Status {
		case model.MetricMissing, model.MetricInvalid, model.MetricStale:
			return string(model.SourceDegraded)
		}
	}
	if len(result.Errors) > 0 {
		return string(model.SourceDegraded)
	}
	return string(model.SourceOK)
}

func overallStatus(report Report) string {
	status := "ok"
	for _, source := range report.Sources {
		switch source.Status {
		case string(model.SourceUnavailable):
			return string(model.SourceUnavailable)
		case string(model.SourceDegraded):
			status = string(model.SourceDegraded)
		}
	}
	if len(report.Errors) > 0 && status == "ok" {
		return string(model.SourceDegraded)
	}
	return status
}

// WriteJSON writes one complete diagnostic report as JSON.
func WriteJSON(writer io.Writer, report Report) error {
	return json.NewEncoder(writer).Encode(report)
}

// WriteHuman renders a compact, human-readable diagnostic report.
func WriteHuman(writer io.Writer, report Report) error {
	var output strings.Builder
	fmt.Fprintf(&output, "TokenWatt doctor: %s\n", report.Status)
	if len(report.Sources) == 0 {
		output.WriteString("No collectors are enabled.\n")
	}
	for _, source := range report.Sources {
		writeHumanSource(&output, source)
	}
	for _, err := range report.Errors {
		fmt.Fprintf(&output, "error: %s\n", err)
	}
	_, err := io.WriteString(writer, output.String())
	return err
}

func writeHumanSource(output *strings.Builder, source SourceReport) {
	fmt.Fprintf(output, "\n%s (%s): %s\n", source.Source.Name, source.Source.ID, source.Status)
	fmt.Fprintf(output, "  devices: %d; samples: %d\n", len(source.Devices), len(source.Samples))
	for _, device := range source.Devices {
		fmt.Fprintf(output, "  - %s: %s [%s, %s]\n", device.ID, device.Name, device.Presence, device.IdentityQuality)
		if device.IdentityReason != "" {
			fmt.Fprintf(output, "    identity: %s\n", device.IdentityReason)
		}
	}
	for _, capability := range source.Capabilities {
		writeHumanCapability(output, capability)
	}
	for _, sample := range source.Samples {
		writeHumanSample(output, sample)
	}
	for _, err := range source.Errors {
		fmt.Fprintf(output, "  error: %s\n", err)
	}
}

func writeHumanCapability(output *strings.Builder, capability model.Capability) {
	fmt.Fprintf(output, "  capability %s: %s", capability.ID, capability.Status)
	if capability.Detail != "" {
		fmt.Fprintf(output, " (%s)", capability.Detail)
	}
	output.WriteByte('\n')
}

func writeHumanSample(output *strings.Builder, sample model.Sample) {
	value := "null"
	if sample.Metric.Value != nil {
		value = strconv.FormatFloat(*sample.Metric.Value, 'g', -1, 64)
	}
	fmt.Fprintf(output, "  %s: %s %s %s", sample.Channel.ID, sample.Metric.Status, value, sample.Metric.Unit)
	if sample.Metric.PowerScope != "" {
		fmt.Fprintf(output, " scope=%s", sample.Metric.PowerScope)
	}
	if sample.Metric.Detail != "" {
		fmt.Fprintf(output, " (%s)", sample.Metric.Detail)
	}
	output.WriteByte('\n')
}
