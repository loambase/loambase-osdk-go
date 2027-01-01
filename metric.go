package osdk

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"strconv"
	"strings"
)

// TimeRangeSpec constrains a metric evaluation to a time window.
type TimeRangeSpec struct {
	TargetPropertyAPIName string `json:"targetPropertyApiName,omitempty"`
	Field                 string `json:"field,omitempty"`
	Start                 string `json:"start,omitempty"`
	End                   string `json:"end,omitempty"`
}

// MetricQueryOptions holds optional filters, dimensions, and time bounds for metric evaluation.
type MetricQueryOptions struct {
	Filters         []FilterExpr
	GroupBy         []string
	Alias           string
	PropertyAPIName string
	Operator        string
	MetricType      string
	TimeRange       *TimeRangeSpec
}

// MetricResult holds the scalar value and grouped rows returned by a metric query.
type MetricResult struct {
	Value            any               `json:"value,omitempty"`
	Rows             []map[string]any  `json:"rows,omitempty"`
	MaskedProperties map[string]string `json:"maskedProperties,omitempty"`
	Warnings         []string          `json:"warnings,omitempty"`
}

// Float64 extracts the scalar metric value as a float64 if it is numeric.
func (r *MetricResult) Float64() (float64, bool) {
	if r == nil {
		return 0, false
	}
	return anyToFloat64(r.Value)
}

// Number extracts the scalar metric value as a precision-preserving json.Number if it is numeric.
func (r *MetricResult) Number() (json.Number, bool) {
	if r == nil {
		return "", false
	}
	return anyToNumber(r.Value)
}

// DecodeMetricRows decodes r.Rows into a strongly typed slice of Row structs using UseNumber().
func DecodeMetricRows[Row any](r *MetricResult) ([]Row, error) {
	if r == nil || len(r.Rows) == 0 {
		return []Row{}, nil
	}
	raw, err := json.Marshal(r.Rows)
	if err != nil {
		return nil, fmt.Errorf("osdk: marshal metric rows: %w", err)
	}
	var out []Row
	if err := decodeJSONWithNumber(raw, &out); err != nil {
		return nil, fmt.Errorf("osdk: decode metric rows: %w", err)
	}
	if out == nil {
		return []Row{}, nil
	}
	return out, nil
}

func anyToNumber(v any) (json.Number, bool) {
	if v == nil {
		return "", false
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return "", false
		}
		rv = rv.Elem()
		v = rv.Interface()
	}

	switch x := v.(type) {
	case json.Number:
		s := strings.TrimSpace(x.String())
		if s == "" || strings.ContainsAny(s, "_xX") {
			return "", false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		return json.Number(strings.TrimPrefix(s, "+")), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" || strings.ContainsAny(s, "_xX") {
			return "", false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		return json.Number(strings.TrimPrefix(s, "+")), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "", false
		}
		b, err := json.Marshal(x)
		if err != nil {
			return "", false
		}
		return json.Number(b), true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		b, err := json.Marshal(x)
		if err != nil {
			return "", false
		}
		return json.Number(b), true
	case int:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case int8:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case int16:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case int32:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case int64:
		return json.Number(strconv.FormatInt(x, 10)), true
	case uint:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint8:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint16:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint32:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint64:
		return json.Number(strconv.FormatUint(x, 10)), true
	default:
		return "", false
	}
}

func anyToFloat64(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return 0, false
		}
		rv = rv.Elem()
		v = rv.Interface()
	}

	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case json.Number:
		s := strings.TrimSpace(x.String())
		if s == "" || strings.ContainsAny(s, "_xX") {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" || strings.ContainsAny(s, "_xX") {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	default:
		return 0, false
	}
}

// MetricClient evaluates Base and Derived Ontology Metrics.
type MetricClient struct {
	client *Client
}

// Evaluate evaluates either a BASE or DERIVED/COMPOSITE ontology metric automatically.
// When opts.MetricType is DERIVED or COMPOSITE (and opts.PropertyAPIName is empty), it dispatches
// directly to EvaluateDerived. Otherwise it tries EvaluateBase and falls back to EvaluateDerived
// if the server error indicates a derived/expression/composite metric.
func (m *MetricClient) Evaluate(
	ctx context.Context,
	objectName string,
	metricAPIName string,
	opts *MetricQueryOptions,
) (*MetricResult, error) {
	if opts == nil {
		opts = &MetricQueryOptions{}
	}
	metricType := strings.ToUpper(strings.TrimSpace(opts.MetricType))
	if opts.PropertyAPIName == "" && (metricType == "DERIVED" || metricType == "COMPOSITE") {
		return m.EvaluateDerived(ctx, objectName, metricAPIName, opts)
	}
	res, err := m.EvaluateBase(ctx, objectName, metricAPIName, opts)
	if err == nil {
		return res, nil
	}
	if opts.PropertyAPIName == "" && shouldFallbackToDerivedMetric(err) {
		return m.EvaluateDerived(ctx, objectName, metricAPIName, opts)
	}
	return nil, err
}

func shouldFallbackToDerivedMetric(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "derived") ||
		strings.Contains(lower, "expression") ||
		strings.Contains(lower, "composite") ||
		strings.Contains(err.Error(), "派生")
}

// EvaluateProperty executes an ad-hoc aggregation over a single ontology property
// (supporting SUM, COUNT, AVG, MIN, MAX, COUNT_DISTINCT, P50, P90, P95, STDDEV).
func (m *MetricClient) EvaluateProperty(
	ctx context.Context,
	objectName string,
	propertyAPIName string,
	operator string,
	opts *MetricQueryOptions,
) (*MetricResult, error) {
	var merged MetricQueryOptions
	if opts != nil {
		merged = *opts
	}
	op := strings.ToUpper(strings.TrimSpace(operator))
	if op == "" {
		op = "COUNT"
	}
	merged.PropertyAPIName = propertyAPIName
	merged.Operator = op
	if strings.TrimSpace(merged.Alias) == "" {
		merged.Alias = strings.ToLower(op) + "_" + propertyAPIName
	}
	return m.EvaluateBase(ctx, objectName, merged.Alias, &merged)
}

