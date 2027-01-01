package osdk

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ActionOption mutates an ActionRequest before it is dispatched.
type ActionOption func(*ActionRequest)

// WithIdempotencyKey sets an explicit idempotency key on an ActionRequest.
func WithIdempotencyKey(key string) ActionOption {
	return func(req *ActionRequest) {
		if req != nil {
			req.IdempotencyKey = key
		}
	}
}

// WithPurpose sets the business/audit purpose on an ActionRequest.
func WithPurpose(purpose string) ActionOption {
	return func(req *ActionRequest) {
		if req != nil {
			req.Purpose = purpose
		}
	}
}

// WithActor sets the acting principal ID and type on an ActionRequest.
func WithActor(actorID, actorType string) ActionOption {
	return func(req *ActionRequest) {
		if req != nil {
			req.ActorID = actorID
			req.ActorType = actorType
		}
	}
}

// ActionRequest represents the payload sent to LoamBase Action endpoints
// (validate / dry-run / stage / run).
type ActionRequest struct {
	PrimaryKeyValue  string         `json:"primaryKeyValue,omitempty"`
	PrimaryKeyValues []string       `json:"primaryKeyValues,omitempty"`
	Input            map[string]any `json:"input,omitempty"`
	TypedInput       any            `json:"-"`
	IdempotencyKey   string         `json:"idempotencyKey,omitempty"`
	ExecutionMode    string         `json:"executionMode,omitempty"`
	DryRun           *bool          `json:"dryRun,omitempty"`
	StageID          string         `json:"stageId,omitempty"`
	ParentRunID      string         `json:"parentRunId,omitempty"`
	ActorID          string         `json:"actorId,omitempty"`
	ActorType        string         `json:"actorType,omitempty"`
	Purpose          string         `json:"purpose,omitempty"`
	Scenario         string         `json:"scenario,omitempty"`
	DecisionID       string         `json:"decisionId,omitempty"`
	TraceID          string         `json:"traceId,omitempty"`
	RiskLevel        string         `json:"riskLevel,omitempty"`
}

// ActionResult represents the response from an Action lifecycle operation.
type ActionResult struct {
	ActionRunID  string         `json:"action_run_id,omitempty"`
	Status       string         `json:"status,omitempty"`
	DryRun       bool           `json:"dry_run,omitempty"`
	DryRunResult map[string]any `json:"dry_run_result,omitempty"`
	StageID      string         `json:"stage_id,omitempty"`
	ResultJSON   map[string]any `json:"result_json,omitempty"`
	ErrorMessage string         `json:"error_message,omitempty"`
	Warnings     []string       `json:"warnings,omitempty"`
	TraceID      string         `json:"trace_id,omitempty"`
}

// UnmarshalJSON decodes both snake_case and camelCase ActionResult wire payloads.
func (r *ActionResult) UnmarshalJSON(data []byte) error {
	type alias ActionResult
	var raw struct {
		alias
		ActionRunIDCamel  string         `json:"actionRunId"`
		DryRunCamel       bool           `json:"dryRun"`
		DryRunResultCamel map[string]any `json:"dryRunResult"`
		StageIDCamel      string         `json:"stageId"`
		ResultJSONCamel   map[string]any `json:"resultJson"`
		ErrorMessageCamel string         `json:"errorMessage"`
		TraceIDCamel      string         `json:"traceId"`
	}
	if err := decodeJSONWithNumber(data, &raw); err != nil {
		return err
	}
	*r = ActionResult(raw.alias)
	if r.ActionRunID == "" {
		r.ActionRunID = raw.ActionRunIDCamel
	}
	if !r.DryRun {
		r.DryRun = raw.DryRunCamel
	}
	if r.DryRunResult == nil {
		r.DryRunResult = raw.DryRunResultCamel
	}
	if r.StageID == "" {
		r.StageID = raw.StageIDCamel
	}
	if r.ResultJSON == nil {
		r.ResultJSON = raw.ResultJSONCamel
	}
	if r.ErrorMessage == "" {
		r.ErrorMessage = raw.ErrorMessageCamel
	}
	if r.TraceID == "" {
		r.TraceID = raw.TraceIDCamel
	}
	return nil
}

