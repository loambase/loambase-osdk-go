package osdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
)

const defaultFunctionPollInterval = 500 * time.Millisecond

// TypedFunctionResult represents the strongly typed execution output of a Hosted Ontology Function.
type TypedFunctionResult[Out any] struct {
	RunID        string `json:"runId,omitempty"`
	Status       string `json:"status,omitempty"`
	Output       Out    `json:"output,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	TraceID      string `json:"traceId,omitempty"`
}

func isNilInputValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}

func isFunctionRunStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "PENDING", "QUEUED", "RUNNING",
		"SUCCEEDED", "SUCCESS", "COMPLETED",
		"FAILED", "ERROR", "CANCELLED", "CANCELED", "TIMEOUT", "TIMED_OUT":
		return true
	default:
		return false
	}
}

func isTerminalFunctionStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "SUCCEEDED", "SUCCESS", "COMPLETED",
		"FAILED", "ERROR", "CANCELLED", "CANCELED", "TIMEOUT", "TIMED_OUT":
		return true
	default:
		return false
	}
}

type structuredFunctionEnvelope struct {
	ID           string          `json:"id"`
	RunID        string          `json:"runId"`
	RunIDSnake   string          `json:"run_id"`
	Status       string          `json:"status"`
	Output       json.RawMessage `json:"output"`
	ResultJSON   json.RawMessage `json:"resultJson"`
	ResultSnake  json.RawMessage `json:"result_json"`
	Result       json.RawMessage `json:"result"`
	ErrorMessage string          `json:"errorMessage"`
	ErrorSnake   string          `json:"error_message"`
	TraceID      string          `json:"traceId"`
	TraceIDSnake string          `json:"trace_id"`
}

func (s structuredFunctionEnvelope) effectiveRunID() string {
	if s.RunID != "" {
		return s.RunID
	}
	if s.RunIDSnake != "" {
		return s.RunIDSnake
	}
	return s.ID
}

func (s structuredFunctionEnvelope) hasWrapperOutput() bool {
	return len(s.Output) > 0 || len(s.ResultJSON) > 0 || len(s.ResultSnake) > 0 || len(s.Result) > 0
}

func (s structuredFunctionEnvelope) isRunEnvelope() bool {
	if s.hasWrapperOutput() {
		return true
	}
	if s.RunID != "" || s.RunIDSnake != "" || s.ErrorMessage != "" || s.ErrorSnake != "" {
		return true
	}
	return s.ID != "" && isFunctionRunStatus(s.Status)
}

func (s structuredFunctionEnvelope) outputRaw() json.RawMessage {
	if len(s.Output) > 0 {
		return s.Output
	}
	if len(s.ResultJSON) > 0 {
		return s.ResultJSON
	}
	if len(s.ResultSnake) > 0 {
		return s.ResultSnake
	}
	return s.Result
}

func decodeTypedFunctionResult[Out any](apiName string, raw json.RawMessage, traceID string) (*TypedFunctionResult[Out], error) {
	res := &TypedFunctionResult[Out]{
		TraceID: traceID,
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		res.Status = "SUCCEEDED"
		return res, nil
	}

	var structured structuredFunctionEnvelope
	if trimmed[0] == '{' && json.Unmarshal(trimmed, &structured) == nil && structured.isRunEnvelope() {
		res.RunID = structured.effectiveRunID()
		res.Status = structured.Status
		if res.Status == "" && structured.hasWrapperOutput() {
			res.Status = "SUCCEEDED"
		}
		res.ErrorMessage = structured.ErrorMessage
		if res.ErrorMessage == "" {
			res.ErrorMessage = structured.ErrorSnake
		}
		if structured.TraceID != "" {
			res.TraceID = structured.TraceID
		} else if structured.TraceIDSnake != "" {
			res.TraceID = structured.TraceIDSnake
		}

		outTrimmed := bytes.TrimSpace(structured.outputRaw())
		if len(outTrimmed) > 0 && !bytes.Equal(outTrimmed, []byte("null")) {
			if err := decodeJSONWithNumber(outTrimmed, &res.Output); err != nil {
				return nil, fmt.Errorf("osdk: decode function %q output: %w", apiName, err)
			}
		}
		return res, nil
	}

	// Real backend synchronous execution returns raw JSON output directly inside data
	if err := decodeJSONWithNumber(trimmed, &res.Output); err != nil {
		return nil, fmt.Errorf("osdk: decode function %q output: %w", apiName, err)
	}
	res.Status = "SUCCEEDED"
	return res, nil
}

func decodeFunctionResult(raw json.RawMessage, traceID string) *FunctionResult {
	res := &FunctionResult{
		TraceID: traceID,
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		res.Status = "SUCCEEDED"
		return res
	}

	var structured structuredFunctionEnvelope
	if trimmed[0] == '{' && json.Unmarshal(trimmed, &structured) == nil && structured.isRunEnvelope() {
		res.RunID = structured.effectiveRunID()
		res.Status = structured.Status
		if res.Status == "" && structured.hasWrapperOutput() {
			res.Status = "SUCCEEDED"
		}
		res.ErrorMessage = structured.ErrorMessage
		if res.ErrorMessage == "" {
			res.ErrorMessage = structured.ErrorSnake
		}
		if structured.TraceID != "" {
			res.TraceID = structured.TraceID
		} else if structured.TraceIDSnake != "" {
			res.TraceID = structured.TraceIDSnake
		}

		outTrimmed := bytes.TrimSpace(structured.outputRaw())
		if len(outTrimmed) > 0 && !bytes.Equal(outTrimmed, []byte("null")) {
			var asMap map[string]any
			if err := decodeJSONWithNumber(outTrimmed, &asMap); err == nil && asMap != nil {
				res.Output = asMap
				res.RawOutput = asMap
			} else {
				var anyVal any
				_ = decodeJSONWithNumber(outTrimmed, &anyVal)
				res.RawOutput = anyVal
			}
		}
		return res
	}

	// Real backend synchronous execution returns raw JSON output directly inside data
	res.Status = "SUCCEEDED"
	var asMap map[string]any
	if err := decodeJSONWithNumber(trimmed, &asMap); err == nil && asMap != nil {
		res.Output = asMap
		res.RawOutput = asMap
		return res
	}
	var anyVal any
	_ = decodeJSONWithNumber(trimmed, &anyVal)
	res.RawOutput = anyVal
	return res
}

// ExecuteFunction invokes a hosted function synchronously via POST /api/v1/functions/{apiName}/execute
// and decodes the response output directly into Out with json.Decoder.UseNumber() enabled.
func ExecuteFunction[Out any](
	ctx context.Context,
	client *Client,
	apiName string,
	input any,
) (*TypedFunctionResult[Out], error) {
	if client == nil {
		return nil, errors.New("osdk: client is nil")
	}
	payload := input
	if isNilInputValue(payload) {
		payload = map[string]any{}
	}
	path := fmt.Sprintf("/api/v1/functions/%s/execute", url.PathEscape(apiName))

	var raw json.RawMessage
	traceID, err := client.doJSON(ctx, http.MethodPost, path, payload, nil, &raw)
	if err != nil {
		return nil, err
	}
	return decodeTypedFunctionResult[Out](apiName, raw, traceID)
}

// ExecuteFunctionOnObject invokes an OBJECT-scoped function synchronously via
// POST /api/v1/ontology/objects/{objectName}/instances/{primaryKey}/functions/{apiName}:execute
// and decodes the response output directly into Out with json.Decoder.UseNumber() enabled.
func ExecuteFunctionOnObject[Out any](
	ctx context.Context,
	client *Client,
	objectName string,
	primaryKey string,
	apiName string,
	input any,
) (*TypedFunctionResult[Out], error) {
	if client == nil {
		return nil, errors.New("osdk: client is nil")
	}
	if strings.TrimSpace(objectName) == "" || strings.TrimSpace(primaryKey) == "" || strings.TrimSpace(apiName) == "" {
		return nil, errors.New("osdk: objectName, primaryKey, and apiName are required")
	}
	payload := input
	if isNilInputValue(payload) {
		payload = map[string]any{}
	}
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/instances/%s/functions/%s:execute",
		url.PathEscape(objectName),
		url.PathEscape(primaryKey),
		url.PathEscape(apiName),
	)

	var raw json.RawMessage
	traceID, err := client.doJSON(ctx, http.MethodPost, path, payload, nil, &raw)
	if err != nil {
		return nil, err
	}
	return decodeTypedFunctionResult[Out](apiName, raw, traceID)
}

// FunctionResult represents the execution output of a Hosted Ontology Function.
type FunctionResult struct {
	RunID        string         `json:"runId,omitempty"`
	Status       string         `json:"status,omitempty"`
	Output       map[string]any `json:"output,omitempty"`
	RawOutput    any            `json:"-"`
	ErrorMessage string         `json:"errorMessage,omitempty"`
	TraceID      string         `json:"traceId,omitempty"`
}

// IsSucceeded reports whether the function execution succeeded.
func (r *FunctionResult) IsSucceeded() bool {
	if r == nil {
		return false
	}
	switch strings.ToUpper(strings.TrimSpace(r.Status)) {
	case "SUCCEEDED", "SUCCESS", "COMPLETED":
		return true
	default:
		return false
	}
}

// IsTerminal reports whether the function execution reached a terminal state.
func (r *FunctionResult) IsTerminal() bool {
	if r == nil {
		return false
	}
	return isTerminalFunctionStatus(r.Status)
}

// FunctionClient executes Hosted Ontology Functions.
type FunctionClient struct {
	client *Client
}

// Execute invokes a hosted function synchronously via POST /api/v1/functions/{apiName}/execute.
func (f *FunctionClient) Execute(
	ctx context.Context,
	apiName string,
	input map[string]any,
) (*FunctionResult, error) {
	if f == nil || f.client == nil {
		return nil, errors.New("osdk: client is nil")
	}
	if input == nil {
		input = map[string]any{}
	}
	path := fmt.Sprintf("/api/v1/functions/%s/execute", url.PathEscape(apiName))

	var raw json.RawMessage
	traceID, err := f.client.doJSON(ctx, http.MethodPost, path, input, nil, &raw)
	if err != nil {
		return nil, err
	}
	return decodeFunctionResult(raw, traceID), nil
}

// ExecuteAsync submits a hosted function asynchronously via POST /api/v1/functions/{apiName}:execute-async.
func (f *FunctionClient) ExecuteAsync(
	ctx context.Context,
	apiName string,
	input any,
) (*FunctionResult, error) {
	if f == nil || f.client == nil {
		return nil, errors.New("osdk: client is nil")
	}
	if strings.TrimSpace(apiName) == "" {
		return nil, errors.New("osdk: apiName is required")
	}
	payload := input
	if isNilInputValue(payload) {
		payload = map[string]any{}
	}
	path := fmt.Sprintf("/api/v1/functions/%s:execute-async", url.PathEscape(apiName))

	var raw json.RawMessage
	traceID, err := f.client.doJSON(ctx, http.MethodPost, path, payload, nil, &raw)
	if err != nil {
		return nil, err
	}
	return decodeFunctionResult(raw, traceID), nil
}

// ExecuteOnObject invokes an OBJECT-scoped function synchronously via
// POST /api/v1/ontology/objects/{objectName}/instances/{primaryKey}/functions/{apiName}:execute.
func (f *FunctionClient) ExecuteOnObject(
	ctx context.Context,
	objectName string,
	primaryKey string,
	apiName string,
	input any,
) (*FunctionResult, error) {
	if f == nil || f.client == nil {
		return nil, errors.New("osdk: client is nil")
	}
	if strings.TrimSpace(objectName) == "" || strings.TrimSpace(primaryKey) == "" || strings.TrimSpace(apiName) == "" {
		return nil, errors.New("osdk: objectName, primaryKey, and apiName are required")
	}
	payload := input
	if isNilInputValue(payload) {
		payload = map[string]any{}
	}
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/instances/%s/functions/%s:execute",
		url.PathEscape(objectName),
		url.PathEscape(primaryKey),
		url.PathEscape(apiName),
	)

	var raw json.RawMessage
	traceID, err := f.client.doJSON(ctx, http.MethodPost, path, payload, nil, &raw)
	if err != nil {
		return nil, err
	}
	return decodeFunctionResult(raw, traceID), nil
}

// ExecuteOnObjectAsync submits an OBJECT-scoped function asynchronously via
// POST /api/v1/ontology/objects/{objectName}/instances/{primaryKey}/functions/{apiName}:execute-async.
func (f *FunctionClient) ExecuteOnObjectAsync(
	ctx context.Context,
	objectName string,
	primaryKey string,
	apiName string,
	input any,
) (*FunctionResult, error) {
	if f == nil || f.client == nil {
		return nil, errors.New("osdk: client is nil")
	}
	if strings.TrimSpace(objectName) == "" || strings.TrimSpace(primaryKey) == "" || strings.TrimSpace(apiName) == "" {
		return nil, errors.New("osdk: objectName, primaryKey, and apiName are required")
	}
	payload := input
	if isNilInputValue(payload) {
		payload = map[string]any{}
	}
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/instances/%s/functions/%s:execute-async",
		url.PathEscape(objectName),
		url.PathEscape(primaryKey),
		url.PathEscape(apiName),
	)

	var raw json.RawMessage
	traceID, err := f.client.doJSON(ctx, http.MethodPost, path, payload, nil, &raw)
	if err != nil {
		return nil, err
	}
	return decodeFunctionResult(raw, traceID), nil
}

// GetRun retrieves an asynchronous function run via GET /api/v1/ontology/functions/runs/{runID}.
func (f *FunctionClient) GetRun(ctx context.Context, runID string) (*FunctionResult, error) {
	if f == nil || f.client == nil {
		return nil, errors.New("osdk: client is nil")
	}
	if strings.TrimSpace(runID) == "" {
		return nil, errors.New("osdk: runID is required")
	}
	path := fmt.Sprintf("/api/v1/ontology/functions/runs/%s", url.PathEscape(strings.TrimSpace(runID)))
	var raw json.RawMessage
	traceID, err := f.client.doJSON(ctx, http.MethodGet, path, nil, nil, &raw)
	if err != nil {
		return nil, err
	}
	res := decodeFunctionResult(raw, traceID)
	if res.RunID == "" {
		res.RunID = strings.TrimSpace(runID)
	}
	return res, nil
}

// GetFunctionRun is an alias for GetRun.
func (f *FunctionClient) GetFunctionRun(ctx context.Context, runID string) (*FunctionResult, error) {
	return f.GetRun(ctx, runID)
}

// WaitForRun polls GetRun until the run reaches a terminal status or ctx is canceled/expired.
func (f *FunctionClient) WaitForRun(ctx context.Context, runID string, pollInterval time.Duration) (*FunctionResult, error) {
	if f == nil || f.client == nil {
		return nil, errors.New("osdk: client is nil")
	}
	if pollInterval <= 0 {
		pollInterval = defaultFunctionPollInterval
	}
	sleepFn := f.client.sleepFn
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}
	for {
		res, err := f.GetRun(ctx, runID)
		if err != nil {
			return nil, err
		}
		if res.IsTerminal() {
			return res, nil
		}
		if err := sleepFn(ctx, pollInterval); err != nil {
			return nil, fmt.Errorf("osdk: wait for function run %q canceled: %w", runID, err)
		}
	}
}

// WaitForFunctionRun is an alias for WaitForRun.
func (f *FunctionClient) WaitForFunctionRun(ctx context.Context, runID string, pollInterval time.Duration) (*FunctionResult, error) {
	return f.WaitForRun(ctx, runID, pollInterval)
}
