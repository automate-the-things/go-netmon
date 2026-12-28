package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/logging"
)

// MetricsQueryRequest represents a metrics query request
type MetricsQueryRequest struct {
	Metric    string `json:"metric"`
	TimeRange string `json:"time_range"` // e.g., "6h", "1d", "7d", "30d", "1y"
	Start     string `json:"start,omitempty"`
	End       string `json:"end,omitempty"`
}

// TimeSeriesData represents a single time series
type TimeSeriesData struct {
	Metric string            `json:"metric"`
	Labels map[string]string `json:"labels"`
	Values [][]any           `json:"values"` // [[timestamp, value], ...]
}

// SystemInfoRequest represents a request for system info
type SystemInfoRequest struct {
	Device string   `json:"device"`
	Fields []string `json:"fields,omitempty"` // Optional: specific fields to retrieve
}

// SystemInfoResponse represents the response with system info
type SystemInfoResponse struct {
	Device    string            `json:"device"`
	Timestamp int64             `json:"timestamp"`
	Values    map[string]string `json:"values"`
}

// handleGetSystemInfo retrieves system info from the snmp_system_info metric
func (s *Server) handleGetSystemInfo(w http.ResponseWriter, r *http.Request) {
	var req SystemInfoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body: "+err.Error(), http.StatusBadRequest)
		return
	}

	if req.Device == "" {
		http.Error(w, "device is required", http.StatusBadRequest)
		return
	}

	// Query Prometheus for system info metric
	if s.promClient == nil {
		http.Error(w, "Prometheus client not initialized", http.StatusInternalServerError)
		return
	}

	// Build query for snmp_system_info metric
	query := fmt.Sprintf("snmp_system_info{device=%q}", req.Device)

	s.log().DebugContext(r.Context(), "Querying system info", "device", req.Device)

	metrics, err := s.promClient.Query(r.Context(), query)
	if err != nil {
		s.log().ErrorContext(r.Context(), "Failed to query system info", "device", req.Device, "error", err)
		http.Error(w, fmt.Sprintf("failed to query system info: %v", err), http.StatusInternalServerError)
		return
	}

	// Extract system info from labels
	values := make(map[string]string)
	var timestamp int64

	if len(metrics) > 0 {
		// Get the first result (should only be one for a given device)
		metric := metrics[0]
		timestamp = metric.Timestamp

		// Known system info label names
		systemInfoLabels := []string{
			"sys_name",
			"sys_descr",
			"sys_contact",
			"sys_location",
			"sys_object_id",
		}

		// Extract requested fields or all fields if none specified
		fieldsToExtract := req.Fields
		if len(fieldsToExtract) == 0 {
			fieldsToExtract = systemInfoLabels
		}

		for _, field := range fieldsToExtract {
			if value, ok := metric.Metric[field]; ok {
				values[field] = value
			}
		}
	} else {
		// No data found, return empty values
		timestamp = time.Now().Unix()
		s.log().DebugContext(r.Context(), "No system info found", "device", req.Device)
	}

	response := SystemInfoResponse{
		Device:    req.Device,
		Timestamp: timestamp,
		Values:    values,
	}

	respondJSON(w, http.StatusOK, response)
}

// handleMetricsQuery handles metrics queries with time-range support
func (s *Server) handleMetricsQuery(w http.ResponseWriter, r *http.Request) {
	var req MetricsQueryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body: "+err.Error(), http.StatusBadRequest)
		return
	}

	if req.Metric == "" {
		http.Error(w, "metric is required", http.StatusBadRequest)
		return
	}

	// Parse time range
	var start, end time.Time

	if req.Start != "" && req.End != "" {
		// Custom time range
		var err error
		start, err = time.Parse(time.RFC3339, req.Start)
		if err != nil {
			http.Error(w, "invalid start time", http.StatusBadRequest)
			return
		}
		end, err = time.Parse(time.RFC3339, req.End)
		if err != nil {
			http.Error(w, "invalid end time", http.StatusBadRequest)
			return
		}
	} else {
		// Use predefined time range
		end = time.Now()
		var duration time.Duration

		switch req.TimeRange {
		case "6h":
			duration = 6 * time.Hour
		case "1d", "24h":
			duration = 24 * time.Hour
		case "7d", "1w":
			duration = 7 * 24 * time.Hour
		case "30d", "1M":
			duration = 30 * 24 * time.Hour
		case "365d", "1y":
			duration = 365 * 24 * time.Hour
		default:
			// Default to last 6 hours
			duration = 6 * time.Hour
		}

		start = end.Add(-duration)
	}
	step := calculateStep(end.Sub(start))

	s.log().DebugContext(r.Context(), "Querying metrics",
		"metric", req.Metric, "start", start, "end", end, "step", step)

	// Query Prometheus
	if s.promClient == nil {
		http.Error(w, "Prometheus client not initialized", http.StatusInternalServerError)
		return
	}

	// Build Prometheus query
	ctx := r.Context()
	query := req.Metric
	s.log().DebugContext(ctx, "calling QueryRange", "query", query)

	metrics, err := s.promClient.QueryRange(ctx, query, start, end, step)
	if err != nil {
		s.log().ErrorContext(ctx, "Failed to query metrics", "metric", req.Metric, "error", err)
		http.Error(w, fmt.Sprintf("failed to query metrics: %v", err), http.StatusInternalServerError)
		return
	}
	s.log().DebugContext(ctx, "QueryRange returned", "results", len(metrics))

	if len(metrics) > 0 {
		// Carries the labels and values too.
		s.log().DebugContext(ctx, "first raw metric", "metric", metrics[0])
	}

	seriesData := convertToTimeSeries(metrics, s.logger)
	s.log().DebugContext(ctx, "converted to time series", "series", len(seriesData))
	if len(seriesData) > 0 && s.log().Enabled(ctx, slog.LevelDebug) {
		first := seriesData[0]
		s.log().DebugContext(ctx, "first series",
			"metric", first.Metric, "labels", first.Labels, "values", len(first.Values))
		if len(first.Values) > 0 {
			s.log().DebugContext(ctx, "first series first value", "value", first.Values[0])
		}
	}

	respondJSON(w, http.StatusOK, seriesData)
}

