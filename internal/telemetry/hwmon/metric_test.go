package hwmon

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"tokenwatt/internal/model"
)

func conversionChannels() map[string]string {
	return map[string]string{
		"power1_input": "0",
		"power2_input": "12500000",
		"power3_input": "5000000",
		"power4_input": "3300000",
		"in0_input":    "230000",
		"in1_input":    "12000",
		"in2_input":    "5000",
		"in3_input":    "3300",
		"curr1_input":  "1500",
		"curr2_input":  "0",
		"curr3_input":  "2500",
		"curr4_input":  "3500",
		"temp1_input":  "42500",
		"temp2_input":  "-5000",
		"fan1_input":   "1200",
	}
}

type conversionExpectation struct {
	suffix string
	value  float64
	metric model.MetricKind
	unit   model.Unit
	scope  model.PowerScope
}

func TestChannelConversionsAndPhysicalPowerScopes(t *testing.T) {
	fs := newFakeFS()
	fixture := newDeviceFixture(1, "CONVERSIONS")
	fixture.channels = conversionChannels()
	fixture.install(fs)
	collector := newTestCollector(fs)
	mustDiscover(t, collector)
	samples := mustPoll(t, collector)
	requireSampleCount(t, samples, 15)
	assertConversions(t, samples)
}

func assertConversions(t *testing.T, samples []model.Sample) {
	t.Helper()
	tests := []conversionExpectation{
		{"power_dc_output", 0, model.MetricPower, model.UnitWatts, model.PowerScopePSUDCOutput},
		{"power_rail_2", 12.5, model.MetricPower, model.UnitWatts, model.PowerScopePSURailOutput},
		{"power_rail_3", 5, model.MetricPower, model.UnitWatts, model.PowerScopePSURailOutput},
		{"power_rail_4", 3.3, model.MetricPower, model.UnitWatts, model.PowerScopePSURailOutput},
		{"input_voltage", 230, model.MetricInputVoltage, model.UnitVolts, ""},
		{"output_voltage_1", 12, model.MetricOutputVoltage, model.UnitVolts, ""},
		{"output_voltage_2", 5, model.MetricOutputVoltage, model.UnitVolts, ""},
		{"output_voltage_3", 3.3, model.MetricOutputVoltage, model.UnitVolts, ""},
		{"current_1", 1.5, model.MetricCurrent, model.UnitAmperes, ""},
		{"current_2", 0, model.MetricCurrent, model.UnitAmperes, ""},
		{"current_3", 2.5, model.MetricCurrent, model.UnitAmperes, ""},
		{"current_4", 3.5, model.MetricCurrent, model.UnitAmperes, ""},
		{"temperature_1", 42.5, model.MetricTemperature, model.UnitCelsius, ""},
		{"temperature_2", -5, model.MetricTemperature, model.UnitCelsius, ""},
		{"fan_speed", 1200, model.MetricFanSpeed, model.UnitRPM, ""},
	}
	for _, test := range tests {
		assertConversion(t, samples, test)
	}
}

func assertConversion(t *testing.T, samples []model.Sample, test conversionExpectation) {
	t.Helper()
	sample, ok := sampleBySuffix(samples, test.suffix)
	if !ok {
		t.Errorf("missing channel %s", test.suffix)
		return
	}
	if err := sample.Validate(); err != nil {
		t.Errorf("invalid sample %s: %v", test.suffix, err)
	}
	assertConversionSemantics(t, sample, test)
	assertConversionValue(t, sample, test)
	assertNoACPower(t, sample)
}

func assertConversionSemantics(t *testing.T, sample model.Sample, test conversionExpectation) {
	t.Helper()
	if sample.Channel.Metric != test.metric || sample.Metric.Unit != test.unit || sample.Metric.PowerScope != test.scope {
		t.Errorf("wrong semantics for %s: %+v", test.suffix, sample.Channel)
	}
}

func assertConversionValue(t *testing.T, sample model.Sample, test conversionExpectation) {
	t.Helper()
	if sample.Metric.Value == nil || *sample.Metric.Value != test.value {
		t.Errorf("wrong value for %s: %v, want %v", test.suffix, sample.Metric.Value, test.value)
	}
}

func assertNoACPower(t *testing.T, sample model.Sample) {
	t.Helper()
	if sample.Metric.PowerScope == model.PowerScopePSUACInputEstimated || sample.Metric.PowerScope == model.PowerScopeSystemACMeasured {
		t.Errorf("AC power was exposed for %s", sample.Channel.ID)
	}
}

func TestMetricErrorsAreIsolated(t *testing.T) {
	fs := newFakeFS()
	fixture := newDeviceFixture(1, "ERRORS")
	fixture.channels = conversionChannels()
	fixture.install(fs)
	collector := newTestCollector(fs)
	mustDiscover(t, collector)
	fs.setFile(filepath.Join(fixture.resolved, "power1_input"), "not-a-number")
	fs.setFile(filepath.Join(fixture.resolved, "power2_input"), strings.Repeat("9", 100))
	fs.setFileError(filepath.Join(fixture.resolved, "power3_input"), os.ErrPermission)
	fs.removeFile(filepath.Join(fixture.resolved, "power4_input"))
	fs.setFile(filepath.Join(fixture.resolved, "in0_input"), "0")
	fs.setFile(filepath.Join(fixture.resolved, "in1_input"), "-1")
	fs.setFile(filepath.Join(fixture.resolved, "temp1_input"), "-273151")
	fs.setFileError(filepath.Join(fixture.resolved, "temp2_input"), syscall.ESTALE)
	samples := mustPoll(t, collector)
	assertIsolatedMetricErrors(t, samples)
	zero, ok := sampleBySuffix(samples, "input_voltage")
	if !ok || zero.Metric.Value == nil || *zero.Metric.Value != 0 {
		t.Fatalf("valid zero was not preserved: %+v", zero.Metric)
	}
}

func assertIsolatedMetricErrors(t *testing.T, samples []model.Sample) {
	t.Helper()
	wantStatus := map[string]model.MetricStatus{
		"power_dc_output":  model.MetricInvalid,
		"power_rail_2":     model.MetricInvalid,
		"power_rail_3":     model.MetricInvalid,
		"power_rail_4":     model.MetricMissing,
		"output_voltage_1": model.MetricInvalid,
		"temperature_1":    model.MetricInvalid,
		"temperature_2":    model.MetricMissing,
		"input_voltage":    model.MetricValid,
		"output_voltage_2": model.MetricValid,
		"current_1":        model.MetricValid,
	}
	for suffix, want := range wantStatus {
		assertMetricStatus(t, samples, suffix, want)
	}
}

func assertMetricStatus(t *testing.T, samples []model.Sample, suffix string, want model.MetricStatus) {
	t.Helper()
	sample, ok := sampleBySuffix(samples, suffix)
	if !ok || sample.Metric.Status != want {
		t.Errorf("channel %s status = %+v, want %s", suffix, sample.Metric, want)
		return
	}
	if want != model.MetricValid && (sample.Metric.Value != nil || sample.Metric.Detail == "") {
		t.Errorf("unavailable channel %s has value or no detail: %+v", suffix, sample.Metric)
	}
}

func sampleBySuffix(samples []model.Sample, suffix string) (model.Sample, bool) {
	for _, sample := range samples {
		if strings.HasSuffix(sample.Channel.ID, ":"+suffix) {
			return sample, true
		}
	}
	return model.Sample{}, false
}
