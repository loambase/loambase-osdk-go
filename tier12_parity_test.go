package osdk

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testEquipment struct {
	EquipID     string      `json:"equip_id"`
	EquipName   string      `json:"equip_name,omitempty"`
	Status      string      `json:"status,omitempty"`
	LineNo      int32       `json:"line_no,omitempty"`
	UnitCostCny json.Number `json:"unit_cost_cny,omitempty"`
}

func (e testEquipment) PrimaryKeyValue() string { return e.EquipID }

type testEquipmentPatch struct {
	updates map[string]any
}

func (p *testEquipmentPatch) SetStatus(v string) *testEquipmentPatch {
	if p.updates == nil {
		p.updates = make(map[string]any)
	}
	p.updates["status"] = v
	return p
}

func (p *testEquipmentPatch) SetUnitCostCny(v json.Number) *testEquipmentPatch {
	if p.updates == nil {
		p.updates = make(map[string]any)
	}
	p.updates["unit_cost_cny"] = v
	return p
}

func (p *testEquipmentPatch) ToUpdateMap() map[string]any {
	if p == nil || len(p.updates) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(p.updates))
	for k, v := range p.updates {
		out[k] = v
	}
	return out
}

func TestDirectObjectCRUDAndSnapshots(t *testing.T) {
	ctx := context.Background()

	var (
		mu       sync.Mutex
		requests []recordedRequest
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBytes, _ := io.ReadAll(r.Body)
		var bodyMap map[string]any
		if len(bytes.TrimSpace(rawBytes)) > 0 {
			_ = decodeJSONWithNumber(rawBytes, &bodyMap)
		}
		mu.Lock()
		requests = append(requests, recordedRequest{
			Method:  r.Method,
			Path:    r.URL.Path,
			Headers: r.Header.Clone(),
			Body:    bodyMap,
			RawBody: string(rawBytes),
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Trace-Id", "tr_hdr_crud")

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/objects/tck_equipment":
			// Flat snapshot + ruleDecision
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"affectedRows": 1,
					"snapshot": {
						"equip_id": "EQ-900",
						"equip_name": "CNC-900",
						"status": "RUNNING",
						"unit_cost_cny": 1234567890.123456
					},
					"ruleDecision": {"verdict": "WARN", "rule": "high_cost_warn"}
				}
			}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/ontology/objects/tck_equipment/EQ-900":
			// Nested { objectName: {...} } snapshot
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"affectedRows": 1,
					"snapshot": {
						"tck_equipment": {
							"equip_id": "EQ-900",
							"status": "IDLE",
							"unit_cost_cny": 9999999999.9999
						}
					},
					"traceId": "tr_upd_body"
				}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/objects/tck_equipment/upsert":
			// Nested { "default": {...} } snapshot
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"affectedRows": 1,
					"snapshot": {
						"default": {
							"equip_id": "EQ-901",
							"equip_name": "Press-901",
							"status": "RUNNING"
						}
					}
				}
			}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/ontology/objects/tck_equipment/EQ-900":
			_, _ = w.Write([]byte(`{"code":200,"data":{"affectedRows":1,"snapshot":{}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(Config{BaseURL: srv.URL, Token: "pat-ok"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	set := NewObjectSet[testEquipment](client, "tck_equipment")

	// 1. Create with struct payload + idempotency key + flat snapshot precision
	createRes, err := set.Create(ctx, testEquipment{
		EquipID:     "EQ-900",
		EquipName:   "CNC-900",
		Status:      "RUNNING",
		UnitCostCny: json.Number("1234567890.123456"),
	}, WithMutationIdempotencyKey("idem-create-1"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if createRes.AffectedRows != 1 || !createRes.HasSnapshot || createRes.Snapshot.EquipID != "EQ-900" {
		t.Fatalf("unexpected Create result: %+v", createRes)
	}
	if createRes.Snapshot.UnitCostCny.String() != "1234567890.123456" {
		t.Fatalf("Create decimal precision lost: %q", createRes.Snapshot.UnitCostCny.String())
	}
	if createRes.RuleDecision["verdict"] != "WARN" || createRes.TraceID != "tr_hdr_crud" {
		t.Fatalf("Create ruleDecision/traceId mismatch: %+v", createRes)
	}

	// 2. Update with MutationPatch (only set fields emitted, zero values omitted!) + nested {objectName: ...} snapshot
	patch := (&testEquipmentPatch{}).SetStatus("IDLE").SetUnitCostCny(json.Number("9999999999.9999"))
	updRes, err := set.Update(ctx, "EQ-900", patch, WithMutationIdempotencyKey("idem-upd-1"))
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !updRes.HasSnapshot || updRes.Snapshot.Status != "IDLE" || updRes.Snapshot.UnitCostCny.String() != "9999999999.9999" {
		t.Fatalf("unexpected Update result: %+v", updRes)
	}
	if updRes.TraceID != "tr_upd_body" || updRes.RawSnapshot["status"] != "IDLE" {
		t.Fatalf("unexpected Update raw/trace: %+v", updRes)
	}

	// Verify Update request body only contains patched fields (no zero-value equip_name/line_no!)
	mu.Lock()
	createReq := requests[0]
	updReq := requests[1]
	mu.Unlock()
	if createReq.Headers.Get("Idempotency-Key") != "idem-create-1" {
		t.Fatalf("expected Idempotency-Key header on Create, got %q", createReq.Headers.Get("Idempotency-Key"))
	}
	updMap := updReq.Body["updatesByPropertyApiName"].(map[string]any)
	if len(updMap) != 2 || updMap["status"] != "IDLE" {
		t.Fatalf("expected only 2 patched fields in Update body, got %+v", updMap)
	}
	if _, hasZero := updMap["line_no"]; hasZero {
		t.Fatalf("zero-value field line_no must not be sent on Update: %+v", updMap)
	}

	// Typed nil patch should not panic
	var nilPatch *testEquipmentPatch
	if _, err := set.Update(ctx, "EQ-900", nilPatch); err != nil {
		t.Fatalf("Update with nil patch failed: %v", err)
	}

	// 3. Upsert with primaryKeyProvider fallback + nested { "default": ... } snapshot
	upsRes, err := set.Upsert(ctx, "", testEquipment{EquipID: "EQ-901", EquipName: "Press-901"})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if !upsRes.HasSnapshot || upsRes.Snapshot.EquipID != "EQ-901" || upsRes.Snapshot.EquipName != "Press-901" {
		t.Fatalf("unexpected Upsert result: %+v", upsRes)
	}
	mu.Lock()
	upsReq := requests[3]
	mu.Unlock()
	if upsReq.Body["primaryKeyValue"] != "EQ-901" {
		t.Fatalf("expected Upsert primaryKeyValue EQ-901 from provider, got %+v", upsReq.Body)
	}

	// 4. Delete (soft and hard)
	delSoft, err := set.Delete(ctx, "EQ-900")
	if err != nil {
		t.Fatalf("Delete soft: %v", err)
	}
	if delSoft.AffectedRows != 1 || delSoft.HasSnapshot {
		t.Fatalf("unexpected Delete soft result: %+v", delSoft)
	}
	delHard, err := set.Delete(ctx, "EQ-900", WithHardDelete(true), WithMutationIdempotencyKey("idem-del-1"))
	if err != nil {
		t.Fatalf("Delete hard: %v", err)
	}
	if delHard.AffectedRows != 1 {
		t.Fatalf("unexpected Delete hard result: %+v", delHard)
	}
	mu.Lock()
	softReq := requests[4]
	hardReq := requests[5]
	mu.Unlock()
	if _, exists := softReq.Body["hardDelete"]; exists {
		t.Fatalf("soft delete should omit hardDelete, got %+v", softReq.Body)
	}
	if hardReq.Body["hardDelete"] != true || hardReq.Headers.Get("Idempotency-Key") != "idem-del-1" {
		t.Fatalf("hard delete options not applied: body=%+v hdr=%q", hardReq.Body, hardReq.Headers.Get("Idempotency-Key"))
	}

	// Guard checks
	if _, err := set.Update(ctx, "", patch); err == nil {
		t.Fatal("expected error for empty primaryKey on Update")
	}
	if _, err := set.Delete(ctx, ""); err == nil {
		t.Fatal("expected error for empty primaryKey on Delete")
	}
}

func TestBatchWriteAtomicAndPartialSuccess(t *testing.T) {
	ctx := context.Background()
	var lastReq recordedRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBytes, _ := io.ReadAll(r.Body)
		var bodyMap map[string]any
		_ = decodeJSONWithNumber(rawBytes, &bodyMap)
		lastReq = recordedRequest{
			Method:  r.Method,
			Path:    r.URL.Path,
			Headers: r.Header.Clone(),
			Body:    bodyMap,
			RawBody: string(rawBytes),
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Trace-Id", "tr_batch_1")

		if r.URL.Path != "/api/v1/ontology/objects/tck_equipment:batch-write" {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		mode, _ := bodyMap["mode"].(string)
		switch mode {
		case "CREATE":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"mode": "CREATE",
					"atomic": true,
					"totalCount": 2,
					"succeededCount": 2,
					"failedCount": 0,
					"results": [
						{"index": 0, "primaryKey": "EQ-1", "ok": true, "affectedRows": 1, "snapshot": {"equip_id": "EQ-1", "unit_cost_cny": 100.50}},
						{"index": 1, "primaryKey": "EQ-2", "ok": true, "affectedRows": 1, "snapshot": {"tck_equipment": {"equip_id": "EQ-2", "unit_cost_cny": 200.75}}}
					]
				}
			}`))
		case "UPSERT":
			// Non-atomic partial success with integer errorCode
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"mode": "UPSERT",
					"atomic": false,
					"totalCount": 2,
					"succeededCount": 1,
					"failedCount": 1,
					"results": [
						{"index": 0, "primaryKey": "EQ-1", "ok": true, "affectedRows": 1, "snapshot": {"default": {"equip_id": "EQ-1", "status": "RUNNING"}}},
						{"index": 1, "primaryKey": "EQ-BAD", "ok": false, "affectedRows": 0, "errorCode": 409, "errorMessage": "Rule BLOCK: invalid torque"}
					]
				}
			}`))
		case "UPDATE":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"mode": "UPDATE",
					"atomic": true,
					"totalCount": 1,
					"succeededCount": 1,
					"failedCount": 0,
					"results": [
						{"index": 0, "primaryKey": "EQ-1", "ok": true, "affectedRows": 1, "snapshot": {"equip_id": "EQ-1", "status": "IDLE"}}
					]
				}
			}`))
		case "DELETE":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"mode": "DELETE",
					"atomic": true,
					"totalCount": 2,
					"succeededCount": 2,
					"failedCount": 0,
					"results": [
						{"index": 0, "primaryKey": "EQ-1", "ok": true, "affectedRows": 1},
						{"index": 1, "primaryKey": "EQ-2", "ok": true, "affectedRows": 1}
					]
				}
			}`))
		}
	}))
	defer srv.Close()

	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat-ok"})
	set := NewObjectSet[testEquipment](client, "tck_equipment")

	// 1. BatchWrite default atomic=true when Atomic is nil
	resDefault, err := set.BatchWrite(ctx, BatchWriteRequest{
		Mode: BatchWriteModeCreate,
		Items: []BatchWriteItem{
			{Properties: testEquipment{EquipID: "EQ-1", UnitCostCny: json.Number("100.50")}},
			{Properties: map[string]any{"equip_id": "EQ-2", "unit_cost_cny": json.Number("200.75")}},
		},
		IdempotencyKey: "batch-idem-1",
	})
	if err != nil {
		t.Fatalf("BatchWrite default atomic: %v", err)
	}
	if lastReq.Body["atomic"] != true || lastReq.Headers.Get("Idempotency-Key") != "batch-idem-1" {
		t.Fatalf("expected atomic=true and Idempotency-Key header, got body=%+v hdr=%q", lastReq.Body, lastReq.Headers.Get("Idempotency-Key"))
	}
	if !resDefault.AllSucceeded() || resDefault.SucceededCount != 2 || resDefault.Results[1].Snapshot.UnitCostCny.String() != "200.75" {
		t.Fatalf("unexpected BatchWrite CREATE result: %+v", resDefault)
	}

	// 2. BatchCreate convenience
	resCreate, err := set.BatchCreate(ctx, []any{
		testEquipment{EquipID: "EQ-1"},
		map[string]any{"equip_id": "EQ-2"},
	}, true)
	if err != nil || !resCreate.AllSucceeded() {
		t.Fatalf("BatchCreate failed: res=%+v err=%v", resCreate, err)
	}

	// 3. BatchUpsert partial-success (atomic=false)
	resUpsert, err := set.BatchUpsert(ctx, []BatchWriteItem{
		{PrimaryKeyValue: "EQ-1", Properties: testEquipment{EquipID: "EQ-1", Status: "RUNNING"}},
		{PrimaryKeyValue: "EQ-BAD", Properties: testEquipment{EquipID: "EQ-BAD"}},
	}, false, WithMutationIdempotencyKey("batch-ups-1"))
	if err != nil {
		t.Fatalf("BatchUpsert: %v", err)
	}
	if resUpsert.AllSucceeded() {
		t.Fatal("expected AllSucceeded() == false on partial failure")
	}
	if resUpsert.Atomic || resUpsert.TotalCount != 2 || resUpsert.SucceededCount != 1 || resUpsert.FailedCount != 1 {
		t.Fatalf("unexpected BatchUpsert summary: %+v", resUpsert)
	}
	if !resUpsert.Results[0].OK || !resUpsert.Results[0].HasSnapshot || resUpsert.Results[0].Snapshot.Status != "RUNNING" {
		t.Fatalf("unexpected item[0]: %+v", resUpsert.Results[0])
	}
	if resUpsert.Results[1].OK || resUpsert.Results[1].ErrorCode != "409" || !strings.Contains(resUpsert.Results[1].ErrorMessage, "BLOCK") {
		t.Fatalf("unexpected item[1]: %+v", resUpsert.Results[1])
	}

	// 4. BatchUpdate with MutationPatch
	patch := (&testEquipmentPatch{}).SetStatus("IDLE")
	resUpdate, err := set.BatchUpdate(ctx, []BatchWriteItem{
		{PrimaryKeyValue: "EQ-1", Properties: patch},
	}, true)
	if err != nil || !resUpdate.AllSucceeded() {
		t.Fatalf("BatchUpdate failed: res=%+v err=%v", resUpdate, err)
	}
	rawItems := lastReq.Body["items"].([]any)
	item0Props := rawItems[0].(map[string]any)["propertiesByPropertyApiName"].(map[string]any)
	if len(item0Props) != 1 || item0Props["status"] != "IDLE" {
		t.Fatalf("BatchUpdate should only emit patched field, got %+v", item0Props)
	}

	// 5. BatchDelete with WithHardDelete
	resDel, err := set.BatchDelete(ctx, []string{"EQ-1", "EQ-2"}, true, WithHardDelete(true))
	if err != nil || !resDel.AllSucceeded() || resDel.SucceededCount != 2 {
		t.Fatalf("BatchDelete failed: res=%+v err=%v", resDel, err)
	}
	if lastReq.Body["hardDelete"] != true {
		t.Fatalf("expected hardDelete=true on BatchDelete, got %+v", lastReq.Body)
	}
}

func TestLinkAndUnlink(t *testing.T) {
	ctx := context.Background()
	var seen []recordedRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBytes, _ := io.ReadAll(r.Body)
		var bodyMap map[string]any
		_ = decodeJSONWithNumber(rawBytes, &bodyMap)
		seen = append(seen, recordedRequest{Method: r.Method, Path: r.URL.Path, Body: bodyMap})

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"affectedRows":1,"snapshot":{"source":"EQ-001","target":"WO-1001"}}}`))
	}))
	defer srv.Close()

	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat-ok"})
	set := NewObjectSet[testEquipment](client, "tck_equipment")

	linkRes, err := set.Link(ctx, "EQ-001", "equipment_work_orders", "WO-1001")
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	if linkRes.AffectedRows != 1 || !linkRes.HasSnapshot || linkRes.Snapshot["target"] != "WO-1001" {
		t.Fatalf("unexpected Link result: %+v", linkRes)
	}

	unlinkRes, err := set.Unlink(ctx, "EQ-001", "equipment_work_orders", "WO-1001")
	if err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	if unlinkRes.AffectedRows != 1 {
		t.Fatalf("unexpected Unlink result: %+v", unlinkRes)
	}

	if len(seen) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(seen))
	}
	wantPath := "/api/v1/ontology/objects/tck_equipment/EQ-001/links/equipment_work_orders"
	if seen[0].Method != http.MethodPost || seen[0].Path != wantPath || seen[0].Body["targetPrimaryKey"] != "WO-1001" {
		t.Fatalf("unexpected Link request: %+v", seen[0])
	}
	if seen[1].Method != http.MethodDelete || seen[1].Path != wantPath || seen[1].Body["targetPrimaryKey"] != "WO-1001" {
		t.Fatalf("unexpected Unlink request: %+v", seen[1])
	}
}