// calculateStep determines the appropriate step size based on the duration
func calculateStep(duration time.Duration) time.Duration {
	hours := duration.Hours()

	switch {
	case hours <= 6:
		return 30 * time.Second
	case hours <= 24:
		return 1 * time.Minute
	case hours <= 168: // 1 week
		return 5 * time.Minute
	case hours <= 720: // 30 days
		return 15 * time.Minute
	default:
		return 1 * time.Hour
	}
}

// convertToTimeSeries converts MetricValue array to time series format; a nil logger discards fallbacks.
func convertToTimeSeries(metrics []any, logger *slog.Logger) []TimeSeriesData {
	logger = logging.OrDiscard(logger)
	ctx := context.Background()

	// Group metrics by label set
	seriesMap := make(map[string]*TimeSeriesData)

	for _, m := range metrics {
		// Type assert to map
		metricMap, ok := m.(map[string]any)
		if !ok {
			logger.DebugContext(ctx, "metric is not a map", "type", fmt.Sprintf("%T", m))
			continue
		}

		// Extract metric labels - handle both map[string]string and map[string]any
		var labelMap map[string]string
		var metricName string

		// prometheus.go's QueryRange yields map[string]string; JSON-decoded
		// payloads yield map[string]any.
		labelMap = make(map[string]string)
		switch labels := metricMap["metric"].(type) {
		case map[string]string:
			for k, v := range labels {
				if k == "__name__" {
					metricName = v
				} else {
					labelMap[k] = v
				}
			}
		case map[string]any:
			for k, v := range labels {
				str, ok := v.(string)
				if !ok {
					continue
				}
				if k == "__name__" {
					metricName = str
				} else {
					labelMap[k] = str
				}
			}
		}

		// Create label string for grouping
		labelStr := labelsToStringFromMap(labelMap, metricName)

		// Get or create series
		series, exists := seriesMap[labelStr]
		if !exists {
			series = &TimeSeriesData{
				Metric: metricName,
				Labels: labelMap,
				Values: [][]any{},
			}
			seriesMap[labelStr] = series
		}

		// Extract values array - FIX: Try [][]any first since prometheus.go returns that type
		switch values := metricMap["values"].(type) {
		case [][]any:
			// Direct assignment - values is already [][]any
			logger.DebugContext(ctx, "values are [][]any", "count", len(values))
			series.Values = append(series.Values, values...)
		case []any:
			// Fallback for JSON-unmarshaled data where nested arrays become []any
			logger.DebugContext(ctx, "values are []any", "count", len(values))
			for _, v := range values {
				if valPair, ok := v.([]any); ok && len(valPair) == 2 {
					series.Values = append(series.Values, valPair)
				} else {
					logger.DebugContext(ctx, "value is not a timestamp/value pair",
						"type", fmt.Sprintf("%T", v), "value", v)
				}
			}
		default:
			value, ok := metricMap["value"].([]any)
			switch {
			case ok && len(value) == 2:
				// Single value for instant queries
				logger.DebugContext(ctx, "found a single instant value")
				series.Values = append(series.Values, value)
			case logger.Enabled(ctx, slog.LevelDebug):
				// getKeys allocates, so build it only when it will be printed.
				logger.DebugContext(ctx, "no values found in metric", "keys", getKeys(metricMap))
			}
		}
	}

	// Emit series in label-string order so colors and legend are stable.
	result := make([]TimeSeriesData, 0, len(seriesMap))
	for _, labelStr := range slices.Sorted(maps.Keys(seriesMap)) {
		result = append(result, *seriesMap[labelStr])
	}

	return result
}

// getKeys returns the keys of a map for debugging
func getKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// labelsToStringFromMap renders a label set, sorted by name, as its series grouping key.
func labelsToStringFromMap(labels map[string]string, metricName string) string {
	result := fmt.Sprintf("__name__=%s,", metricName)
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		result += fmt.Sprintf("%s=%s,", k, labels[k])
	}
	return result
}
