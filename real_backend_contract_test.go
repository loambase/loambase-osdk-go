package osdk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRealBackendValueTypeSpecDTODeserialization(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"code": 200,
			"data": [
				{
					"apiName": "sys.currency_cny",
					"name": null,
					"displayName": "人民币",
					"description": "Chinese Yuan",
					"baseType": "DECIMAL",
					"unit": {"symbol": "¥", "dimension": "CURRENCY", "code": "CNY", "canonicalFactor": 1.0, "toSiFactor": 1.0},
					"validation": {"min": 0.0, "max": 99999999.99},
					"semantics": {"polarity": "HIGHER_IS_BETTER", "semanticType": "CURRENCY"}
				},
				{
					"name": "legacy.temp",
					"unit": "°C",
					"dimension": "TEMPERATURE",
					"polarity": "TARGET_BAND",
					"minVal": -40.0,
					"maxVal": 150.0
				}
			]
		}`))
	}))
	defer srv.Close()

	client, err := NewClient(Config{BaseURL: srv.URL, Token: "pat"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	vts, err := client.ListValueTypes(context.Background())
	if err != nil {
		t.Fatalf("ListValueTypes: %v", err)
	}
	if len(vts) != 2 {
		t.Fatalf("expected 2 value types, got %d", len(vts))
	}

	real := vts[0]
	if real.Name != "sys.currency_cny" || real.APIName != "sys.currency_cny" || real.EffectiveName() != "sys.currency_cny" {
		t.Fatalf("unexpected real name/apiName: %+v", real)
	}
	if real.DisplayName != "人民币" || real.BaseType != "DECIMAL" || real.Description != "Chinese Yuan" {
		t.Fatalf("unexpected real metadata: %+v", real)
	}
	if real.Unit != "¥" || real.Dimension != "CURRENCY" || real.Polarity != "HIGHER_IS_BETTER" {
		t.Fatalf("unexpected real unit/dimension/polarity: %+v", real)
	}
	if real.MinVal == nil || *real.MinVal != 0.0 || real.MaxVal == nil || *real.MaxVal != 99999999.99 {
		t.Fatalf("unexpected real validation bounds: %+v", real)
	}

	legacy := vts[1]
	if legacy.Name != "legacy.temp" || legacy.Unit != "°C" || legacy.Dimension != "TEMPERATURE" || legacy.Polarity != "TARGET_BAND" {
		t.Fatalf("unexpected legacy value type: %+v", legacy)
	}
}

func TestRealBackendAPIErrorNestedCodeAndArrayDetails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{
			"code": 403,
			"message": "Top-level message",
			"error": {
				"code": "POLICY_DENIED",
				"message": "Access denied by workspace policy",
				"details": [
					{"field": "status", "code": "forbidden", "message": "Cannot mutate status"}
				]
			},
			"traceId": "tr_policy_403"
		}`))
	}))
	defer srv.Close()

	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat", DisableRetry: true})
	_, err := client.ListValueTypes(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsForbidden(err) {
		t.Fatalf("expected IsForbidden, got %v", err)
	}
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *Error, got %T", err)
	}
	if apiErr.StatusCode != 403 || apiErr.Code != "POLICY_DENIED" || apiErr.Message != "Access denied by workspace policy" || apiErr.TraceID != "tr_policy_403" {
		t.Fatalf("unexpected parsed APIError: %+v", apiErr)
	}
	list := apiErr.DetailsList()
	if len(list) != 1 {
		t.Fatalf("expected 1 detail item in array, got %+v", apiErr.Details)
	}
	item, ok := list[0].(map[string]any)
	if !ok || item["field"] != "status" || item["code"] != "forbidden" {
		t.Fatalf("unexpected detail item: %+v", list[0])
	}
}