func TestMetricEvaluateAndEvaluateProperty(t *testing.T) {
	ctx := context.Background()
	var (
		queryHits     atomic.Int32
		dashboardHits atomic.Int32
		lastQueryBody map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBytes, _ := io.ReadAll(r.Body)
		var bodyMap map[string]any
		_ = decodeJSONWithNumber(rawBytes, &bodyMap)
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/v1/ontology/query":
			queryHits.Add(1)
			lastQueryBody = bodyMap
			aggs, _ := bodyMap["aggregations"].([]any)
			firstAgg := aggs[0].(map[string]any)
			if metricName, _ := firstAgg["metricApiName"].(string); metricName == "auto_fallback_oee" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":"UNSUPPORTED_METRIC","message":"Metric auto_fallback_oee is a DERIVED expression metric"}`))
				return
			}
			if metricName, _ := firstAgg["metricApiName"].(string); metricName == "forbidden_metric" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"code":"FORBIDDEN","message":"no permission"}`))
				return
			}
			alias, _ := firstAgg["alias"].(string)
			_, _ = w.Write([]byte(`{"code":200,"data":{"records":[{"` + alias + `":91.5}],"page":{"total":1,"current":1,"size":20}}}`))
		case "/api/v1/view-runtime/dashboard/query":
			dashboardHits.Add(1)
			_, _ = w.Write([]byte(`{"code":200,"data":{"results":{"m":{"value":78.25,"rows":[{"value":78.25}]}}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat-ok"})

	// 1. Explicit MetricType=DERIVED dispatches directly without calling /query
	resDerived, err := client.Metrics().Evaluate(ctx, "tck_equipment", "avg_oee_pct", &MetricQueryOptions{
		MetricType: "DERIVED",
	})
	if err != nil {
		t.Fatalf("Evaluate DERIVED: %v", err)
	}
	if f, ok := resDerived.Float64(); !ok || f != 78.25 {
		t.Fatalf("unexpected DERIVED value: (%v, %v)", f, ok)
	}
	if queryHits.Load() != 0 || dashboardHits.Load() != 1 {
		t.Fatalf("DERIVED should hit dashboard directly: query=%d dashboard=%d", queryHits.Load(), dashboardHits.Load())
	}

	// 2. Explicit MetricType=COMPOSITE dispatches directly to dashboard
	resComp, err := client.Metrics().Evaluate(ctx, "tck_equipment", "composite_kpi", &MetricQueryOptions{
		MetricType: "composite",
	})
	if err != nil || dashboardHits.Load() != 2 || queryHits.Load() != 0 {
		t.Fatalf("COMPOSITE dispatch failed: res=%+v err=%v", resComp, err)
	}

	// 3. Automatic fallback from EvaluateBase -> EvaluateDerived when server error mentions derived/expression
	resFallback, err := client.Metrics().Evaluate(ctx, "tck_equipment", "auto_fallback_oee", nil)
	if err != nil {
		t.Fatalf("Evaluate auto fallback: %v", err)
	}
	if f, ok := resFallback.Float64(); !ok || f != 78.25 {
		t.Fatalf("unexpected fallback value: (%v, %v)", f, ok)
	}
	if queryHits.Load() != 1 || dashboardHits.Load() != 3 {
		t.Fatalf("expected fallback flow: query=%d dashboard=%d", queryHits.Load(), dashboardHits.Load())
	}

	// 4. Non-derived error (403) does NOT fallback
	_, err = client.Metrics().Evaluate(ctx, "tck_equipment", "forbidden_metric", nil)
	if !IsForbidden(err) || dashboardHits.Load() != 3 {
		t.Fatalf("expected 403 without fallback, err=%v dashboardHits=%d", err, dashboardHits.Load())
	}

	// 5. EvaluateProperty ad-hoc P95 aggregation
	resProp, err := client.Metrics().EvaluateProperty(ctx, "tck_equipment", "oee_pct", "p95", &MetricQueryOptions{
		Filters: []FilterExpr{Eq("status", "RUNNING")},
	})
	if err != nil {
		t.Fatalf("EvaluateProperty: %v", err)
	}
	if f, ok := resProp.Float64(); !ok || f != 91.5 {
		t.Fatalf("unexpected EvaluateProperty value: (%v, %v)", f, ok)
	}
	agg := lastQueryBody["aggregations"].([]any)[0].(map[string]any)
	if agg["propertyApiName"] != "oee_pct" || agg["operator"] != "P95" || agg["alias"] != "p95_oee_pct" {
		t.Fatalf("unexpected EvaluateProperty aggregate spec: %+v", agg)
	}
}

func TestActionRunsAndStagePlanLifecycle(t *testing.T) {
	ctx := context.Background()
	var (
		gotListQuery   string
		gotRollbackQry string
		gotStageIdem   string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Trace-Id", "tr_act_plan")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/actions/runs/run_123":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"status": "COMPLETED",
					"stage_id": "stg_1",
					"result_json": {"workOrderId": "WO-99"},
					"trace_id": "tr_status_1"
				}
			}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/actions/runs":
			gotListQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"records": [{"actionRunId": "run_123", "status": "COMPLETED"}],
					"total": 1,
					"current": 2,
					"size": 10
				}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/actions/stage-plan":
			gotStageIdem = r.Header.Get("Idempotency-Key")
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"stageId": "plan:abc123",
					"planName": "Plan A",
					"status": "STAGED",
					"actionCount": 2,
					"runIds": ["run_a", "run_b"],
					"runs": [{"action_run_id": "run_a", "status": "STAGED"}],
					"combinedDiffPreview": [{"object": "tck_equipment", "field": "status"}],
					"impactPreview": {"oeeDelta": 2.5},
					"warnings": ["check shift schedule"]
				}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/actions/stage-plan/plan:abc123/commit":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {"stageId": "plan:abc123", "status": "COMMITTED", "actionCount": 2}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/actions/stage-plan/plan:abc123/rollback":
			gotRollbackQry = r.URL.RawQuery
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {"stageId": "plan:abc123", "status": "ROLLED_BACK", "actionCount": 2}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat-ok"})

	// 1. GetRunStatus
	statusRes, err := client.Actions().GetRunStatus(ctx, "run_123")
	if err != nil {
		t.Fatalf("GetRunStatus: %v", err)
	}
	if statusRes.ActionRunID != "run_123" || statusRes.Status != "COMPLETED" || statusRes.StageID != "stg_1" || statusRes.ResultJSON["workOrderId"] != "WO-99" {
		t.Fatalf("unexpected GetRunStatus: %+v", statusRes)
	}

	// 2. ListRuns
	listRes, err := client.Actions().ListRuns(ctx, ActionRunListFilter{
		ObjectName:      "tck_equipment",
		PrimaryKeyValue: "EQ-001",
		ActionName:      "dispatch_maintenance",
		StageID:         "plan:abc123",
		DecisionID:      "dec-1",
		Status:          "COMPLETED",
		Current:         2,
		Size:            10,
	})
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if listRes.Total != 1 || listRes.Current != 2 || listRes.Size != 10 || len(listRes.Records) != 1 {
		t.Fatalf("unexpected ListRuns: %+v", listRes)
	}
	for _, want := range []string{"objectName=tck_equipment", "primaryKeyValue=EQ-001", "actionName=dispatch_maintenance", "stageId=plan%3Aabc123", "decisionId=dec-1", "status=COMPLETED", "current=2", "size=10"} {
		if !strings.Contains(gotListQuery, want) {
			t.Fatalf("ListRuns query %q missing %q", gotListQuery, want)
		}
	}

	// 3. StagePlan (auto idempotency key) + CommitPlan + RollbackPlan
	planRes, err := client.Actions().StagePlan(ctx, ActionStagePlanRequest{
		PlanName: "Plan A",
		Purpose:  "rebalance line",
		Actions: []ActionStagePlanItem{
			{ObjectName: "tck_equipment", ActionName: "dispatch_maintenance", PrimaryKeyValue: "EQ-001", Input: map[string]any{"priority": "HIGH"}},
		},
	})
	if err != nil {
		t.Fatalf("StagePlan: %v", err)
	}
	if len(gotStageIdem) != 32 {
		t.Fatalf("expected auto-generated 32-char hex Idempotency-Key, got %q", gotStageIdem)
	}
	if planRes.StageID != "plan:abc123" || planRes.Status != "STAGED" || planRes.ActionCount != 2 || len(planRes.RunIDs) != 2 || len(planRes.CombinedDiffPreview) != 1 {
		t.Fatalf("unexpected StagePlan result: %+v", planRes)
	}

	commitRes, err := client.Actions().CommitPlan(ctx, "plan:abc123")
	if err != nil || commitRes.Status != "COMMITTED" {
		t.Fatalf("CommitPlan failed: res=%+v err=%v", commitRes, err)
	}

	rbRes, err := client.Actions().RollbackPlan(ctx, "plan:abc123", "operator cancelled")
	if err != nil || rbRes.Status != "ROLLED_BACK" {
		t.Fatalf("RollbackPlan failed: res=%+v err=%v", rbRes, err)
	}
	if gotRollbackQry != "reason=operator+cancelled" {
		t.Fatalf("unexpected RollbackPlan query: %q", gotRollbackQry)
	}
}

