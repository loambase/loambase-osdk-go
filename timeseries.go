package osdk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// TimeSeriesQueryRequest specifies filters and bounds for a Time-Series Property query.
type TimeSeriesQueryRequest struct {
	PrimaryKeys         []string       `json:"primaryKeys,omitempty"`
	StartTime           string         `json:"startTime,omitempty"`
	EndTime             string         `json:"endTime,omitempty"`
	Filters             map[string]any `json:"filters,omitempty"`
	IncludeExtraColumns *bool          `json:"includeExtraColumns,omitempty"`
	MaxPoints           int            `json:"maxPoints,omitempty"`
}

// TimeSeriesPoint represents a single timestamped observation.
type TimeSeriesPoint struct {
	Timestamp string         `json:"timestamp"`
	Value     any            `json:"value"`
	Extra     map[string]any `json:"extra,omitempty"`
}

// Float64 extracts the observation value as a float64 if it is numeric.
func (p TimeSeriesPoint) Float64() (float64, bool) {
	return anyToFloat64(p.Value)
}

// Number extracts the observation value as a precision-preserving json.Number if it is numeric.
func (p TimeSeriesPoint) Number() (json.Number, bool) {
	return anyToNumber(p.Value)
}

// TimeSeriesSummary holds optional statistical aggregates computed server-side.
type TimeSeriesSummary struct {
	Count           int      `json:"count,omitempty"`
	Min             *float64 `json:"min,omitempty"`
	Max             *float64 `json:"max,omitempty"`
	Avg             *float64 `json:"avg,omitempty"`
	P50             *float64 `json:"p50,omitempty"`
	P95             *float64 `json:"p95,omitempty"`
	StdDev          *float64 `json:"stddev,omitempty"`
	LatestValue     any      `json:"latestValue,omitempty"`
	LatestTimestamp string   `json:"latestTimestamp,omitempty"`
}

// TimeSeriesSeries groups observations belonging to a single entity key.
type TimeSeriesSeries struct {
	PrimaryKey string             `json:"primaryKey,omitempty"`
	SeriesKey  string             `json:"seriesKey,omitempty"`
	Summary    *TimeSeriesSummary `json:"summary,omitempty"`
	Points     []TimeSeriesPoint  `json:"points"`
}

// EffectiveKey returns PrimaryKey if present, otherwise SeriesKey.
func (s TimeSeriesSeries) EffectiveKey() string {
	if s.PrimaryKey != "" {
		return s.PrimaryKey
	}
	return s.SeriesKey
}

// TimeSeriesResult is the response returned by a Time-Series Property query.
type TimeSeriesResult struct {
	ObjectName      string             `json:"objectName,omitempty"`
	PropertyAPIName string             `json:"propertyApiName,omitempty"`
	ValueType       string             `json:"valueType,omitempty"`
	Unit            string             `json:"unit,omitempty"`
	TotalPoints     int                `json:"totalPoints,omitempty"`
	Truncated       bool               `json:"truncated,omitempty"`
	Series          []TimeSeriesSeries `json:"series"`
}

// TimeSeriesClient queries platform Time-Series Properties (TSP).
type TimeSeriesClient struct {
	client *Client
}

// Query executes POST /api/v1/ontology/objects/{obj}/timeseries/{prop}:query.
func (t *TimeSeriesClient) Query(
	ctx context.Context,
	objectName string,
	propertyAPIName string,
	req TimeSeriesQueryRequest,
) (*TimeSeriesResult, error) {
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/timeseries/%s:query",
		url.PathEscape(objectName),
		url.PathEscape(propertyAPIName),
	)
	var res TimeSeriesResult
	if _, err := t.client.doJSON(ctx, http.MethodPost, path, req, nil, &res); err != nil {
		return nil, err
	}
	if res.Series == nil {
		res.Series = []TimeSeriesSeries{}
	}
	return &res, nil
}