func TestRealBackendRawFunctionOutputAndWaitForRun(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/functions/calc_risk/execute":
			// Real backend returns raw JSON directly inside data without {runId, status, output}
			_, _ = w.Write([]byte(`{"code":200,"data":{"riskScore":0.87,"level":"HIGH"}}`))
		case "/api/v1/ontology/objects/tck_equipment/instances/EQ-001/functions/calc_risk:execute":
			_, _ = w.Write([]byte(`{"code":200,"data":{"riskScore":0.93,"level":"CRITICAL"}}`))
		case "/api/v1/functions/calc_risk:execute-async":
			_, _ = w.Write([]byte(`{"code":200,"data":{"id":"fn_run_real_7","status":"RUNNING","resultJson":null}}`))
		case "/api/v1/ontology/functions/runs/fn_run_real_7":
			if polls.Add(1) < 2 {
				_, _ = w.Write([]byte(`{"code":200,"data":{"id":"fn_run_real_7","status":"RUNNING","resultJson":null}}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"id":"fn_run_real_7","status":"SUCCEEDED","resultJson":{"riskScore":0.65,"level":"MEDIUM"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat"})

	// 1. Untyped raw sync execute sets Status=SUCCEEDED and puts payload into Output
	res, err := client.Functions().Execute(ctx, "calc_risk", map[string]any{"equipId": "EQ-001"})
	if err != nil {
		t.Fatalf("Execute raw: %v", err)
	}
	if res.Status != "SUCCEEDED" || !res.IsSucceeded() || res.Output["level"] != "HIGH" {
		t.Fatalf("unexpected raw Execute result: %+v", res)
	}

	// 2. Typed raw sync execute on object sets Status=SUCCEEDED and decodes Output
	type riskOut struct {
		RiskScore json.Number `json:"riskScore"`
		Level     string      `json:"level"`
	}
	typedRes, err := ExecuteFunctionOnObject[riskOut](ctx, client, "tck_equipment", "EQ-001", "calc_risk", nil)
	if err != nil {
		t.Fatalf("ExecuteFunctionOnObject raw: %v", err)
	}
	if typedRes.Status != "SUCCEEDED" || typedRes.Output.Level != "CRITICAL" || typedRes.Output.RiskScore.String() != "0.93" {
		t.Fatalf("unexpected typed raw result: %+v", typedRes)
	}

	// 3. Async submit + WaitForFunctionRun reads "id" and polls until SUCCEEDED
	asyncRes, err := client.Functions().ExecuteAsync(ctx, "calc_risk", map[string]any{"equipId": "EQ-001"})
	if err != nil {
		t.Fatalf("ExecuteAsync: %v", err)
	}
	if asyncRes.RunID != "fn_run_real_7" || asyncRes.Status != "RUNNING" || asyncRes.IsSucceeded() {
		t.Fatalf("unexpected async start result: %+v", asyncRes)
	}

	done, err := client.Functions().WaitForFunctionRun(ctx, asyncRes.RunID, 5*time.Millisecond)
	if err != nil {
		t.Fatalf("WaitForFunctionRun: %v", err)
	}
	if !done.IsSucceeded() || done.RunID != "fn_run_real_7" || done.Output["level"] != "MEDIUM" || polls.Load() != 2 {
		t.Fatalf("unexpected WaitForFunctionRun result: %+v polls=%d", done, polls.Load())
	}
}

func TestRealBackendVerifySchemaPrimaryAnd404Fallback(t *testing.T) {
	if gotTCK := ComputeSchemaFingerprint(loadTCKFixtures(t).schema); gotTCK != "65326b0211dc" {
		t.Fatalf("TCK schema fingerprint mismatch vs ir.ts: got %q, want %q", gotTCK, "65326b0211dc")
	}
	objectTypesJSON := `[
		{
			"name": "tck_equipment",
			"primaryKeyProperty": "equip_id",
			"properties": [{"propertyApiName": "equip_id", "dataType": "STRING"}],
			"actions": [{"apiName": "dispatch_maintenance", "bindingType": "SINGLE_INSTANCE"}]
		}
	]`
	functionsJSON := `[
		{"apiName": "calc_risk", "scopeType": "OBJECT", "targetObjectName": "tck_equipment", "status": "PUBLISHED"},
		{"apiName": "disabled_fn", "scopeType": "GLOBAL", "status": "DISABLED"}
	]`

	var canonicalSchema map[string]any
	_ = decodeJSONWithNumber([]byte(`{"workspaceId":"ws_real","objectTypes":`+objectTypesJSON+`,"functions":[{"apiName":"calc_risk","scopeType":"OBJECT","targetObjectName":"tck_equipment"}]}`), &canonicalSchema)
	expectedFP := ComputeSchemaFingerprint(canonicalSchema)

	// 1. Primary path: GET /api/v1/ontology/sdk/schema
	var primaryPaths []string
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryPaths = append(primaryPaths, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": canonicalSchema})
	}))
	defer primarySrv.Close()

	primaryClient, _ := NewClient(Config{BaseURL: primarySrv.URL, Token: "pat"})
	res1, err := primaryClient.VerifySchema(context.Background(), expectedFP)
	if err != nil {
		t.Fatalf("VerifySchema primary: %v", err)
	}
	if !res1.Compatible || res1.LiveFingerprint != expectedFP || len(primaryPaths) != 1 || primaryPaths[0] != "/api/v1/ontology/sdk/schema" {
		t.Fatalf("unexpected primary VerifySchema: res=%+v paths=%+v", res1, primaryPaths)
	}

	// 2. Fallback path: 404 on /sdk/schema -> /object-types/schemas?includeComputed=true&includeActions=true + /functions
	var fallbackPaths []string
	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackPaths = append(fallbackPaths, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/ontology/sdk/schema":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":404,"error":{"code":"NOT_FOUND","message":"not found"}}`))
		case "/api/v1/ontology/object-types/schemas":
			_, _ = w.Write([]byte(`{"code":200,"data":` + objectTypesJSON + `}`))
		case "/api/v1/ontology/functions":
			_, _ = w.Write([]byte(`{"code":200,"data":{"records":` + functionsJSON + `}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fallbackSrv.Close()

	fallbackClient, _ := NewClient(Config{BaseURL: fallbackSrv.URL, Token: "pat"})
	res2, err := fallbackClient.VerifySchema(context.Background(), expectedFP)
	if err != nil {
		t.Fatalf("VerifySchema fallback: %v", err)
	}
	if !res2.Compatible || res2.LiveFingerprint != expectedFP || res2.ObjectCount != 1 || res2.FunctionCount != 1 {
		t.Fatalf("unexpected fallback VerifySchema: %+v", res2)
	}
	if len(fallbackPaths) != 3 ||
		fallbackPaths[0] != "/api/v1/ontology/sdk/schema" ||
		fallbackPaths[1] != "/api/v1/ontology/object-types/schemas?includeComputed=true&includeActions=true" ||
		!strings.HasPrefix(fallbackPaths[2], "/api/v1/ontology/functions") {
		t.Fatalf("unexpected fallback call sequence: %+v", fallbackPaths)
	}
}

func TestRealBackendDecisionAndWorkflowContracts(t *testing.T) {
	var (
		lastDecisionReq map[string]any
		lastWfStartReq  map[string]any
		lastWfCompReq   map[string]any
		lastTokenCT     string
		lastTokenTenant string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var bodyMap map[string]any
		if len(raw) > 0 && raw[0] == '{' {
			_ = decodeJSONWithNumber(raw, &bodyMap)
		}
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/v1/iam/oauth/token":
			lastTokenCT = r.Header.Get("Content-Type")
			lastTokenTenant = r.Header.Get("X-Tenant-Id")
			_, _ = w.Write([]byte(`{"access_token":"real-sp-jwt","token_type":"Bearer","expires_in":3600}`))
		case "/api/v1/ontology/decision-models/equip_overheat_guard:evaluate":
			lastDecisionReq = bodyMap
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"modelApiName": "equip_overheat_guard",
					"modelVersion": 1,
					"mode": "FIRST_MATCH",
					"status": "GATE_SHORT_CIRCUIT",
					"gateTriggered": {"id": "gate_overheat", "label": "Overheat Guard", "output": {"action": "STOP"}},
					"hits": []
				}
			}`))
		case "/api/v1/ontology/decision-models/equip_health_score:evaluate":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"modelApiName": "equip_health_score",
					"mode": "SCORECARD",
					"status": "DECIDED",
					"primary": {"ruleId": "r1", "label": "Healthy"},
					"hits": [{"ruleId": "r1", "score": 91.5}],
					"totalScore": 91.5,
					"grade": "A"
				}
			}`))
		case "/api/v1/workflows/instances":
			lastWfStartReq = bodyMap
			_, _ = w.Write([]byte(`{"code":200,"data":"wf_inst_123"}`))
		case "/api/v1/workflows/tasks":
			_, _ = w.Write([]byte(`{"code":200,"data":{"records":[{"id":"task_real_7","title":"Approve Overhaul","status":"TODO"}],"total":1}}`))
		case "/api/v1/workflows/tasks/task_real_7/complete":
			lastWfCompReq = bodyMap
			_, _ = w.Write([]byte(`{"code":200,"data":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	env := map[string]string{
		"LOAMBASE_BASE_URL":      srv.URL,
		"LOAMBASE_CLIENT_ID":     "sp_1",
		"LOAMBASE_CLIENT_SECRET": "sec_1",
		"LOAMBASE_TENANT_ID":     "tenant_real",
		"LOAMBASE_WORKSPACE_ID":  "ws_real",
	}
	client, err := NewClientFromLookup(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("NewClientFromLookup: %v", err)
	}

	// 1. DecisionClient.Evaluate maps input -> evidenceOverrides and enriches verdict="BLOCK"
	dmnMap, err := client.Decision().Evaluate(ctx, "equip_overheat_guard", map[string]any{
		"input": map[string]any{"spindleTempC": 85.0},
	})
	if err != nil {
		t.Fatalf("Decision.Evaluate: %v", err)
	}
	if lastTokenCT != "application/x-www-form-urlencoded" || lastTokenTenant != "tenant_real" {
		t.Fatalf("SP token headers wrong: ct=%q tenant=%q", lastTokenCT, lastTokenTenant)
	}
	overrides, _ := lastDecisionReq["evidenceOverrides"].(map[string]any)
	if overrides == nil || overrides["spindleTempC"] == nil {
		t.Fatalf("expected input copied to evidenceOverrides, got %+v", lastDecisionReq)
	}
	if dmnMap["status"] != "GATE_SHORT_CIRCUIT" || dmnMap["verdict"] != "BLOCK" {
		t.Fatalf("unexpected Decision.Evaluate result: %+v", dmnMap)
	}

	// 2. Typed EvaluateVerdict on SCORECARD DECIDED -> PASS
	verdict, err := client.Decision().EvaluateVerdict(ctx, "equip_health_score", DecisionEvaluateRequest{
		ObjectID: "EQ-001",
	})
	if err != nil {
		t.Fatalf("Decision.EvaluateVerdict: %v", err)
	}
	if verdict.IsGateTriggered() || verdict.Status != "DECIDED" || verdict.Verdict != "PASS" || verdict.Grade != "A" || verdict.TotalScore == nil || *verdict.TotalScore != 91.5 {
		t.Fatalf("unexpected DecisionVerdict: %+v", verdict)
	}

	// 3. Workflow Start sends definitionId + context, handles raw string response
	wfStart, err := client.Workflow().StartWorkflow(ctx, WorkflowStartRequest{
		WorkflowName: "equipment_overhaul_approval",
		Input:        map[string]any{"equipId": "EQ-001"},
	})
	if err != nil {
		t.Fatalf("StartWorkflow: %v", err)
	}
	if lastWfStartReq["definitionId"] != "equipment_overhaul_approval" {
		t.Fatalf("expected definitionId in StartWorkflow body, got %+v", lastWfStartReq)
	}
	wfCtx, _ := lastWfStartReq["context"].(map[string]any)
	if wfCtx == nil || wfCtx["equipId"] != "EQ-001" {
		t.Fatalf("expected context in StartWorkflow body, got %+v", lastWfStartReq)
	}
	if wfStart["instanceId"] != "wf_inst_123" {
		t.Fatalf("expected instanceId=wf_inst_123, got %+v", wfStart)
	}

	// 4. Workflow ListTasks populates both id and taskId + WorkflowTask unmarshaling accepts id or taskId
	tasks, err := client.Workflow().ListTasks(ctx, map[string]any{"status": "TODO"})
	if err != nil || len(tasks) != 1 || tasks[0]["id"] != "task_real_7" || tasks[0]["taskId"] != "task_real_7" {
		t.Fatalf("unexpected ListTasks result: %+v err=%v", tasks, err)
	}
	var wt1, wt2 WorkflowTask
	if err := json.Unmarshal([]byte(`{"id":"t_from_id","title":"A"}`), &wt1); err != nil || wt1.EffectiveID() != "t_from_id" || wt1.TaskID != "t_from_id" {
		t.Fatalf("WorkflowTask id unmarshal failed: %+v err=%v", wt1, err)
	}
	if err := json.Unmarshal([]byte(`{"taskId":"t_from_taskId","title":"B"}`), &wt2); err != nil || wt2.EffectiveID() != "t_from_taskId" || wt2.ID != "t_from_taskId" {
		t.Fatalf("WorkflowTask taskId unmarshal failed: %+v err=%v", wt2, err)
	}

	// 5. Workflow CompleteTask wraps flat output in variables and handles raw bool response
	comp, err := client.Workflow().CompleteWorkflowTask(ctx, "task_real_7", map[string]any{"approved": true})
	if err != nil {
		t.Fatalf("CompleteWorkflowTask: %v", err)
	}
	vars, _ := lastWfCompReq["variables"].(map[string]any)
	if vars == nil || vars["approved"] != true {
		t.Fatalf("expected variables wrapper in CompleteTask body, got %+v", lastWfCompReq)
	}
	if comp["completed"] != true || comp["taskId"] != "task_real_7" {
		t.Fatalf("unexpected CompleteWorkflowTask result: %+v", comp)
	}
}

