package hwmon

import (
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"

	"tokenwatt/internal/model"
)

func readMetric(fs FS, spec channelSpec) (*float64, model.MetricStatus, string) {
	data, err := fs.ReadFile(spec.path)
	if err != nil {
		return nil, metricReadStatus(err), metricReadDetail(err)
	}
	value, status, detail := parseMetricValue(data, spec)
	if status != model.MetricValid {
		return nil, status, detail
	}
	return &value, model.MetricValid, ""
}

func parseMetricValue(data []byte, spec channelSpec) (float64, model.MetricStatus, string) {
	text := strings.TrimSpace(string(data))
	if text == "" {
		return 0, model.MetricInvalid, "sensor input is empty"
	}
	raw, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, model.MetricInvalid, metricParseDetail(err)
	}
	value := float64(raw) / spec.scale
	if math.IsNaN(value) || math.IsInf(value, 0) || !validMetricRange(value, spec.metric) {
		return 0, model.MetricInvalid, "sensor input is outside the valid range"
	}
	return value, model.MetricValid, ""
}

func metricParseDetail(err error) string {
	var numberError *strconv.NumError
	if errors.As(err, &numberError) && errors.Is(numberError.Err, strconv.ErrRange) {
		return "sensor input is out of range"
	}
	return "sensor input is malformed"
}

func validMetricRange(value float64, kind model.MetricKind) bool {
	if kind == model.MetricTemperature {
		return value >= -273.15
	}
	return value >= 0
}

func metricReadStatus(err error) model.MetricStatus {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENODEV) ||
		errors.Is(err, syscall.ESTALE) || errors.Is(err, syscall.ENXIO) {
		return model.MetricMissing
	}
	return model.MetricInvalid
}

func metricReadDetail(err error) string {
	switch metricReadStatus(err) {
	case model.MetricMissing:
		return "sensor input is missing or its device was removed"
	case model.MetricInvalid:
		if errors.Is(err, os.ErrPermission) {
			return "sensor input is not readable due to permissions"
		}
		return "sensor input could not be read"
	default:
		return "sensor input is unavailable"
	}
}