func TestEnterpriseQueryDecisionWorkflowMediaAndPermissions(t *testing.T) {
	ctx := context.Background()

	var (
		putCalled      atomic.Int32
		commitCalled   atomic.Int32
		putBody        []byte
		putAuthHeader  string
		putCustomHdr   string
		gotPrepareSHA  string
		permFetchCount atomic.Int32
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBytes, _ := io.ReadAll(r.Body)
		var bodyMap map[string]any
		if len(bytes.TrimSpace(rawBytes)) > 0 && bytes.TrimSpace(rawBytes)[0] == '{' {
			_ = decodeJSONWithNumber(rawBytes, &bodyMap)
		}

		// Presigned PUT upload target
		if r.Method == http.MethodPut && r.URL.Path == "/presigned/upload/med-1" {
			putCalled.Add(1)
			putBody = append([]byte(nil), rawBytes...)
			putAuthHeader = r.Header.Get("Authorization")
			putCustomHdr = r.Header.Get("X-Amz-Meta-Source")
			w.WriteHeader(http.StatusOK)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Trace-Id", "tr_ent_1")

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/value-types:convert-unit":
			_, _ = w.Write([]byte(`{"code":200,"data":{"fromValueType":"sys.duration_min","toValueType":"sys.duration_sec","dimension":"TIME_DURATION","sourceValue":2.5,"sourceSymbol":"min","convertedValue":150,"targetSymbol":"s"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/query:batch":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"executedAt": "2027-01-01T00:00:00Z",
					"results": {
						"eq": {"ok": true, "result": {"records": [{"equip_id": "EQ-1"}]}},
						"bad": {"ok": false, "errorCode": 403, "errorMessage": "denied"}
					}
				}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/query:facets":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"executedAt": "2027-01-01T00:00:00Z",
					"facets": {
						"status": {"propertyApiName": "status", "masked": false, "totalDistinct": 2, "buckets": [{"value": "RUNNING", "count": 5}, {"value": "IDLE", "count": 2}]},
						"owner_phone": {"propertyApiName": "owner_phone", "masked": true, "totalDistinct": 0, "buckets": []},
						"legacy_array": [{"value": "A", "count": 3, "label": "Class A"}]
					}
				}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/query/explain":
			_, _ = w.Write([]byte(`{"code":200,"data":{"engine":"DUCKDB","estimatedRows":42}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/decision-models/equip_overheat_guard:evaluate":
			_, _ = w.Write([]byte(`{"code":200,"data":{"verdict":"BLOCK","score":95}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/decision-models/equip_overheat_guard:evaluate-batch":
			_, _ = w.Write([]byte(`{"code":200,"data":{"verdicts":[{"pk":"EQ-1","verdict":"ALLOW"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/workflows/instances":
			if bodyMap["workflowName"] == "wf_string_id" {
				_, _ = w.Write([]byte(`{"code":200,"data":"inst-str-001"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"instanceId":"inst-obj-002","status":"RUNNING"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workflows/instances/inst-obj-002":
			_, _ = w.Write([]byte(`{"code":200,"data":{"instanceId":"inst-obj-002","status":"COMPLETED"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workflows/tasks":
			if r.URL.Query().Get("format") == "array" {
				_, _ = w.Write([]byte(`{"code":200,"data":[{"taskId":"t-arr-1","status":"OPEN"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"records":[{"taskId":"t-1","status":"PENDING"}],"total":1}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/workflows/tasks/t-1/complete":
			_, _ = w.Write([]byte(`{"code":200,"data":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ontology/objects/tck_equipment/instances/EQ-1/media":
			_, _ = w.Write([]byte(`{"code":200,"data":[{"assetId":"med-1","bindingId":"bind-1","fileName":"manual.pdf"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/media/med-1/stream-url":
			_, _ = w.Write([]byte(`{"code":200,"data":{"assetId":"med-1","url":"https://cdn.example/med-1","expiresInSeconds":300}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/media/upload:prepare":
			gotPrepareSHA, _ = bodyMap["contentSha256"].(string)
			if bodyMap["fileName"] == "dedup.png" {
				_, _ = w.Write([]byte(`{"code":200,"data":{"assetId":"med-dedup","bindingId":"bind-dedup","deduplicated":true,"modality":"IMAGE","ingestionStatus":"INDEXED"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"assetId":"med-1","deduplicated":false,"uploadUrl":"` + srv.URL + `/presigned/upload/med-1","requiredHeaders":{"Content-Length":"11","X-Amz-Meta-Source":"osdk-go"}}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/media/med-1:commit":
			commitCalled.Add(1)
			_, _ = w.Write([]byte(`{"code":200,"data":{"assetId":"med-1","bindingId":"bind-9","fileName":"photo.jpg","ingestionStatus":"INDEXED"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/ontology/objects/tck_equipment/instances/EQ-1/media/bind-9":
			_, _ = w.Write([]byte(`{"code":200,"data":null}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/access-control/my-permissions":
			n := permFetchCount.Add(1)
			if n == 1 {
				_, _ = w.Write([]byte(`{
					"code": 200,
					"data": {
						"workspaceId": "ws_1",
						"permissions": {
							"OBJECT": {"tck_equipment": ["READ", "WRITE"], "*": ["LIST"]},
							"ACTION": {"tck_equipment.dispatch_maintenance": ["*"]}
						},
						"globalRoles": ["MEMBER"]
					}
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"workspaceId": "ws_1",
					"permissions": {},
					"globalRoles": ["WS_ADMIN"]
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(Config{BaseURL: srv.URL, Token: "pat-ok"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// 1. ConvertUnit
	conv, err := client.ConvertUnit(ctx, "sys.duration_min", "sys.duration_sec", 2.5)
	if err != nil || conv.ConvertedValue != 150 || conv.SourceValue != 2.5 || conv.InputValue != 2.5 || conv.TargetSymbol != "s" {
		t.Fatalf("ConvertUnit mismatch: res=%+v err=%v", conv, err)
	}

	// 2. BatchQuery
	bq, err := client.BatchQuery(ctx, map[string]map[string]any{
		"eq":  {"objectName": "tck_equipment"},
		"bad": {"objectName": "restricted"},
	}, false)
	if err != nil {
		t.Fatalf("BatchQuery: %v", err)
	}
	if !bq.Results["eq"].OK || bq.Results["bad"].OK || bq.Results["bad"].ErrorCode != "403" {
		t.Fatalf("BatchQuery mismatch: %+v", bq)
	}

	// 3. Facets (both Java object shape and legacy array shape)
	facets, err := client.Facets(ctx, "tck_equipment", map[string]any{"fields": []string{"status", "owner_phone"}})
	if err != nil {
		t.Fatalf("Facets: %v", err)
	}
	if len(facets.Facets["status"].Buckets) != 2 || facets.Facets["status"].Buckets[0].Count != 5 {
		t.Fatalf("unexpected status facet: %+v", facets.Facets["status"])
	}
	if !facets.Facets["owner_phone"].Masked || len(facets.Facets["owner_phone"].Buckets) != 0 {
		t.Fatalf("expected CLS masked owner_phone facet: %+v", facets.Facets["owner_phone"])
	}
	if len(facets.Facets["legacy_array"].Buckets) != 1 || facets.Facets["legacy_array"].Buckets[0].Label != "Class A" {
		t.Fatalf("unexpected legacy_array facet: %+v", facets.Facets["legacy_array"])
	}

	// 4. Explain
	plan, err := client.Explain(ctx, map[string]any{"objectName": "tck_equipment"})
	if err != nil || plan["engine"] != "DUCKDB" {
		t.Fatalf("Explain mismatch: plan=%+v err=%v", plan, err)
	}

	// 5. Decision Evaluate & EvaluateBatch
	dec, err := client.Decision().Evaluate(ctx, "equip_overheat_guard", map[string]any{"primaryKeyValue": "EQ-1"})
	if err != nil || dec["verdict"] != "BLOCK" {
		t.Fatalf("Decision.Evaluate mismatch: dec=%+v err=%v", dec, err)
	}
	decBatch, err := client.Decision().EvaluateBatch(ctx, "equip_overheat_guard", map[string]any{"primaryKeyValues": []string{"EQ-1"}})
	if err != nil || len(decBatch["verdicts"].([]any)) != 1 {
		t.Fatalf("Decision.EvaluateBatch mismatch: decBatch=%+v err=%v", decBatch, err)
	}

	// 6. Workflow Start (string & object), GetInstance, ListTasks (page & array), CompleteTask
	wfStr, err := client.Workflow().Start(ctx, "wf_string_id", map[string]any{"equipId": "EQ-1"})
	if err != nil || wfStr["instanceId"] != "inst-str-001" {
		t.Fatalf("Workflow.Start string mismatch: %+v err=%v", wfStr, err)
	}
	wfObj, err := client.Workflow().Start(ctx, "wf_obj", nil)
	if err != nil || wfObj["instanceId"] != "inst-obj-002" {
		t.Fatalf("Workflow.Start object mismatch: %+v err=%v", wfObj, err)
	}
	inst, err := client.Workflow().GetInstance(ctx, "inst-obj-002")
	if err != nil || inst["status"] != "COMPLETED" {
		t.Fatalf("Workflow.GetInstance mismatch: %+v err=%v", inst, err)
	}
	tasksPage, err := client.Workflow().ListTasks(ctx, map[string]any{"status": "PENDING"})
	if err != nil || len(tasksPage) != 1 || tasksPage[0]["taskId"] != "t-1" {
		t.Fatalf("Workflow.ListTasks page mismatch: %+v err=%v", tasksPage, err)
	}
	tasksArr, err := client.Workflow().ListTasks(ctx, map[string]any{"format": "array"})
	if err != nil || len(tasksArr) != 1 || tasksArr[0]["taskId"] != "t-arr-1" {
		t.Fatalf("Workflow.ListTasks array mismatch: %+v err=%v", tasksArr, err)
	}
	comp, err := client.Workflow().CompleteTask(ctx, "t-1", map[string]any{"approved": true})
	if err != nil || comp["completed"] != true {
		t.Fatalf("Workflow.CompleteTask mismatch: %+v err=%v", comp, err)
	}

	// 7. Media List, GetStreamURL, Upload (full PUT+commit & deduplicated), Unbind
	mediaList, err := client.Media().List(ctx, "tck_equipment", "EQ-1", "manual_doc")
	if err != nil || len(mediaList) != 1 || mediaList[0].AssetID != "med-1" {
		t.Fatalf("Media.List mismatch: %+v err=%v", mediaList, err)
	}
	stream, err := client.Media().GetStreamURL(ctx, "med-1")
	if err != nil || stream.URL != "https://cdn.example/med-1" || stream.ExpiresInSeconds != 300 {
		t.Fatalf("Media.GetStreamURL mismatch: %+v err=%v", stream, err)
	}

	content := []byte("hello-media")
	wantSum := sha256.Sum256(content)
	wantSHA := hex.EncodeToString(wantSum[:])
	uploaded, err := client.Media().Upload(ctx, MediaUploadRequest{
		ObjectName:      "tck_equipment",
		ObjectPK:        "EQ-1",
		PropertyAPIName: "inspection_photos",
		FileName:        "photo.jpg",
		MimeType:        "image/jpeg",
		Content:         content,
	})
	if err != nil {
		t.Fatalf("Media.Upload: %v", err)
	}
	if gotPrepareSHA != wantSHA {
		t.Fatalf("SHA-256 mismatch: got %q, want %q", gotPrepareSHA, wantSHA)
	}
	if putCalled.Load() != 1 || commitCalled.Load() != 1 || !bytes.Equal(putBody, content) {
		t.Fatalf("expected 1 PUT + 1 commit with exact bytes: put=%d commit=%d body=%q", putCalled.Load(), commitCalled.Load(), string(putBody))
	}
	if putAuthHeader != "" || putCustomHdr != "osdk-go" {
		t.Fatalf("presigned PUT headers wrong: auth=%q custom=%q", putAuthHeader, putCustomHdr)
	}
	if uploaded.AssetID != "med-1" || uploaded.BindingID != "bind-9" || uploaded.IngestionStatus != "INDEXED" {
		t.Fatalf("unexpected uploaded MediaAsset: %+v", uploaded)
	}

	// Deduplicated upload skips PUT & commit
	dedupAsset, err := client.Media().Upload(ctx, MediaUploadRequest{
		ObjectName:      "tck_equipment",
		ObjectPK:        "EQ-1",
		PropertyAPIName: "inspection_photos",
		FileName:        "dedup.png",
		MimeType:        "image/png",
		Content:         content,
	})
	if err != nil {
		t.Fatalf("Media.Upload deduplicated: %v", err)
	}
	if !dedupAsset.Deduplicated || dedupAsset.AssetID != "med-dedup" || putCalled.Load() != 1 || commitCalled.Load() != 1 {
		t.Fatalf("deduplicated upload should skip PUT & commit: asset=%+v put=%d commit=%d", dedupAsset, putCalled.Load(), commitCalled.Load())
	}

	if err := client.Media().Unbind(ctx, "tck_equipment", "EQ-1", "bind-9"); err != nil {
		t.Fatalf("Media.Unbind: %v", err)
	}

	// 8. Permissions TTL cache, concurrency, Can(), Invalidate(), and force refresh
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	client.Permissions().now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	canRead, err := client.Permissions().Can(ctx, "OBJECT", "tck_equipment", "READ")
	if err != nil || !canRead {
		t.Fatalf("expected OBJECT/tck_equipment/READ allowed, got (%v, %v)", canRead, err)
	}
	canDelete, err := client.Permissions().Can(ctx, "OBJECT", "tck_equipment", "DELETE")
	if err != nil || canDelete {
		t.Fatalf("expected OBJECT/tck_equipment/DELETE denied, got (%v, %v)", canDelete, err)
	}
	canListAny, err := client.Permissions().Can(ctx, "object", "other_obj", "LIST")
	if err != nil || !canListAny {
		t.Fatalf("expected wildcard resource LIST allowed, got (%v, %v)", canListAny, err)
	}
	canExecWild, err := client.Permissions().Can(ctx, "ACTION", "tck_equipment.dispatch_maintenance", "EXECUTE")
	if err != nil || !canExecWild {
		t.Fatalf("expected wildcard permission EXECUTE allowed, got (%v, %v)", canExecWild, err)
	}
	if permFetchCount.Load() != 1 {
		t.Fatalf("expected 1 cached permission fetch, got %d", permFetchCount.Load())
	}

	// Concurrent reads hit cache safely
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := client.Permissions().GetMyPermissions(ctx, false); err != nil {
				t.Errorf("concurrent GetMyPermissions: %v", err)
			}
		}()
	}
	wg.Wait()
	if permFetchCount.Load() != 1 {
		t.Fatalf("concurrent cached reads should still be 1 fetch, got %d", permFetchCount.Load())
	}

	// Advance clock past 60s TTL -> refreshes and returns WS_ADMIN global role
	clockMu.Lock()
	now = now.Add(61 * time.Second)
	clockMu.Unlock()

	canAdminDelete, err := client.Permissions().Can(ctx, "OBJECT", "anything", "DELETE")
	if err != nil || !canAdminDelete || permFetchCount.Load() != 2 {
		t.Fatalf("expected TTL expiry refresh + WS_ADMIN grant, can=%v err=%v fetches=%d", canAdminDelete, err, permFetchCount.Load())
	}

	// Invalidate forces next fetch; force=true also forces refresh
	client.Permissions().Invalidate()
	if _, err := client.Permissions().GetMyPermissions(ctx, false); err != nil || permFetchCount.Load() != 3 {
		t.Fatalf("expected fetch after Invalidate, err=%v fetches=%d", err, permFetchCount.Load())
	}
	if _, err := client.Permissions().GetMyPermissions(ctx, true); err != nil || permFetchCount.Load() != 4 {
		t.Fatalf("expected fetch on force=true, err=%v fetches=%d", err, permFetchCount.Load())
	}
}