// EvaluateBase evaluates a BASE/AGGREGATE metric via POST /api/v1/ontology/query.
func (m *MetricClient) EvaluateBase(
	ctx context.Context,
	objectName string,
	metricAPIName string,
	opts *MetricQueryOptions,
) (*MetricResult, error) {
	if opts == nil {
		opts = &MetricQueryOptions{}
	}
	alias := opts.Alias
	if alias == "" {
		alias = metricAPIName
	}

	agg := AggregateSpec{
		Alias: alias,
	}
	if opts.PropertyAPIName != "" {
		agg.PropertyAPIName = opts.PropertyAPIName
		if opts.Operator != "" {
			agg.Operator = strings.ToUpper(opts.Operator)
		} else {
			agg.Operator = "COUNT"
		}
	} else {
		agg.MetricAPIName = metricAPIName
		if opts.Operator != "" {
			agg.Operator = strings.ToUpper(opts.Operator)
		}
	}

	aggs := []AggregateSpec{agg}
	body := map[string]any{
		"objectName":   objectName,
		"aggregations": aggs,
		"aggregates":   aggs,
	}
	if filterWire := buildFilterWire(opts.Filters); filterWire != nil {
		body["filters"] = filterWire
	}
	if len(opts.GroupBy) > 0 {
		gb := make([]map[string]any, 0, len(opts.GroupBy))
		for _, field := range opts.GroupBy {
			if strings.TrimSpace(field) != "" {
				gb = append(gb, map[string]any{"propertyApiName": field})
			}
		}
		body["groupBy"] = gb
	}
	if opts.TimeRange != nil {
		body["timeRange"] = opts.TimeRange
	}

	var raw rawQueryResponse[map[string]any]
	if _, err := m.client.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query", body, nil, &raw); err != nil {
		return nil, err
	}

	page := raw.toPageResult(1, 20)
	var val any
	if len(page.Records) > 0 {
		first := page.Records[0]
		if v, ok := first[alias]; ok {
			val = v
		} else if v, ok := first[metricAPIName]; ok {
			val = v
		} else if v, ok := first["value"]; ok {
			val = v
		}
	}

	return &MetricResult{
		Value:            val,
		Rows:             page.Records,
		MaskedProperties: page.MaskedProperties,
		Warnings:         page.Warnings,
	}, nil
}

// EvaluateDerived evaluates a DERIVED/COMPOSITE metric via POST /api/v1/view-runtime/dashboard/query.
func (m *MetricClient) EvaluateDerived(
	ctx context.Context,
	objectName string,
	metricAPIName string,
	opts *MetricQueryOptions,
) (*MetricResult, error) {
	if opts == nil {
		opts = &MetricQueryOptions{}
	}
	alias := opts.Alias
	if alias == "" {
		alias = metricAPIName
	}

	metricQuery := map[string]any{
		"objectName":    objectName,
		"metricApiName": metricAPIName,
	}
	if len(opts.GroupBy) > 0 {
		metricQuery["groupBy"] = opts.GroupBy
	}
	if len(opts.Filters) > 0 {
		if flat := flattenLeafFilterDTOs(opts.Filters); len(flat) > 0 {
			metricQuery["filters"] = flat
		}
	}
	if opts.TimeRange != nil {
		tr := map[string]any{}
		field := opts.TimeRange.Field
		if field == "" {
			field = opts.TimeRange.TargetPropertyAPIName
		}
		if field != "" {
			tr["field"] = field
		}
		if opts.TimeRange.Start != "" {
			tr["start"] = opts.TimeRange.Start
		}
		if opts.TimeRange.End != "" {
			tr["end"] = opts.TimeRange.End
		}
		if len(tr) > 0 {
			metricQuery["timeRange"] = tr
		}
	}

	body := map[string]any{
		"metricQueries": map[string]any{
			"m": metricQuery,
		},
	}

	var resp struct {
		Results map[string]struct {
			Value any              `json:"value"`
			Rows  []map[string]any `json:"rows"`
		} `json:"results"`
		Errors map[string]string `json:"errors"`
	}
	traceID, err := m.client.doJSON(ctx, http.MethodPost, "/api/v1/view-runtime/dashboard/query", body, nil, &resp)
	if err != nil {
		return nil, err
	}
	if len(resp.Errors) > 0 {
		msg := resp.Errors["m"]
		if msg == "" {
			parts := make([]string, 0, len(resp.Errors))
			for _, v := range resp.Errors {
				parts = append(parts, v)
			}
			msg = strings.Join(parts, "; ")
		}
		return nil, &Error{
			StatusCode: http.StatusBadRequest,
			Code:       "METRIC_EVALUATION_ERROR",
			Message:    msg,
			TraceID:    traceID,
		}
	}

	bucket := resp.Results["m"]
	rows := bucket.Rows
	if rows == nil {
		rows = []map[string]any{}
	}
	val := bucket.Value
	if val == nil && len(rows) > 0 {
		first := rows[0]
		if v, ok := first[alias]; ok {
			val = v
		} else if v, ok := first[metricAPIName]; ok {
			val = v
		} else if v, ok := first["value"]; ok {
			val = v
		}
	}

	return &MetricResult{
		Value: val,
		Rows:  rows,
	}, nil
}
