package api

import (
	"math"
	"testing"

	"tokenwatt/internal/model"
)

func TestMetricDTOUnavailableStatusesAlwaysHaveNullValues(t *testing.T) {
	for _, status := range []model.MetricStatus{
		model.MetricMissing,
		model.MetricUnsupported,
		model.MetricInvalid,
	} {
		t.Run(string(status), func(t *testing.T) {
			value := 12.5
			metric := makeMetric(model.Metric{
				Value:      &value,
				Unit:       model.UnitWatts,
				PowerScope: model.PowerScopeGPUBoard,
				Status:     status,
				Nature:     model.NatureSimulated,
			})
			if metric.Value != nil {
				t.Fatalf("%s metric DTO value = %v, want nil", status, *metric.Value)
			}
			if metric.Status != string(status) {
				t.Fatalf("metric DTO status = %q, want %q", metric.Status, status)
			}
		})
	}
}

func TestMetricDTORejectsInvalidTransportValues(t *testing.T) {
	nan := math.NaN()
	for _, test := range []struct {
		name       string
		value      *float64
		wantStatus model.MetricStatus
	}{
		{name: "non-finite", value: &nan, wantStatus: model.MetricInvalid},
		{name: "valid without value", wantStatus: model.MetricInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			metric := makeMetric(model.Metric{
				Value:      test.value,
				Unit:       model.UnitWatts,
				PowerScope: model.PowerScopeGPUBoard,
				Status:     model.MetricValid,
				Nature:     model.NatureMeasured,
			})
			if metric.Value != nil {
				t.Fatalf("metric DTO value = %v, want nil", *metric.Value)
			}
			if metric.Status != string(test.wantStatus) {
				t.Fatalf("metric DTO status = %q, want %q", metric.Status, test.wantStatus)
			}
		})
	}
}