func TestRealBackendPlanAAndPlanBPaginationMetadataAndIterate(t *testing.T) {
	var (
		mode           string
		requestedPages []int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var bodyMap map[string]any
		if len(raw) > 0 {
			_ = decodeJSONWithNumber(raw, &bodyMap)
		}
		w.Header().Set("Content-Type", "application/json")

		switch mode {
		case "exact":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"records": [{"equip_id": "EQ-1"}, {"equip_id": "EQ-2"}],
					"page": {"total": 5, "current": 1, "size": 2, "nextCursor": null, "hasMore": true, "hasExactTotal": true}
				}
			}`))
		case "pk_hit":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"records": [{"equip_id": "EQ-1"}],
					"page": {"total": 1, "current": 1, "size": 1, "nextCursor": null, "hasMore": false, "hasExactTotal": true}
				}
			}`))
		case "pk_miss":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"records": [],
					"page": {"total": 0, "current": 1, "size": 1, "nextCursor": null, "hasMore": false, "hasExactTotal": true}
				}
			}`))
		case "cursor_unknown":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"records": [{"equip_id": "EQ-1"}, {"equip_id": "EQ-2"}],
					"page": {"total": null, "current": 1, "size": 2, "nextCursor": "cur_2", "hasMore": true, "hasExactTotal": false}
				}
			}`))
		case "legacy_neg1":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"records": [{"equip_id": "EQ-1"}],
					"page": {"total": -1, "current": 1, "size": 1}
				}
			}`))
		default:
			cur := 1
			if p, ok := bodyMap["page"].(map[string]any); ok {
				if n, ok := p["current"].(json.Number); ok {
					if v, err := n.Int64(); err == nil {
						cur = int(v)
					}
				}
			}
			requestedPages = append(requestedPages, cur)
			if cur == 1 {
				_, _ = w.Write([]byte(`{
					"code": 200,
					"data": {
						"records": [{"equip_id": "EQ-1"}, {"equip_id": "EQ-2"}],
						"page": {"total": null, "current": 1, "size": 2, "nextCursor": "cur_2", "hasMore": true, "hasExactTotal": false}
					}
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"records": [{"equip_id": "EQ-3"}, {"equip_id": "EQ-4"}],
					"page": {"total": null, "current": 2, "size": 2, "nextCursor": null, "hasMore": false, "hasExactTotal": false}
				}
			}`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	client, err := NewClient(Config{BaseURL: srv.URL, Token: "pat"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	set := NewObjectSet[map[string]any](client, "tck_equipment")

	// 1. Exact total
	mode = "exact"
	exactPage, err := set.Limit(2).FetchPage(ctx)
	if err != nil {
		t.Fatalf("FetchPage exact: %v", err)
	}
	if exactPage.Total != 5 || exactPage.ExactTotal == nil || *exactPage.ExactTotal != 5 || !exactPage.HasExactTotal || exactPage.HasMore == nil || !*exactPage.HasMore || exactPage.NextCursor != "" {
		t.Fatalf("unexpected exactPage: %+v", exactPage)
	}

	// 2. PK hit (1) & PK miss (0)
	mode = "pk_hit"
	pkHit, err := set.PrimaryKey("EQ-1").Limit(1).FetchPage(ctx)
	if err != nil {
		t.Fatalf("FetchPage pk_hit: %v", err)
	}
	if pkHit.Total != 1 || pkHit.ExactTotal == nil || *pkHit.ExactTotal != 1 || !pkHit.HasExactTotal || pkHit.HasMore == nil || *pkHit.HasMore {
		t.Fatalf("unexpected pkHit: %+v", pkHit)
	}

	mode = "pk_miss"
	pkMiss, err := set.PrimaryKey("EQ-404").Limit(1).FetchPage(ctx)
	if err != nil {
		t.Fatalf("FetchPage pk_miss: %v", err)
	}
	if pkMiss.Total != 0 || pkMiss.ExactTotal == nil || *pkMiss.ExactTotal != 0 || !pkMiss.HasExactTotal || pkMiss.HasMore == nil || *pkMiss.HasMore {
		t.Fatalf("unexpected pkMiss: %+v", pkMiss)
	}

	// 3. Unknown total with cursor metadata (Total falls back to len(records), never -1)
	mode = "cursor_unknown"
	curPage, err := set.Limit(2).FetchPage(ctx)
	if err != nil {
		t.Fatalf("FetchPage cursor_unknown: %v", err)
	}
	if curPage.Total != 2 || curPage.ExactTotal != nil || curPage.HasExactTotal || curPage.HasMore == nil || !*curPage.HasMore || curPage.NextCursor != "cur_2" {
		t.Fatalf("unexpected curPage: %+v", curPage)
	}

	// 4. Legacy -1 sentinel never exposed as Total == -1
	mode = "legacy_neg1"
	negPage, err := set.Limit(1).FetchPage(ctx)
	if err != nil {
		t.Fatalf("FetchPage legacy_neg1: %v", err)
	}
	if negPage.Total != 1 || negPage.ExactTotal != nil || negPage.HasExactTotal {
		t.Fatalf("unexpected negPage: %+v", negPage)
	}

	// 5. Iterate does NOT stop early when HasExactTotal=false and stops on HasMore=false
	mode = "iterate_unknown"
	it := set.Iterate(ctx, 2)
	var ids []string
	for it.Next() {
		ids = append(ids, it.Item()["equip_id"].(string))
	}
	if err := it.Err(); err != nil {
		t.Fatalf("Iterate err: %v", err)
	}
	if len(ids) != 4 || ids[0] != "EQ-1" || ids[3] != "EQ-4" {
		t.Fatalf("unexpected streamed ids: %+v", ids)
	}
	if len(requestedPages) != 2 || requestedPages[0] != 1 || requestedPages[1] != 2 {
		t.Fatalf("unexpected requestedPages: %+v", requestedPages)
	}
}