// DecodeResult decodes r.ResultJSON into dst using json.Decoder.UseNumber() to preserve numeric precision.
func (r *ActionResult) DecodeResult(dst any) error {
	if r == nil {
		return errors.New("osdk: action result is nil")
	}
	if dst == nil {
		return errors.New("osdk: destination is nil")
	}
	src := r.ResultJSON
	if src == nil {
		src = map[string]any{}
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("osdk: marshal action result_json: %w", err)
	}
	if err := decodeJSONWithNumber(raw, dst); err != nil {
		return fmt.Errorf("osdk: decode action result_json: %w", err)
	}
	return nil
}

// DecodeActionResult decodes r.ResultJSON directly into a strongly typed value Out using UseNumber().
func DecodeActionResult[Out any](r *ActionResult) (Out, error) {
	var out Out
	if err := r.DecodeResult(&out); err != nil {
		return out, err
	}
	return out, nil
}

// ActionClient invokes LoamBase Action 2PC lifecycle endpoints.
type ActionClient struct {
	client *Client
}

func generateHexIdempotencyKey() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("osdk: generate idempotency key: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

func (a *ActionClient) invoke(
	ctx context.Context,
	objectName string,
	actionName string,
	phase string,
	req ActionRequest,
	forceDryRun bool,
) (*ActionResult, error) {
	payload := req
	if payload.TypedInput != nil {
		merged := map[string]any{}
		if !isNilInputValue(payload.TypedInput) {
			raw, err := json.Marshal(payload.TypedInput)
			if err != nil {
				return nil, fmt.Errorf("osdk: marshal action TypedInput: %w", err)
			}
			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
				if err := decodeJSONWithNumber(trimmed, &merged); err != nil {
					return nil, fmt.Errorf("osdk: decode action TypedInput as JSON object: %w", err)
				}
				if merged == nil {
					merged = map[string]any{}
				}
			}
		}
		for k, v := range payload.Input {
			merged[k] = v
		}
		payload.Input = merged
	} else if payload.Input == nil {
		payload.Input = map[string]any{}
	}
	if strings.TrimSpace(payload.IdempotencyKey) == "" {
		key, err := generateHexIdempotencyKey()
		if err != nil {
			return nil, err
		}
		payload.IdempotencyKey = key
	}
	if forceDryRun && payload.DryRun == nil {
		v := true
		payload.DryRun = &v
	}

	path := fmt.Sprintf(
		"/api/v1/actions/objects/%s/actions/%s/%s",
		url.PathEscape(objectName),
		url.PathEscape(actionName),
		phase,
	)
	extraHeaders := map[string]string{
		"Idempotency-Key": payload.IdempotencyKey,
	}

	var res ActionResult
	traceID, err := a.client.doJSON(ctx, http.MethodPost, path, payload, extraHeaders, &res)
	if err != nil {
		return nil, err
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// Validate validates preconditions and parameters via POST /api/v1/actions/objects/{obj}/actions/{action}/validate.
func (a *ActionClient) Validate(ctx context.Context, objectName, actionName string, req ActionRequest) (*ActionResult, error) {
	return a.invoke(ctx, objectName, actionName, "validate", req, false)
}

// DryRun simulates execution and returns a diff preview via POST /api/v1/actions/objects/{obj}/actions/{action}/dry-run.
func (a *ActionClient) DryRun(ctx context.Context, objectName, actionName string, req ActionRequest) (*ActionResult, error) {
	return a.invoke(ctx, objectName, actionName, "dry-run", req, true)
}

// Stage stages an action run for 2PC approval/commit via POST /api/v1/actions/objects/{obj}/actions/{action}/stage.
func (a *ActionClient) Stage(ctx context.Context, objectName, actionName string, req ActionRequest) (*ActionResult, error) {
	return a.invoke(ctx, objectName, actionName, "stage", req, false)
}

// Execute runs an action directly via POST /api/v1/actions/objects/{obj}/actions/{action}/run.
func (a *ActionClient) Execute(ctx context.Context, objectName, actionName string, req ActionRequest) (*ActionResult, error) {
	return a.invoke(ctx, objectName, actionName, "run", req, false)
}

// Run is an alias for Execute.
func (a *ActionClient) Run(ctx context.Context, objectName, actionName string, req ActionRequest) (*ActionResult, error) {
	return a.Execute(ctx, objectName, actionName, req)
}

// Commit commits a staged action run via POST /api/v1/actions/runs/{runId}/commit.
func (a *ActionClient) Commit(ctx context.Context, runID string) (*ActionResult, error) {
	path := fmt.Sprintf("/api/v1/actions/runs/%s/commit", url.PathEscape(runID))
	var res ActionResult
	traceID, err := a.client.doJSON(ctx, http.MethodPost, path, map[string]any{}, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.ActionRunID == "" {
		res.ActionRunID = runID
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// Rollback rolls back a staged action run via POST /api/v1/actions/runs/{runId}/rollback.
func (a *ActionClient) Rollback(ctx context.Context, runID string) (*ActionResult, error) {
	path := fmt.Sprintf("/api/v1/actions/runs/%s/rollback", url.PathEscape(runID))
	var res ActionResult
	traceID, err := a.client.doJSON(ctx, http.MethodPost, path, map[string]any{}, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.ActionRunID == "" {
		res.ActionRunID = runID
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// GetRunStatus fetches the current status and output of an Action run via GET /api/v1/actions/runs/{runId}.
func (a *ActionClient) GetRunStatus(ctx context.Context, runID string) (*ActionResult, error) {
	path := fmt.Sprintf("/api/v1/actions/runs/%s", url.PathEscape(runID))
	var res ActionResult
	traceID, err := a.client.doJSON(ctx, http.MethodGet, path, nil, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.ActionRunID == "" {
		res.ActionRunID = runID
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// ActionRunListFilter configures query filters and pagination for GET /api/v1/actions/runs.
type ActionRunListFilter struct {
	ObjectName      string
	PrimaryKeyValue string
	ActionName      string
	StageID         string
	DecisionID      string
	Status          string
	Current         int
	Size            int
}

// ListRuns queries paginated Action execution history via GET /api/v1/actions/runs.
func (a *ActionClient) ListRuns(ctx context.Context, filter ActionRunListFilter) (*PageResult[map[string]any], error) {
	qs := url.Values{}
	if strings.TrimSpace(filter.ObjectName) != "" {
		qs.Set("objectName", filter.ObjectName)
	}
	if strings.TrimSpace(filter.PrimaryKeyValue) != "" {
		qs.Set("primaryKeyValue", filter.PrimaryKeyValue)
	}
	if strings.TrimSpace(filter.ActionName) != "" {
		qs.Set("actionName", filter.ActionName)
	}
	if strings.TrimSpace(filter.StageID) != "" {
		qs.Set("stageId", filter.StageID)
	}
	if strings.TrimSpace(filter.DecisionID) != "" {
		qs.Set("decisionId", filter.DecisionID)
	}
	if strings.TrimSpace(filter.Status) != "" {
		qs.Set("status", filter.Status)
	}
	current := filter.Current
	if current <= 0 {
		current = 1
	}
	size := filter.Size
	if size <= 0 {
		size = 20
	}
	qs.Set("current", strconv.Itoa(current))
	qs.Set("size", strconv.Itoa(size))

	path := "/api/v1/actions/runs?" + qs.Encode()
	var raw rawQueryResponse[map[string]any]
	if _, err := a.client.doJSON(ctx, http.MethodGet, path, nil, nil, &raw); err != nil {
		return nil, err
	}
	return raw.toPageResult(current, size), nil
}

// ActionStagePlanItem represents a single action step inside a composite ActionStagePlanRequest.
type ActionStagePlanItem struct {
	ObjectName       string         `json:"objectName"`
	ActionName       string         `json:"actionName"`
	PrimaryKeyValue  string         `json:"primaryKeyValue,omitempty"`
	PrimaryKeyValues []string       `json:"primaryKeyValues,omitempty"`
	Input            map[string]any `json:"input,omitempty"`
	Purpose          string         `json:"purpose,omitempty"`
	RiskLevel        string         `json:"riskLevel,omitempty"`
}

// ActionStagePlanRequest configures POST /api/v1/actions/stage-plan.
type ActionStagePlanRequest struct {
	PlanName       string                `json:"planName,omitempty"`
	IdempotencyKey string                `json:"idempotencyKey,omitempty"`
	Purpose        string                `json:"purpose,omitempty"`
	Scenario       string                `json:"scenario,omitempty"`
	DecisionID     string                `json:"decisionId,omitempty"`
	TraceID        string                `json:"traceId,omitempty"`
	RiskLevel      string                `json:"riskLevel,omitempty"`
	ImpactPreview  map[string]any        `json:"impactPreview,omitempty"`
	ShadowOnly     *bool                 `json:"shadowOnly,omitempty"`
	CaseID         string                `json:"caseId,omitempty"`
	Actions        []ActionStagePlanItem `json:"actions"`
}

// ActionStagePlanResult represents the response from staging, committing, or rolling back an ActionPlan.
type ActionStagePlanResult struct {
	StageID             string           `json:"stageId,omitempty"`
	PlanName            string           `json:"planName,omitempty"`
	Status              string           `json:"status,omitempty"`
	ActionCount         int              `json:"actionCount,omitempty"`
	RunIDs              []string         `json:"runIds,omitempty"`
	Runs                []ActionResult   `json:"runs,omitempty"`
	CombinedDiffPreview []map[string]any `json:"combinedDiffPreview,omitempty"`
	ImpactPreview       map[string]any   `json:"impactPreview,omitempty"`
	Warnings            []string         `json:"warnings,omitempty"`
	TraceID             string           `json:"traceId,omitempty"`
}

// UnmarshalJSON decodes both camelCase and snake_case ActionStagePlanResult payloads.
func (r *ActionStagePlanResult) UnmarshalJSON(data []byte) error {
	type alias ActionStagePlanResult
	var raw struct {
		alias
		StageIDSnake             string           `json:"stage_id"`
		PlanNameSnake            string           `json:"plan_name"`
		ActionCountSnake         int              `json:"action_count"`
		RunIDsSnake              []string         `json:"run_ids"`
		CombinedDiffPreviewSnake []map[string]any `json:"combined_diff_preview"`
		ImpactPreviewSnake       map[string]any   `json:"impact_preview"`
		TraceIDSnake             string           `json:"trace_id"`
	}
	if err := decodeJSONWithNumber(data, &raw); err != nil {
		return err
	}
	*r = ActionStagePlanResult(raw.alias)
	if r.StageID == "" {
		r.StageID = raw.StageIDSnake
	}
	if r.PlanName == "" {
		r.PlanName = raw.PlanNameSnake
	}
	if r.ActionCount == 0 {
		r.ActionCount = raw.ActionCountSnake
	}
	if len(r.RunIDs) == 0 && len(raw.RunIDsSnake) > 0 {
		r.RunIDs = raw.RunIDsSnake
	}
	if len(r.CombinedDiffPreview) == 0 && len(raw.CombinedDiffPreviewSnake) > 0 {
		r.CombinedDiffPreview = raw.CombinedDiffPreviewSnake
	}
	if r.ImpactPreview == nil {
		r.ImpactPreview = raw.ImpactPreviewSnake
	}
	if r.TraceID == "" {
		r.TraceID = raw.TraceIDSnake
	}
	return nil
}

// StagePlan stages a composite multi-action plan under a shared stageId via POST /api/v1/actions/stage-plan.
func (a *ActionClient) StagePlan(ctx context.Context, req ActionStagePlanRequest) (*ActionStagePlanResult, error) {
	payload := req
	if strings.TrimSpace(payload.IdempotencyKey) == "" {
		key, err := generateHexIdempotencyKey()
		if err != nil {
			return nil, err
		}
		payload.IdempotencyKey = key
	}
	extraHeaders := map[string]string{
		"Idempotency-Key": payload.IdempotencyKey,
	}
	var res ActionStagePlanResult
	traceID, err := a.client.doJSON(ctx, http.MethodPost, "/api/v1/actions/stage-plan", payload, extraHeaders, &res)
	if err != nil {
		return nil, err
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// CommitPlan commits all staged actions belonging to stageID via POST /api/v1/actions/stage-plan/{stageId}/commit.
func (a *ActionClient) CommitPlan(ctx context.Context, stageID string) (*ActionStagePlanResult, error) {
	path := fmt.Sprintf("/api/v1/actions/stage-plan/%s/commit", url.PathEscape(stageID))
	var res ActionStagePlanResult
	traceID, err := a.client.doJSON(ctx, http.MethodPost, path, map[string]any{}, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.StageID == "" {
		res.StageID = stageID
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}

// RollbackPlan rolls back all staged actions belonging to stageID via POST /api/v1/actions/stage-plan/{stageId}/rollback.
func (a *ActionClient) RollbackPlan(ctx context.Context, stageID, reason string) (*ActionStagePlanResult, error) {
	path := fmt.Sprintf("/api/v1/actions/stage-plan/%s/rollback", url.PathEscape(stageID))
	if strings.TrimSpace(reason) != "" {
		path += "?reason=" + url.QueryEscape(reason)
	}
	var res ActionStagePlanResult
	traceID, err := a.client.doJSON(ctx, http.MethodPost, path, map[string]any{}, nil, &res)
	if err != nil {
		return nil, err
	}
	if res.StageID == "" {
		res.StageID = stageID
	}
	if res.TraceID == "" {
		res.TraceID = traceID
	}
	return &res, nil
}
