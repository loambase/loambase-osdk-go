package osdk

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const defaultPermissionsTTL = 60 * time.Second

// UnitConversionResult holds the response from POST /api/v1/ontology/value-types:convert-unit.
type UnitConversionResult struct {
	FromValueType  string  `json:"fromValueType,omitempty"`
	ToValueType    string  `json:"toValueType,omitempty"`
	Dimension      string  `json:"dimension,omitempty"`
	SourceValue    float64 `json:"sourceValue,omitempty"`
	InputValue     float64 `json:"inputValue,omitempty"`
	SourceSymbol   string  `json:"sourceSymbol,omitempty"`
	ConvertedValue float64 `json:"convertedValue"`
	TargetSymbol   string  `json:"targetSymbol,omitempty"`
	TraceID        string  `json:"traceId,omitempty"`
}

// ConvertUnit performs deterministic same-dimension physical unit conversion via
// POST /api/v1/ontology/value-types:convert-unit.
func (c *Client) ConvertUnit(ctx context.Context, fromValueType, toValueType string, value float64) (*UnitConversionResult, error) {
	body := map[string]any{
		"fromValueType": fromValueType,
		"toValueType":   toValueType,
		"value":         value,
	}
	var res UnitConversionResult
	traceID, err := c.doJSON(ctx, http.MethodPost, "/api/v1/ontology/value-types:convert-unit", body, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.FromValueType == "" {
		res.FromValueType = fromValueType
	}
	if res.ToValueType == "" {
		res.ToValueType = toValueType
	}
	if res.SourceValue == 0 && res.InputValue != 0 {
		res.SourceValue = res.InputValue
	} else if res.InputValue == 0 && res.SourceValue != 0 {
		res.InputValue = res.SourceValue
	} else if res.SourceValue == 0 && res.InputValue == 0 {
		res.SourceValue = value
		res.InputValue = value
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// BatchQueryItemResult holds the outcome of one named sub-query in a BatchQueryResult.
type BatchQueryItemResult struct {
	OK           bool           `json:"ok"`
	Result       map[string]any `json:"result,omitempty"`
	ErrorCode    string         `json:"errorCode,omitempty"`
	ErrorMessage string         `json:"errorMessage,omitempty"`
}

// UnmarshalJSON decodes BatchQueryItemResult handling both string and numeric errorCode values.
func (r *BatchQueryItemResult) UnmarshalJSON(data []byte) error {
	var raw struct {
		OK           bool            `json:"ok"`
		Result       map[string]any  `json:"result"`
		ErrorCode    json.RawMessage `json:"errorCode"`
		ErrorMessage string          `json:"errorMessage"`
	}
	if err := decodeJSONWithNumber(data, &raw); err != nil {
		return err
	}
	r.OK = raw.OK
	r.Result = raw.Result
	r.ErrorCode = rawJSONCodeToString(raw.ErrorCode)
	r.ErrorMessage = raw.ErrorMessage
	return nil
}

// BatchQueryResult holds the response from POST /api/v1/ontology/query:batch.
type BatchQueryResult struct {
	ExecutedAt string                          `json:"executedAt,omitempty"`
	Results    map[string]BatchQueryItemResult `json:"results"`
	TraceID    string                          `json:"traceId,omitempty"`
}

// BatchQuery executes multiple named ontology QuerySpecs concurrently via POST /api/v1/ontology/query:batch.
func (c *Client) BatchQuery(ctx context.Context, queries map[string]map[string]any, failFast bool) (*BatchQueryResult, error) {
	if queries == nil {
		queries = map[string]map[string]any{}
	}
	body := map[string]any{
		"queries":  queries,
		"failFast": failFast,
	}
	var res BatchQueryResult
	traceID, err := c.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query:batch", body, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.Results == nil {
		res.Results = map[string]BatchQueryItemResult{}
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// FacetBucket represents a single value-count bucket in a facet distribution.
type FacetBucket struct {
	Value any    `json:"value"`
	Count int64  `json:"count"`
	Label string `json:"label,omitempty"`
}

// FacetFieldResult represents the facet counts and CLS masking flag for one ontology property.
type FacetFieldResult struct {
	PropertyAPIName string        `json:"propertyApiName,omitempty"`
	Masked          bool          `json:"masked,omitempty"`
	TotalDistinct   int           `json:"totalDistinct,omitempty"`
	Buckets         []FacetBucket `json:"buckets"`
}

// UnmarshalJSON accepts both backend FacetFieldResult objects and plain FacetBucket arrays.
func (f *FacetFieldResult) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		f.Buckets = []FacetBucket{}
		return nil
	}
	if trimmed[0] == '[' {
		var buckets []FacetBucket
		if err := decodeJSONWithNumber(trimmed, &buckets); err != nil {
			return err
		}
		if buckets == nil {
			buckets = []FacetBucket{}
		}
		f.Buckets = buckets
		f.TotalDistinct = len(buckets)
		return nil
	}
	type alias FacetFieldResult
	var raw alias
	if err := decodeJSONWithNumber(trimmed, &raw); err != nil {
		return err
	}
	*f = FacetFieldResult(raw)
	if f.Buckets == nil {
		f.Buckets = []FacetBucket{}
	}
	return nil
}

// FacetQueryResult holds the response from POST /api/v1/ontology/query:facets.
type FacetQueryResult struct {
	ObjectName string                      `json:"objectName,omitempty"`
	ExecutedAt string                      `json:"executedAt,omitempty"`
	Facets     map[string]FacetFieldResult `json:"facets"`
	TraceID    string                      `json:"traceId,omitempty"`
}

// Facets computes multi-dimensional facet counts via POST /api/v1/ontology/query:facets.
func (c *Client) Facets(ctx context.Context, objectName string, body map[string]any) (*FacetQueryResult, error) {
	payload := make(map[string]any, len(body)+1)
	for k, v := range body {
		payload[k] = v
	}
	payload["objectName"] = objectName

	var res FacetQueryResult
	traceID, err := c.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query:facets", payload, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.ObjectName == "" {
		res.ObjectName = objectName
	}
	if res.Facets == nil {
		res.Facets = map[string]FacetFieldResult{}
	} else {
		for k, entry := range res.Facets {
			if entry.PropertyAPIName == "" {
				entry.PropertyAPIName = k
				res.Facets[k] = entry
			}
		}
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// Explain inspects the execution plan of a QuerySpec without executing it via
// POST /api/v1/ontology/query/explain.
func (c *Client) Explain(ctx context.Context, spec map[string]any) (map[string]any, error) {
	if spec == nil {
		spec = map[string]any{}
	}
	var out map[string]any
	if _, err := c.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query/explain", spec, nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// DecisionEvaluateRequest mirrors backend DecisionEvaluateReqDTO with automatic Input -> EvidenceOverrides fallback.
type DecisionEvaluateRequest struct {
	Version              *int64         `json:"version,omitempty"`
	UseDraft             *bool          `json:"useDraft,omitempty"`
	ObjectID             string         `json:"objectId,omitempty"`
	SourceObject         map[string]any `json:"sourceObject,omitempty"`
	EvidenceOverrides    map[string]any `json:"evidenceOverrides,omitempty"`
	Input                map[string]any `json:"input,omitempty"`
	Parameters           map[string]any `json:"parameters,omitempty"`
	Thresholds           map[string]any `json:"thresholds,omitempty"`
	Dimensions           map[string]any `json:"dimensions,omitempty"`
	MissingBindingPolicy string         `json:"missingBindingPolicy,omitempty"`
	IncludeDrillDown     *bool          `json:"includeDrillDown,omitempty"`
	MaxDepth             *int           `json:"maxDepth,omitempty"`
}

// DecisionVerdict represents the real backend DecisionVerdictDTO with backward-compatible Verdict fallback.
type DecisionVerdict struct {
	ModelAPIName  string           `json:"modelApiName,omitempty"`
	ModelVersion  int64            `json:"modelVersion,omitempty"`
	Mode          string           `json:"mode,omitempty"`
	TargetObject  string           `json:"targetObject,omitempty"`
	ObjectID      string           `json:"objectId,omitempty"`
	Status        string           `json:"status,omitempty"`
	GateTriggered any              `json:"gateTriggered,omitempty"`
	Primary       map[string]any   `json:"primary,omitempty"`
	Hits          []map[string]any `json:"hits,omitempty"`
	TotalScore    *float64         `json:"totalScore,omitempty"`
	Grade         string           `json:"grade,omitempty"`
	GradeLabel    string           `json:"gradeLabel,omitempty"`
	Verdict       string           `json:"verdict,omitempty"`
	Decision      string           `json:"decision,omitempty"`
	Raw           map[string]any   `json:"-"`
}

// IsGateTriggered reports whether a guardrail gate short-circuited the decision.
func (v DecisionVerdict) IsGateTriggered() bool {
	return isDecisionGateTriggered(v.GateTriggered, v.Status)
}

// EffectiveVerdict returns a backward-compatible verdict ("BLOCK" / "PASS" / explicit verdict / status).
func (v DecisionVerdict) EffectiveVerdict() string {
	explicit := strings.TrimSpace(v.Verdict)
	if explicit == "" {
		explicit = strings.TrimSpace(v.Decision)
	}
	return resolveDecisionVerdict(explicit, v.GateTriggered, v.Status)
}

// UnmarshalJSON decodes DecisionVerdictDTO while preserving Raw and populating compatibility Verdict.
func (v *DecisionVerdict) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	type alias DecisionVerdict
	var decoded alias
	if err := decodeJSONWithNumber(trimmed, &decoded); err != nil {
		return err
	}
	var rawMap map[string]any
	_ = decodeJSONWithNumber(trimmed, &rawMap)
	*v = DecisionVerdict(decoded)
	v.Raw = rawMap
	if strings.TrimSpace(v.Verdict) == "" {
		v.Verdict = v.EffectiveVerdict()
	}
	return nil
}

func isDecisionGateTriggered(gateTriggered any, status string) bool {
	if strings.EqualFold(strings.TrimSpace(status), "GATE_SHORT_CIRCUIT") {
		return true
	}
	if gateTriggered == nil {
		return false
	}
	switch g := gateTriggered.(type) {
	case bool:
		return g
	case map[string]any:
		return len(g) > 0
	default:
		return true
	}
}

func resolveDecisionVerdict(explicit string, gateTriggered any, status string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	if isDecisionGateTriggered(gateTriggered, status) {
		return "BLOCK"
	}
	st := strings.TrimSpace(status)
	switch strings.ToUpper(st) {
	case "DECIDED", "NO_MATCH", "PASS", "PASSED":
		return "PASS"
	default:
		return st
	}
}

func normalizeDecisionEvaluateBody(body map[string]any) map[string]any {
	if len(body) == 0 {
		return map[string]any{}
	}
	normalized := make(map[string]any, len(body)+2)
	for k, v := range body {
		normalized[k] = v
	}
	if _, hasOverrides := normalized["evidenceOverrides"]; !hasOverrides {
		if inp, ok := normalized["input"]; ok && inp != nil {
			normalized["evidenceOverrides"] = inp
		}
	}
	if _, hasObjID := normalized["objectId"]; !hasObjID {
		if pk, ok := normalized["primaryKeyValue"]; ok && pk != nil {
			normalized["objectId"] = fmt.Sprint(pk)
		}
	}
	return normalized
}

func enrichDecisionVerdictMap(out map[string]any) map[string]any {
	if len(out) == 0 {
		return out
	}
	existing, _ := out["verdict"].(string)
	if strings.TrimSpace(existing) != "" {
		return out
	}
	decision, _ := out["decision"].(string)
	status, _ := out["status"].(string)
	if resolved := resolveDecisionVerdict(decision, out["gateTriggered"], status); resolved != "" {
		out["verdict"] = resolved
	}
	return out
}

// DecisionClient evaluates ontology-native DMN Decision Models.
type DecisionClient struct {
	client *Client
}

// Evaluate evaluates a Decision Model for a single target via
// POST /api/v1/ontology/decision-models/{modelAPIName}:evaluate.
// Automatically populates evidenceOverrides from input and objectId from primaryKeyValue if omitted,
// and enriches real DecisionVerdictDTO responses with a backward-compatible "verdict" key.
func (d *DecisionClient) Evaluate(ctx context.Context, modelAPIName string, body map[string]any) (map[string]any, error) {
	payload := normalizeDecisionEvaluateBody(body)
	path := fmt.Sprintf("/api/v1/ontology/decision-models/%s:evaluate", url.PathEscape(modelAPIName))
	var out map[string]any
	if _, err := d.client.doJSON(ctx, http.MethodPost, path, payload, nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return enrichDecisionVerdictMap(out), nil
}

// EvaluateVerdict evaluates a Decision Model and decodes the response into a typed DecisionVerdict.
func (d *DecisionClient) EvaluateVerdict(ctx context.Context, modelAPIName string, req DecisionEvaluateRequest) (*DecisionVerdict, error) {
	if len(req.EvidenceOverrides) == 0 && len(req.Input) > 0 {
		req.EvidenceOverrides = req.Input
	}
	path := fmt.Sprintf("/api/v1/ontology/decision-models/%s:evaluate", url.PathEscape(modelAPIName))
	var verdict DecisionVerdict
	if _, err := d.client.doJSON(ctx, http.MethodPost, path, req, nil, &verdict); err != nil {
		return nil, err
	}
	return &verdict, nil
}

// EvaluateBatch evaluates a Decision Model across a batch of targets via
// POST /api/v1/ontology/decision-models/{modelAPIName}:evaluate-batch.
func (d *DecisionClient) EvaluateBatch(ctx context.Context, modelAPIName string, body map[string]any) (map[string]any, error) {
	payload := make(map[string]any, len(body))
	for k, v := range body {
		payload[k] = v
	}
	if rawItems, ok := payload["items"].([]map[string]any); ok {
		norm := make([]map[string]any, len(rawItems))
		for i, item := range rawItems {
			norm[i] = normalizeDecisionEvaluateBody(item)
		}
		payload["items"] = norm
	} else if rawItems, ok := payload["items"].([]any); ok {
		norm := make([]any, len(rawItems))
		for i, item := range rawItems {
			if m, ok := item.(map[string]any); ok {
				norm[i] = normalizeDecisionEvaluateBody(m)
			} else {
				norm[i] = item
			}
		}
		payload["items"] = norm
	}
	path := fmt.Sprintf("/api/v1/ontology/decision-models/%s:evaluate-batch", url.PathEscape(modelAPIName))
	var out map[string]any
	if _, err := d.client.doJSON(ctx, http.MethodPost, path, payload, nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// WorkflowStartRequest configures POST /api/v1/workflows/instances.
// WorkflowName falls back to DefinitionID and Input falls back to Context when omitted.
type WorkflowStartRequest struct {
	DefinitionID   string         `json:"definitionId,omitempty"`
	WorkflowName   string         `json:"workflowName,omitempty"`
	Version        *int           `json:"version,omitempty"`
	BusinessKey    string         `json:"businessKey,omitempty"`
	Context        map[string]any `json:"context,omitempty"`
	Input          map[string]any `json:"input,omitempty"`
	TimeoutSeconds *int           `json:"timeoutSeconds,omitempty"`
}

// WorkflowTask describes a workflow human task returned by GET /api/v1/workflows/tasks.
// UnmarshalJSON accepts both backend "id" and legacy "taskId".
type WorkflowTask struct {
	ID            string         `json:"id,omitempty"`
	TaskID        string         `json:"taskId,omitempty"`
	InstanceID    string         `json:"instanceId,omitempty"`
	NodeInstID    string         `json:"nodeInstId,omitempty"`
	NodeDefID     string         `json:"nodeDefId,omitempty"`
	Title         string         `json:"title,omitempty"`
	Status        string         `json:"status,omitempty"`
	Assignee      string         `json:"assignee,omitempty"`
	ActionPayload map[string]any `json:"actionPayload,omitempty"`
}

// EffectiveID returns ID if non-empty, otherwise TaskID.
func (t WorkflowTask) EffectiveID() string {
	if strings.TrimSpace(t.ID) != "" {
		return t.ID
	}
	return t.TaskID
}

// UnmarshalJSON populates both ID and TaskID whether the server returned "id" or "taskId".
func (t *WorkflowTask) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	type alias WorkflowTask
	var raw alias
	if err := decodeJSONWithNumber(trimmed, &raw); err != nil {
		return err
	}
	*t = WorkflowTask(raw)
	if strings.TrimSpace(t.ID) == "" && strings.TrimSpace(t.TaskID) != "" {
		t.ID = t.TaskID
	} else if strings.TrimSpace(t.TaskID) == "" && strings.TrimSpace(t.ID) != "" {
		t.TaskID = t.ID
	}
	return nil
}

// WorkflowClient starts workflows, inspects instances, and handles human approval tasks.
type WorkflowClient struct {
	client *Client
}

// Start launches a new workflow instance via POST /api/v1/workflows/instances.
func (w *WorkflowClient) Start(ctx context.Context, workflowName string, input map[string]any) (map[string]any, error) {
	return w.StartWorkflow(ctx, WorkflowStartRequest{
		DefinitionID: workflowName,
		WorkflowName: workflowName,
		Context:      input,
		Input:        input,
	})
}

// StartWorkflow launches a new workflow instance via POST /api/v1/workflows/instances,
// mapping WorkflowName -> definitionId and Input -> context when needed and normalizing
// raw JSON string responses ("wf_inst_123") into {"instanceId": "..."}.
func (w *WorkflowClient) StartWorkflow(ctx context.Context, req WorkflowStartRequest) (map[string]any, error) {
	defID := strings.TrimSpace(req.DefinitionID)
	if defID == "" {
		defID = strings.TrimSpace(req.WorkflowName)
	}
	ctxMap := req.Context
	if ctxMap == nil {
		ctxMap = req.Input
	}
	if ctxMap == nil {
		ctxMap = map[string]any{}
	}
	body := map[string]any{
		"definitionId": defID,
		"workflowName": defID,
		"context":      ctxMap,
		"input":        ctxMap,
	}
	if req.Version != nil {
		body["version"] = *req.Version
	}
	if strings.TrimSpace(req.BusinessKey) != "" {
		body["businessKey"] = strings.TrimSpace(req.BusinessKey)
	}
	if req.TimeoutSeconds != nil {
		body["timeoutSeconds"] = *req.TimeoutSeconds
	}

	var raw json.RawMessage
	if _, err := w.client.doJSON(ctx, http.MethodPost, "/api/v1/workflows/instances", body, nil, &raw); err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]any{"workflowName": defID, "definitionId": defID}, nil
	}
	if trimmed[0] == '"' {
		var instanceID string
		if err := json.Unmarshal(trimmed, &instanceID); err == nil {
			return map[string]any{
				"instanceId":   instanceID,
				"workflowName": defID,
				"definitionId": defID,
			}, nil
		}
	}
	var out map[string]any
	if err := decodeJSONWithNumber(trimmed, &out); err != nil {
		return nil, fmt.Errorf("osdk: decode workflow start response: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	if _, hasInstID := out["instanceId"]; !hasInstID {
		if idVal, ok := out["id"]; ok && idVal != nil {
			out["instanceId"] = idVal
		}
	}
	return out, nil
}

// GetInstance fetches a workflow instance by ID via GET /api/v1/workflows/instances/{instanceID}.
func (w *WorkflowClient) GetInstance(ctx context.Context, instanceID string) (map[string]any, error) {
	path := fmt.Sprintf("/api/v1/workflows/instances/%s", url.PathEscape(instanceID))
	var out map[string]any
	if _, err := w.client.doJSON(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func normalizeWorkflowTaskMaps(tasks []map[string]any) []map[string]any {
	if tasks == nil {
		return []map[string]any{}
	}
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if _, hasTaskID := task["taskId"]; !hasTaskID {
			if idVal, ok := task["id"]; ok && idVal != nil {
				task["taskId"] = idVal
			}
		} else if _, hasID := task["id"]; !hasID {
			if tidVal, ok := task["taskId"]; ok && tidVal != nil {
				task["id"] = tidVal
			}
		}
	}
	return tasks
}

// ListTasks queries workflow human tasks via GET /api/v1/workflows/tasks.
// Normalizes each task entry so both "id" and "taskId" are populated.
func (w *WorkflowClient) ListTasks(ctx context.Context, filter map[string]any) ([]map[string]any, error) {
	path := "/api/v1/workflows/tasks"
	if len(filter) > 0 {
		qs := url.Values{}
		keys := make([]string, 0, len(filter))
		for k := range filter {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := filter[k]
			if v == nil {
				continue
			}
			qs.Set(k, fmt.Sprint(v))
		}
		if encoded := qs.Encode(); encoded != "" {
			path += "?" + encoded
		}
	}

	var raw json.RawMessage
	if _, err := w.client.doJSON(ctx, http.MethodGet, path, nil, nil, &raw); err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []map[string]any{}, nil
	}
	if trimmed[0] == '[' {
		var list []map[string]any
		if err := decodeJSONWithNumber(trimmed, &list); err != nil {
			return nil, fmt.Errorf("osdk: decode workflow tasks array: %w", err)
		}
		return normalizeWorkflowTaskMaps(list), nil
	}
	var page struct {
		Records []map[string]any `json:"records"`
		Items   []map[string]any `json:"items"`
	}
	if err := decodeJSONWithNumber(trimmed, &page); err != nil {
		return nil, fmt.Errorf("osdk: decode workflow tasks page: %w", err)
	}
	if len(page.Records) > 0 {
		return normalizeWorkflowTaskMaps(page.Records), nil
	}
	if len(page.Items) > 0 {
		return normalizeWorkflowTaskMaps(page.Items), nil
	}
	return []map[string]any{}, nil
}

// CompleteTask completes a workflow task via POST /api/v1/workflows/tasks/{taskID}/complete.
// Wraps flat output maps under "variables" to match WorkflowTaskCompleteReqDTO unless
// "outcome" or "variables" is already supplied, and normalizes raw JSON boolean responses.
func (w *WorkflowClient) CompleteTask(ctx context.Context, taskID string, output map[string]any) (map[string]any, error) {
	var payload map[string]any
	if len(output) == 0 {
		payload = map[string]any{}
	} else {
		_, hasOutcome := output["outcome"]
		_, hasVariables := output["variables"]
		if hasOutcome || hasVariables {
			payload = output
		} else {
			payload = map[string]any{"variables": output}
		}
	}
	path := fmt.Sprintf("/api/v1/workflows/tasks/%s/complete", url.PathEscape(taskID))
	var raw json.RawMessage
	if _, err := w.client.doJSON(ctx, http.MethodPost, path, payload, nil, &raw); err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]any{"taskId": taskID}, nil
	}
	if trimmed[0] == '{' {
		var out map[string]any
		if err := decodeJSONWithNumber(trimmed, &out); err != nil {
			return nil, fmt.Errorf("osdk: decode workflow complete task response: %w", err)
		}
		if out == nil {
			out = map[string]any{}
		}
		return out, nil
	}
	var completed bool
	if err := json.Unmarshal(trimmed, &completed); err == nil {
		return map[string]any{
			"taskId":    taskID,
			"completed": completed,
		}, nil
	}
	return map[string]any{"taskId": taskID}, nil
}

// CompleteWorkflowTask is an alias for CompleteTask.
func (w *WorkflowClient) CompleteWorkflowTask(ctx context.Context, taskID string, output map[string]any) (map[string]any, error) {
	return w.CompleteTask(ctx, taskID, output)
}

// MediaAsset describes a media asset bound to an ontology object instance.
type MediaAsset struct {
	AssetID         string `json:"assetId,omitempty"`
	BindingID       string `json:"bindingId,omitempty"`
	ObjectName      string `json:"objectName,omitempty"`
	ObjectPK        string `json:"objectPk,omitempty"`
	PropertyAPIName string `json:"propertyApiName,omitempty"`
	FileName        string `json:"fileName,omitempty"`
	MimeType        string `json:"mimeType,omitempty"`
	Modality        string `json:"modality,omitempty"`
	SizeBytes       int64  `json:"sizeBytes,omitempty"`
	PageCount       *int   `json:"pageCount,omitempty"`
	DurationMs      *int64 `json:"durationMs,omitempty"`
	IngestionStatus string `json:"ingestionStatus,omitempty"`
	ChunkCount      int    `json:"chunkCount,omitempty"`
	ErrorMessage    string `json:"errorMessage,omitempty"`
	Caption         string `json:"caption,omitempty"`
	SourceChannel   string `json:"sourceChannel,omitempty"`
	CreateTime      string `json:"createTime,omitempty"`
	UpdateTime      string `json:"updateTime,omitempty"`
	Deduplicated    bool   `json:"deduplicated,omitempty"`
}

// MediaStreamURL holds a short-lived authorized streaming/download URL for a media asset.
type MediaStreamURL struct {
	AssetID          string `json:"assetId,omitempty"`
	ObjectName       string `json:"objectName,omitempty"`
	ObjectPK         string `json:"objectPk,omitempty"`
	FileName         string `json:"fileName,omitempty"`
	MimeType         string `json:"mimeType,omitempty"`
	SizeBytes        int64  `json:"sizeBytes,omitempty"`
	Modality         string `json:"modality,omitempty"`
	URL              string `json:"url,omitempty"`
	ExpiresInSeconds int    `json:"expiresInSeconds,omitempty"`
	TraceID          string `json:"traceId,omitempty"`
}

// MediaUploadPrepareRequest configures POST /api/v1/media/upload:prepare.
type MediaUploadPrepareRequest struct {
	FileName        string `json:"fileName"`
	MimeType        string `json:"mimeType"`
	SizeBytes       int64  `json:"sizeBytes"`
	ContentSHA256   string `json:"contentSha256,omitempty"`
	ObjectName      string `json:"objectName"`
	ObjectPK        string `json:"objectPk"`
	PropertyAPIName string `json:"propertyApiName"`
	Caption         string `json:"caption,omitempty"`
	SourceChannel   string `json:"sourceChannel,omitempty"`
}

// MediaUploadPrepareResult holds the response from POST /api/v1/media/upload:prepare.
type MediaUploadPrepareResult struct {
	AssetID          string            `json:"assetId,omitempty"`
	BindingID        string            `json:"bindingId,omitempty"`
	Deduplicated     bool              `json:"deduplicated,omitempty"`
	UploadURL        string            `json:"uploadUrl,omitempty"`
	StorageKey       string            `json:"storageKey,omitempty"`
	RequiredHeaders  map[string]string `json:"requiredHeaders,omitempty"`
	ExpiresInSeconds int               `json:"expiresInSeconds,omitempty"`
	Modality         string            `json:"modality,omitempty"`
	IngestionStatus  string            `json:"ingestionStatus,omitempty"`
	TraceID          string            `json:"traceId,omitempty"`
}

// MediaCommitRequest configures POST /api/v1/media/{assetId}:commit.
type MediaCommitRequest struct {
	ObjectName      string `json:"objectName"`
	ObjectPK        string `json:"objectPk"`
	PropertyAPIName string `json:"propertyApiName"`
	Caption         string `json:"caption,omitempty"`
	SourceChannel   string `json:"sourceChannel,omitempty"`
	SyncIndex       *bool  `json:"syncIndex,omitempty"`
}

// MediaUploadRequest specifies a full end-to-end prepare -> PUT -> commit upload.
type MediaUploadRequest struct {
	ObjectName      string
	ObjectPK        string
	PropertyAPIName string
	FileName        string
	MimeType        string
	Content         []byte
	Caption         string
	SourceChannel   string
	SyncIndex       *bool
}

// MediaClient manages governed unstructured media assets bound to ontology instances.
type MediaClient struct {
	client *Client
}

// List returns media assets bound to an ontology instance via
// GET /api/v1/ontology/objects/{objectName}/instances/{primaryKey}/media.
func (m *MediaClient) List(ctx context.Context, objectName, primaryKey, propertyAPIName string) ([]MediaAsset, error) {
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/instances/%s/media",
		url.PathEscape(objectName),
		url.PathEscape(primaryKey),
	)
	if strings.TrimSpace(propertyAPIName) != "" {
		path += "?propertyApiName=" + url.QueryEscape(propertyAPIName)
	}
	var out []MediaAsset
	if _, err := m.client.doJSON(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return []MediaAsset{}, nil
	}
	return out, nil
}

// GetStreamURL fetches a short-lived authorized stream/download URL via
// GET /api/v1/media/{assetID}/stream-url.
func (m *MediaClient) GetStreamURL(ctx context.Context, assetID string) (*MediaStreamURL, error) {
	path := fmt.Sprintf("/api/v1/media/%s/stream-url", url.PathEscape(assetID))
	var res MediaStreamURL
	traceID, err := m.client.doJSON(ctx, http.MethodGet, path, nil, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.AssetID == "" {
		res.AssetID = assetID
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// PrepareUpload requests a presigned upload URL or SHA-256 deduplicated binding via
// POST /api/v1/media/upload:prepare.
func (m *MediaClient) PrepareUpload(ctx context.Context, req MediaUploadPrepareRequest) (*MediaUploadPrepareResult, error) {
	var res MediaUploadPrepareResult
	traceID, err := m.client.doJSON(ctx, http.MethodPost, "/api/v1/media/upload:prepare", req, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// CommitUpload confirms direct object storage upload completion and triggers ingestion via
// POST /api/v1/media/{assetID}:commit.
func (m *MediaClient) CommitUpload(ctx context.Context, assetID string, req MediaCommitRequest) (*MediaAsset, error) {
	path := fmt.Sprintf("/api/v1/media/%s:commit", url.PathEscape(assetID))
	var res MediaAsset
	if _, err := m.client.doJSON(ctx, http.MethodPost, path, req, nil, &res); err != nil {
		return nil, err
	}
	if res.AssetID == "" {
		res.AssetID = assetID
	}
	return &res, nil
}

// Upload performs the complete SHA-256 deduplicated media upload flow:
// computes sha256.Sum256(req.Content), calls PrepareUpload, PUTs bytes to UploadURL with
// RequiredHeaders when !prep.Deduplicated, and commits via CommitUpload.
func (m *MediaClient) Upload(ctx context.Context, req MediaUploadRequest) (*MediaAsset, error) {
	if strings.TrimSpace(req.FileName) == "" {
		return nil, errors.New("osdk: MediaUploadRequest.FileName is required")
	}
	if strings.TrimSpace(req.ObjectName) == "" || strings.TrimSpace(req.ObjectPK) == "" || strings.TrimSpace(req.PropertyAPIName) == "" {
		return nil, errors.New("osdk: MediaUploadRequest.ObjectName, ObjectPK, and PropertyAPIName are required")
	}

	mimeType := strings.TrimSpace(req.MimeType)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	sum := sha256.Sum256(req.Content)
	shaHex := hex.EncodeToString(sum[:])

	prep, err := m.PrepareUpload(ctx, MediaUploadPrepareRequest{
		FileName:        req.FileName,
		MimeType:        mimeType,
		SizeBytes:       int64(len(req.Content)),
		ContentSHA256:   shaHex,
		ObjectName:      req.ObjectName,
		ObjectPK:        req.ObjectPK,
		PropertyAPIName: req.PropertyAPIName,
		Caption:         req.Caption,
		SourceChannel:   req.SourceChannel,
	})
	if err != nil {
		return nil, err
	}

	if prep.Deduplicated {
		return &MediaAsset{
			AssetID:         prep.AssetID,
			BindingID:       prep.BindingID,
			ObjectName:      req.ObjectName,
			ObjectPK:        req.ObjectPK,
			PropertyAPIName: req.PropertyAPIName,
			FileName:        req.FileName,
			MimeType:        mimeType,
			Modality:        prep.Modality,
			SizeBytes:       int64(len(req.Content)),
			IngestionStatus: prep.IngestionStatus,
			Caption:         req.Caption,
			SourceChannel:   req.SourceChannel,
			Deduplicated:    true,
		}, nil
	}

	if strings.TrimSpace(prep.UploadURL) == "" {
		return nil, errors.New("osdk: prepare upload response missing uploadUrl")
	}
	if strings.TrimSpace(prep.AssetID) == "" {
		return nil, errors.New("osdk: prepare upload response missing assetId")
	}

	putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, prep.UploadURL, bytes.NewReader(req.Content))
	if err != nil {
		return nil, fmt.Errorf("osdk: build media PUT request: %w", err)
	}
	putReq.ContentLength = int64(len(req.Content))

	hasContentType := false
	for k, v := range prep.RequiredHeaders {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		if strings.EqualFold(k, "Content-Type") {
			hasContentType = true
		}
		putReq.Header.Set(k, v)
	}
	if !hasContentType && mimeType != "" {
		putReq.Header.Set("Content-Type", mimeType)
	}

	putResp, err := m.client.httpClient.Do(putReq)
	if err != nil {
		return nil, fmt.Errorf("osdk: media upload PUT failed: %w", err)
	}
	defer putResp.Body.Close()

	if putResp.StatusCode < 200 || putResp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(putResp.Body, 4096))
		msg := strings.TrimSpace(string(rawErr))
		if msg == "" {
			msg = fmt.Sprintf("media upload PUT failed with status %d", putResp.StatusCode)
		}
		return nil, &Error{
			StatusCode: putResp.StatusCode,
			Code:       "MEDIA_UPLOAD_FAILED",
			Message:    msg,
			TraceID:    putResp.Header.Get("X-Trace-Id"),
		}
	}

	return m.CommitUpload(ctx, prep.AssetID, MediaCommitRequest{
		ObjectName:      req.ObjectName,
		ObjectPK:        req.ObjectPK,
		PropertyAPIName: req.PropertyAPIName,
		Caption:         req.Caption,
		SourceChannel:   req.SourceChannel,
		SyncIndex:       req.SyncIndex,
	})
}

// Unbind removes a media binding from an ontology instance via
// DELETE /api/v1/ontology/objects/{objectName}/instances/{primaryKey}/media/{bindingID}.
func (m *MediaClient) Unbind(ctx context.Context, objectName, primaryKey, bindingID string) error {
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/instances/%s/media/%s",
		url.PathEscape(objectName),
		url.PathEscape(primaryKey),
		url.PathEscape(bindingID),
	)
	_, err := m.client.doJSON(ctx, http.MethodDelete, path, nil, nil, nil)
	return err
}

// MyPermissions represents the current principal's workspace RBAC and resource grants.
type MyPermissions struct {
	WorkspaceID string                         `json:"workspaceId,omitempty"`
	Permissions map[string]map[string][]string `json:"permissions"`
	GlobalRoles []string                       `json:"globalRoles"`
	TraceID     string                         `json:"traceId,omitempty"`
}

// PermissionsClient queries and caches the current principal's effective workspace permissions.
type PermissionsClient struct {
	client *Client
	ttl    time.Duration
	now    func() time.Time

	mu          sync.RWMutex
	cached      *MyPermissions
	cachedUntil time.Time
}

// GetMyPermissions fetches GET /api/v1/access-control/my-permissions with a concurrency-safe 60s TTL cache.
// Set force=true to bypass the cache and refresh immediately.
func (p *PermissionsClient) GetMyPermissions(ctx context.Context, force bool) (*MyPermissions, error) {
	nowFn := p.now
	if nowFn == nil {
		nowFn = time.Now
	}
	ttl := p.ttl
	if ttl <= 0 {
		ttl = defaultPermissionsTTL
	}

	if !force {
		p.mu.RLock()
		if p.cached != nil && nowFn().Before(p.cachedUntil) {
			cp := cloneMyPermissions(p.cached)
			p.mu.RUnlock()
			return cp, nil
		}
		p.mu.RUnlock()
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if !force && p.cached != nil && nowFn().Before(p.cachedUntil) {
		return cloneMyPermissions(p.cached), nil
	}

	var res MyPermissions
	traceID, err := p.client.doJSON(ctx, http.MethodGet, "/api/v1/access-control/my-permissions", nil, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.Permissions == nil {
		res.Permissions = map[string]map[string][]string{}
	}
	if res.GlobalRoles == nil {
		res.GlobalRoles = []string{}
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}

	p.cached = cloneMyPermissions(&res)
	p.cachedUntil = nowFn().Add(ttl)
	return cloneMyPermissions(p.cached), nil
}

// Can checks whether the current principal holds permission on (resourceType, resourceKey).
func (p *PermissionsClient) Can(ctx context.Context, resourceType, resourceKey, permission string) (bool, error) {
	perms, err := p.GetMyPermissions(ctx, false)
	if err != nil {
		return false, err
	}
	for _, role := range perms.GlobalRoles {
		switch strings.ToUpper(strings.TrimSpace(role)) {
		case "ADMIN", "WS_ADMIN", "PLATFORM_ADMIN", "*":
			return true, nil
		}
	}

	bucket, ok := perms.Permissions[resourceType]
	if !ok {
		bucket, ok = perms.Permissions[strings.ToUpper(resourceType)]
	}
	if !ok {
		for k, v := range perms.Permissions {
			if strings.EqualFold(k, resourceType) {
				bucket = v
				ok = true
				break
			}
		}
	}
	if !ok || bucket == nil {
		return false, nil
	}

	target := strings.ToUpper(strings.TrimSpace(permission))
	hasGrant := func(grants []string) bool {
		for _, g := range grants {
			up := strings.ToUpper(strings.TrimSpace(g))
			if up == "*" || up == target {
				return true
			}
		}
		return false
	}

	if grants, exists := bucket[resourceKey]; exists && hasGrant(grants) {
		return true, nil
	}
	if wildcard, exists := bucket["*"]; exists && hasGrant(wildcard) {
		return true, nil
	}
	return false, nil
}

// Invalidate clears the cached permission snapshot so the next call fetches fresh data.
func (p *PermissionsClient) Invalidate() {
	p.mu.Lock()
	p.cached = nil
	p.cachedUntil = time.Time{}
	p.mu.Unlock()
}

func cloneMyPermissions(src *MyPermissions) *MyPermissions {
	if src == nil {
		return nil
	}
	permsCopy := make(map[string]map[string][]string, len(src.Permissions))
	for rType, bucket := range src.Permissions {
		bCopy := make(map[string][]string, len(bucket))
		for rKey, grants := range bucket {
			bCopy[rKey] = append([]string(nil), grants...)
		}
		permsCopy[rType] = bCopy
	}
	rolesCopy := append([]string(nil), src.GlobalRoles...)
	if rolesCopy == nil {
		rolesCopy = []string{}
	}
	return &MyPermissions{
		WorkspaceID: src.WorkspaceID,
		Permissions: permsCopy,
		GlobalRoles: rolesCopy,
		TraceID:     src.TraceID,
	}
}
