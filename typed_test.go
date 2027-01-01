package osdk

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTypedTraverseAndSingleObjectJoin(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, err := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	type workOrder struct {
		WoID          string      `json:"wo_id"`
		EquipID       string      `json:"equip_id"`
		Severity      string      `json:"severity"`
		EstimatedCost json.Number `json:"estimated_cost"`
	}
	type equipment struct {
		EquipID string `json:"equip_id"`
	}

	// 1. Array link traversal against TCK mock server
	eqSet := NewObjectSet[equipment](client, "tck_equipment")
	page, err := Traverse[workOrder](ctx, eqSet, "equipment_work_orders", "EQ-001")
	if err != nil {
		t.Fatalf("Traverse[workOrder]: %v", err)
	}
	if len(page.Records) != 1 || page.Total != 1 || page.Size != 1 {
		t.Fatalf("expected 1 traversed work order, got %+v", page)
	}
	wo := page.Records[0]
	if wo.WoID != "WO-1001" || wo.EquipID != "EQ-001" || wo.Severity != "HIGH" {
		t.Fatalf("unexpected workOrder fields: %+v", wo)
	}
	if wo.EstimatedCost.String() != "4800.50" {
		t.Fatalf("decimal precision mismatch: got %q, want %q", wo.EstimatedCost.String(), "4800.50")
	}

	// Empty array link
	emptyPage, err := Traverse[workOrder](ctx, eqSet, "equipment_work_orders", "EQ-002")
	if err != nil {
		t.Fatalf("Traverse empty: %v", err)
	}
	if len(emptyPage.Records) != 0 || emptyPage.Total != 0 {
		t.Fatalf("expected 0 traversed records, got %+v", emptyPage)
	}

	// 2. Single-object MANY_TO_ONE join + high-precision JSON number preservation
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"code": 200,
			"data": {
				"records": [
					{
						"wo_id": "WO-1001",
						"parent_equipment": {
							"equip_id": "EQ-001",
							"exact_cost": 12345678901234567890.123456789,
							"cycle_count": 9007199254740993
						}
					}
				],
				"maskedProperties": {"owner_phone": "MASK"},
				"warnings": ["partial_join"]
			}
		}`))
	}))
	defer srv.Close()

	singleClient, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat-ok"})
	type parentEquip struct {
		EquipID    string      `json:"equip_id"`
		ExactCost  json.Number `json:"exact_cost"`
		CycleCount int64       `json:"cycle_count"`
	}
	singlePage, err := Traverse[parentEquip](ctx, NewObjectSet[workOrder](singleClient, "tck_work_order"), "parent_equipment", "WO-1001")
	if err != nil {
		t.Fatalf("Traverse single object: %v", err)
	}
	if len(singlePage.Records) != 1 {
		t.Fatalf("expected 1 single-object joined record, got %d", len(singlePage.Records))
	}
	if singlePage.Records[0].ExactCost.String() != "12345678901234567890.123456789" {
		t.Fatalf("json.Number precision lost: got %q", singlePage.Records[0].ExactCost.String())
	}
	if singlePage.Records[0].CycleCount != 9007199254740993 {
		t.Fatalf("int64 precision lost: got %d", singlePage.Records[0].CycleCount)
	}
	if singlePage.MaskedProperties["owner_phone"] != "MASK" || len(singlePage.Warnings) != 1 {
		t.Fatalf("metadata lost: masked=%+v warnings=%+v", singlePage.MaskedProperties, singlePage.Warnings)
	}

	// Nil ObjectSet guard
	if _, err := Traverse[workOrder, equipment](ctx, nil, "equipment_work_orders", "EQ-001"); err == nil {
		t.Fatal("expected error for nil ObjectSet")
	}
}

func TestTypedAggregate(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})

	type equipAggRow struct {
		Status          string      `json:"status"`
		TotalAssetValue json.Number `json:"total_asset_value"`
		EquipCount      int64       `json:"equip_count"`
	}

	eqSet := NewObjectSet[map[string]any](client, "tck_equipment")
	page, err := Aggregate[equipAggRow](ctx, eqSet, []string{"status"}, []AggregateSpec{
		{PropertyAPIName: "unit_cost_cny", Operator: "SUM", Alias: "total_asset_value"},
		{PropertyAPIName: "equip_id", Operator: "COUNT", Alias: "equip_count"},
	})
	if err != nil {
		t.Fatalf("Aggregate[equipAggRow]: %v", err)
	}
	if len(page.Records) != 2 || page.Total != 2 {
		t.Fatalf("expected 2 aggregate rows, got %+v", page)
	}
	if page.Records[0].Status != "RUNNING" || page.Records[0].TotalAssetValue.String() != "1250000.75" || page.Records[0].EquipCount != 1 {
		t.Fatalf("unexpected first aggregate row: %+v", page.Records[0])
	}
	if page.Records[1].Status != "FAULT" || page.Records[1].TotalAssetValue.String() != "860000.25" || page.Records[1].EquipCount != 1 {
		t.Fatalf("unexpected second aggregate row: %+v", page.Records[1])
	}

	// Nil ObjectSet guard
	if _, err := Aggregate[equipAggRow, map[string]any](ctx, nil, nil, nil); err == nil {
		t.Fatal("expected error for nil ObjectSet")
	}
}

func TestFormatMaskedField(t *testing.T) {
	type statusEnum string

	type typedEquip struct {
		OwnerPhone  string      `json:"owner_phone"`
		UnitCostCny json.Number `json:"unit_cost_cny"`
		Status      statusEnum  `json:"status"`
		OeePct      float64     `json:"oee_pct"`
		OptPhone    *string     `json:"opt_phone"`
	}

	masked := map[string]string{
		"owner_phone": "MASK",
		"partial_tel": "PARTIAL",
		"oee_pct":     "MASK",
	}

	eq := typedEquip{
		OwnerPhone:  "***",
		UnitCostCny: json.Number("1250000.75"),
		Status:      statusEnum("RUNNING"),
		OeePct:      0,
	}

	if got := FormatMaskedField(eq.OwnerPhone, "owner_phone", masked); got != "•••" {
		t.Fatalf("masked *** phone: got %q, want %q", got, "•••")
	}
	if got := FormatMaskedField(eq.UnitCostCny, "unit_cost_cny", masked); got != "1250000.75" {
		t.Fatalf("unmasked json.Number: got %q, want %q", got, "1250000.75")
	}
	if got := FormatMaskedField(eq.Status, "status", masked); got != "RUNNING" {
		t.Fatalf("named string enum: got %q, want %q", got, "RUNNING")
	}
	if got := FormatMaskedField(statusEnum("***"), "status", nil); got != "•••" {
		t.Fatalf("masked enum token: got %q, want %q", got, "•••")
	}
	if got := FormatMaskedField(eq.OeePct, "oee_pct", masked); got != "•••" {
		t.Fatalf("masked numeric field: got %q, want %q", got, "•••")
	}
	if got := FormatMaskedField("138****0001", "partial_tel", masked); got != "138****0001" {
		t.Fatalf("partial mask: got %q, want %q", got, "138****0001")
	}
	if got := FormatMaskedField(eq.OptPhone, "opt_phone", nil); got != "—" {
		t.Fatalf("typed nil pointer: got %q, want %q", got, "—")
	}
	if got := FormatMaskedField(eq.OptPhone, "owner_phone", masked); got != "•••" {
		t.Fatalf("typed nil pointer with MASK: got %q, want %q", got, "•••")
	}
	phoneVal := "13900001111"
	if got := FormatMaskedField(&phoneVal, "opt_phone", nil); got != "13900001111" {
		t.Fatalf("non-nil pointer: got %q, want %q", got, "13900001111")
	}
	if got := FormatMaskedField("sha256:deadbeef", "id_card", nil); got != "sha256:deadbeef" {
		t.Fatalf("sha256 token: got %q", got)
	}
	if got := FormatMaskedField(math.NaN(), "oee_pct", nil); got != "—" {
		t.Fatalf("NaN: got %q, want em-dash", got)
	}
	if got := FormatMaskedField(math.Inf(1), "oee_pct", nil); got != "—" {
		t.Fatalf("Inf: got %q, want em-dash", got)
	}
	if got := FormatMaskedField(json.Number(""), "unit_cost_cny", nil); got != "—" {
		t.Fatalf("empty json.Number: got %q, want em-dash", got)
	}
	if got := FormatMaskedField(float32(88.5), "oee_pct", nil); got != "88.5" {
		t.Fatalf("float32: got %q, want 88.5", got)
	}
}

func TestMetricHelpersAndDecodeMetricRows(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})

	// Derived metric scalar helpers
	derived, err := client.Metrics().EvaluateDerived(ctx, "tck_equipment", "avg_oee_pct", nil)
	if err != nil {
		t.Fatalf("EvaluateDerived: %v", err)
	}
	if f, ok := derived.Float64(); !ok || f != 74.85 {
		t.Fatalf("derived.Float64(): got (%v, %v), want (74.85, true)", f, ok)
	}
	if n, ok := derived.Number(); !ok || n.String() != "74.85" {
		t.Fatalf("derived.Number(): got (%q, %v), want (74.85, true)", n, ok)
	}

	// Base metric + DecodeMetricRows
	base, err := client.Metrics().EvaluateBase(ctx, "tck_equipment", "total_asset_value", &MetricQueryOptions{
		GroupBy: []string{"status"},
	})
	if err != nil {
		t.Fatalf("EvaluateBase: %v", err)
	}
	if n, ok := base.Number(); !ok || n.String() != "1250000.75" {
		t.Fatalf("base.Number(): got (%q, %v), want (1250000.75, true)", n, ok)
	}

	type assetMetricRow struct {
		Status          string      `json:"status"`
		TotalAssetValue json.Number `json:"total_asset_value"`
		EquipCount      int64       `json:"equip_count"`
	}
	rows, err := DecodeMetricRows[assetMetricRow](base)
	if err != nil {
		t.Fatalf("DecodeMetricRows: %v", err)
	}
	if len(rows) != 2 || rows[0].Status != "RUNNING" || rows[0].TotalAssetValue.String() != "1250000.75" || rows[1].Status != "FAULT" {
		t.Fatalf("unexpected decoded metric rows: %+v", rows)
	}

	// Nil / empty MetricResult edge cases
	var nilMetric *MetricResult
	if _, ok := nilMetric.Float64(); ok {
		t.Fatal("nil MetricResult.Float64() should return false")
	}
	if _, ok := nilMetric.Number(); ok {
		t.Fatal("nil MetricResult.Number() should return false")
	}
	emptyRows, err := DecodeMetricRows[assetMetricRow](nilMetric)
	if err != nil || len(emptyRows) != 0 {
		t.Fatalf("DecodeMetricRows(nil): got (%+v, %v)", emptyRows, err)
	}

	// Comprehensive type coverage for Float64() & Number()
	cases := []struct {
		name      string
		val       any
		wantOK    bool
		wantFloat float64
		wantNum   string
	}{
		{name: "json.Number exact", val: json.Number("1250000.7500"), wantOK: true, wantFloat: 1250000.75, wantNum: "1250000.7500"},
		{name: "float64", val: float64(99.25), wantOK: true, wantFloat: 99.25, wantNum: "99.25"},
		{name: "float32", val: float32(12.5), wantOK: true, wantFloat: 12.5, wantNum: "12.5"},
		{name: "int64", val: int64(9007199254740993), wantOK: true, wantFloat: float64(int64(9007199254740993)), wantNum: "9007199254740993"},
		{name: "int", val: int(42), wantOK: true, wantFloat: 42, wantNum: "42"},
		{name: "uint64", val: uint64(18), wantOK: true, wantFloat: 18, wantNum: "18"},
		{name: "numeric string", val: "  1234.5600 ", wantOK: true, wantFloat: 1234.56, wantNum: "1234.5600"},
		{name: "plus numeric string", val: "+7.5", wantOK: true, wantFloat: 7.5, wantNum: "7.5"},
		{name: "nil", val: nil, wantOK: false},
		{name: "masked string", val: "***", wantOK: false},
		{name: "NaN float", val: math.NaN(), wantOK: false},
		{name: "Inf float", val: math.Inf(1), wantOK: false},
		{name: "NaN string", val: "NaN", wantOK: false},
		{name: "underscore string", val: "1_000", wantOK: false},
		{name: "hex string", val: "0x10", wantOK: false},
		{name: "bool", val: true, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mr := &MetricResult{Value: tc.val}
			gotF, okF := mr.Float64()
			gotN, okN := mr.Number()
			if okF != tc.wantOK || okN != tc.wantOK {
				t.Fatalf("ok mismatch: Float64 ok=%v, Number ok=%v, want %v", okF, okN, tc.wantOK)
			}
			if tc.wantOK {
				if gotF != tc.wantFloat {
					t.Fatalf("Float64() = %v, want %v", gotF, tc.wantFloat)
				}
				if gotN.String() != tc.wantNum {
					t.Fatalf("Number() = %q, want %q", gotN.String(), tc.wantNum)
				}
			}
		})
	}
}

func TestTimeSeriesPointHelpers(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})

	tsRes, err := client.TimeSeries().Query(ctx, "tck_equipment", "spindle_temp_ts", TimeSeriesQueryRequest{
		PrimaryKeys: []string{"EQ-001"},
	})
	if err != nil {
		t.Fatalf("TimeSeries.Query: %v", err)
	}
	pts := tsRes.Series[0].Points
	if f, ok := pts[0].Float64(); !ok || f != 48.2 {
		t.Fatalf("pts[0].Float64(): got (%v, %v), want (48.2, true)", f, ok)
	}
	if n, ok := pts[2].Number(); !ok || n.String() != "53.1" {
		t.Fatalf("pts[2].Number(): got (%q, %v), want (53.1, true)", n, ok)
	}

	// Direct unit edge cases on TimeSeriesPoint
	if f, ok := (TimeSeriesPoint{Value: "62.75"}).Float64(); !ok || f != 62.75 {
		t.Fatalf("string point Float64(): got (%v, %v)", f, ok)
	}
	if n, ok := (TimeSeriesPoint{Value: int64(100)}).Number(); !ok || n.String() != "100" {
		t.Fatalf("int64 point Number(): got (%q, %v)", n, ok)
	}
	if _, ok := (TimeSeriesPoint{Value: "invalid"}).Float64(); ok {
		t.Fatal("non-numeric point should return false")
	}
	if _, ok := (TimeSeriesPoint{Value: nil}).Number(); ok {
		t.Fatal("nil point should return false")
	}
}

func TestExecuteFunctionTyped(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})

	type riskInput struct {
		EquipID     string `json:"equipId"`
		WindowHours int64  `json:"windowHours"`
	}
	type riskOutput struct {
		RiskScore json.Number `json:"riskScore"`
		Level     string      `json:"level"`
	}

	// 1. Struct input + enveloped output against TCK mock server
	res, err := ExecuteFunction[riskOutput](ctx, client, "calc_equipment_risk_score", riskInput{
		EquipID:     "EQ-001",
		WindowHours: 24,
	})
	if err != nil {
		t.Fatalf("ExecuteFunction: %v", err)
	}
	if res.RunID != "fn_run_001" || res.Status != "SUCCEEDED" || res.TraceID != "tr_tck_fn_001" {
		t.Fatalf("unexpected envelope: %+v", res)
	}
	if res.Output.Level != "HIGH" || res.Output.RiskScore.String() != "0.87" {
		t.Fatalf("unexpected typed output: %+v", res.Output)
	}
	req := ms.lastRequest(t)
	if req.Body["equipId"] != "EQ-001" {
		t.Fatalf("struct input not marshaled properly: %+v", req.Body)
	}

	// 2. Nil input sends "{}"
	if _, err := ExecuteFunction[riskOutput](ctx, client, "calc_equipment_risk_score", nil); err != nil {
		t.Fatalf("ExecuteFunction nil input: %v", err)
	}
	if ms.lastRequest(t).RawBody != "{}" {
		t.Fatalf("expected {} for nil input, got %q", ms.lastRequest(t).RawBody)
	}

	// 3. Custom server testing resultJson + UseNumber precision + raw non-enveloped payload
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "resultJson":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"data": {
					"run_id": "fn_run_rj",
					"status": "SUCCEEDED",
					"resultJson": {"amount": 9876543210987654321.123456, "count": 9007199254740993},
					"trace_id": "tr_rj_1"
				}
			}`))
		case "raw":
			_, _ = w.Write([]byte(`{"amount": 42.125, "count": 7}`))
		}
	}))
	defer srv.Close()

	customClient, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat-ok"})
	type precisionOut struct {
		Amount json.Number `json:"amount"`
		Count  int64       `json:"count"`
	}

	mode = "resultJson"
	rjRes, err := ExecuteFunction[precisionOut](ctx, customClient, "exact_fn", (*riskInput)(nil))
	if err != nil {
		t.Fatalf("ExecuteFunction resultJson: %v", err)
	}
	if rjRes.RunID != "fn_run_rj" || rjRes.TraceID != "tr_rj_1" {
		t.Fatalf("snake_case envelope fields mismatch: %+v", rjRes)
	}
	if rjRes.Output.Amount.String() != "9876543210987654321.123456" || rjRes.Output.Count != 9007199254740993 {
		t.Fatalf("UseNumber precision lost: %+v", rjRes.Output)
	}

	mode = "raw"
	rawRes, err := ExecuteFunction[precisionOut](ctx, customClient, "raw_fn", map[string]any{"k": "v"})
	if err != nil {
		t.Fatalf("ExecuteFunction raw: %v", err)
	}
	if rawRes.Output.Amount.String() != "42.125" || rawRes.Output.Count != 7 {
		t.Fatalf("raw decode mismatch: %+v", rawRes.Output)
	}

	// 4. Error cases
	if _, err := ExecuteFunction[riskOutput](ctx, nil, "fn", nil); err == nil {
		t.Fatal("expected error for nil client")
	}
	_, err = ExecuteFunction[riskOutput](ctx, client, "calc_equipment_risk_score", map[string]any{"forceError": true})
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 422 {
		t.Fatalf("expected 422 *Error, got %v", err)
	}
}

func TestActionTypedInputOptionsAndDecodeResult(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})

	type maintenanceInput struct {
		Priority string      `json:"priority"`
		Reason   string      `json:"reason"`
		Budget   json.Number `json:"budget,omitempty"`
	}

	req := ActionRequest{
		PrimaryKeyValue: "EQ-002",
		TypedInput: maintenanceInput{
			Priority: "LOW",
			Reason:   "preventive check",
			Budget:   json.Number("1234567890123456.789"),
		},
		Input: map[string]any{
			"priority": "HIGH", // explicit Input overrides TypedInput
			"extra":    true,
		},
	}
	for _, opt := range []ActionOption{
		WithIdempotencyKey("idem-typed-001"),
		WithPurpose("quarterly-pm"),
		WithActor("usr-42", "OPERATOR"),
	} {
		opt(&req)
	}

	res, err := client.Actions().Execute(ctx, "tck_equipment", "dispatch_maintenance", req)
	if err != nil {
		t.Fatalf("Actions.Execute with TypedInput + options: %v", err)
	}

	sent := ms.lastRequest(t)
	if sent.Headers.Get("Idempotency-Key") != "idem-typed-001" {
		t.Fatalf("Idempotency-Key header mismatch: %q", sent.Headers.Get("Idempotency-Key"))
	}
	if sent.Body["idempotencyKey"] != "idem-typed-001" || sent.Body["purpose"] != "quarterly-pm" {
		t.Fatalf("option fields missing on wire: %+v", sent.Body)
	}
	if sent.Body["actorId"] != "usr-42" || sent.Body["actorType"] != "OPERATOR" {
		t.Fatalf("actor option fields missing on wire: %+v", sent.Body)
	}
	sentInput, ok := sent.Body["input"].(map[string]any)
	if !ok {
		t.Fatalf("expected input object on wire, got %+v", sent.Body["input"])
	}
	if sentInput["priority"] != "HIGH" {
		t.Fatalf("explicit Input should override TypedInput: got %v", sentInput["priority"])
	}
	if sentInput["reason"] != "preventive check" || sentInput["extra"] != true {
		t.Fatalf("merged input mismatch: %+v", sentInput)
	}
	if num, ok := sentInput["budget"].(json.Number); !ok || num.String() != "1234567890123456.789" {
		t.Fatalf("TypedInput json.Number precision lost on wire: %#v", sentInput["budget"])
	}
	// Ensure caller's req.Input map was NOT mutated
	if _, mutated := req.Input["reason"]; mutated {
		t.Fatalf("caller req.Input was mutated: %+v", req.Input)
	}

	// DecodeActionResult & DecodeResult against TCK execute response
	type dispatchOut struct {
		Dispatched  bool   `json:"dispatched"`
		WorkOrderID string `json:"workOrderId"`
	}
	decoded, err := DecodeActionResult[dispatchOut](res)
	if err != nil {
		t.Fatalf("DecodeActionResult: %v", err)
	}
	if !decoded.Dispatched || decoded.WorkOrderID != "WO-2026-010" {
		t.Fatalf("unexpected decoded action result: %+v", decoded)
	}

	var dstOut dispatchOut
	if err := res.DecodeResult(&dstOut); err != nil {
		t.Fatalf("res.DecodeResult: %v", err)
	}
	if !dstOut.Dispatched || dstOut.WorkOrderID != "WO-2026-010" {
		t.Fatalf("unexpected DecodeResult output: %+v", dstOut)
	}

	// Verify ActionResult.UnmarshalJSON + DecodeActionResult preserves high-precision numbers
	var precRes ActionResult
	rawPayload := `{"actionRunId":"run_prec","status":"SUCCESS","resultJson":{"exactAmount":9876543210987654321.54321,"seq":9007199254740993}}`
	if err := json.Unmarshal([]byte(rawPayload), &precRes); err != nil {
		t.Fatalf("Unmarshal ActionResult: %v", err)
	}
	type precActionOut struct {
		ExactAmount json.Number `json:"exactAmount"`
		Seq         int64       `json:"seq"`
	}
	precOut, err := DecodeActionResult[precActionOut](&precRes)
	if err != nil {
		t.Fatalf("DecodeActionResult precision: %v", err)
	}
	if precOut.ExactAmount.String() != "9876543210987654321.54321" || precOut.Seq != 9007199254740993 {
		t.Fatalf("ActionResult numeric precision lost: %+v", precOut)
	}

	// Error guards
	var nilRes *ActionResult
	if _, err := DecodeActionResult[dispatchOut](nilRes); err == nil {
		t.Fatal("expected error decoding nil ActionResult")
	}
	if err := res.DecodeResult(nil); err == nil {
		t.Fatal("expected error decoding into nil dst")
	}
}

func TestFilterAll27OperatorsWireJSON(t *testing.T) {
	winLast := &TsWindow{Last: "24h"}
	winRange := &TsWindow{StartTime: "2026-12-30T08:00:00Z", EndTime: "2026-12-30T09:00:00Z"}
	polyGeom := map[string]any{
		"type": "Polygon",
		"coordinates": [][][]float64{
			{{121.4, 31.2}, {121.5, 31.2}, {121.5, 31.3}, {121.4, 31.3}, {121.4, 31.2}},
		},
	}

	cases := []struct {
		name     string
		expr     FilterExpr
		wantOp   string
		wantJSON string
		hasValue bool
	}{
		// 13 existing operators
		{name: "Eq", expr: Eq("status", "RUNNING"), wantOp: "EQUALS", wantJSON: `{"propertyApiName":"status","operator":"EQUALS","value":"RUNNING"}`, hasValue: true},
		{name: "Ne", expr: Ne("status", "FAULT"), wantOp: "NOT_EQUALS", wantJSON: `{"propertyApiName":"status","operator":"NOT_EQUALS","value":"FAULT"}`, hasValue: true},
		{name: "Gt", expr: Gt("oee_pct", 80), wantOp: "GREATER_THAN", wantJSON: `{"propertyApiName":"oee_pct","operator":"GREATER_THAN","value":80}`, hasValue: true},
		{name: "Gte", expr: Gte("oee_pct", 85.5), wantOp: "GREATER_OR_EQUALS", wantJSON: `{"propertyApiName":"oee_pct","operator":"GREATER_OR_EQUALS","value":85.5}`, hasValue: true},
		{name: "Lt", expr: Lt("line_no", 5), wantOp: "LESS_THAN", wantJSON: `{"propertyApiName":"line_no","operator":"LESS_THAN","value":5}`, hasValue: true},
		{name: "Lte", expr: Lte("line_no", 3), wantOp: "LESS_OR_EQUALS", wantJSON: `{"propertyApiName":"line_no","operator":"LESS_OR_EQUALS","value":3}`, hasValue: true},
		{name: "In", expr: In("status", []string{"RUNNING", "IDLE"}), wantOp: "IN", wantJSON: `{"propertyApiName":"status","operator":"IN","value":["RUNNING","IDLE"]}`, hasValue: true},
		{name: "Nin", expr: Nin("status", []string{"FAULT"}), wantOp: "NOT_IN", wantJSON: `{"propertyApiName":"status","operator":"NOT_IN","value":["FAULT"]}`, hasValue: true},
		{name: "Contains", expr: Contains("equip_name", "CNC"), wantOp: "CONTAINS", wantJSON: `{"propertyApiName":"equip_name","operator":"CONTAINS","value":"CNC"}`, hasValue: true},
		{name: "StartsWith", expr: StartsWith("equip_id", "EQ-"), wantOp: "STARTS_WITH", wantJSON: `{"propertyApiName":"equip_id","operator":"STARTS_WITH","value":"EQ-"}`, hasValue: true},
		{name: "EndsWith", expr: EndsWith("equip_id", "-001"), wantOp: "ENDS_WITH", wantJSON: `{"propertyApiName":"equip_id","operator":"ENDS_WITH","value":"-001"}`, hasValue: true},
		{name: "IsNull", expr: IsNull("notes_rich"), wantOp: "IS_NULL", wantJSON: `{"propertyApiName":"notes_rich","operator":"IS_NULL"}`, hasValue: false},
		{name: "IsNotNull", expr: IsNotNull("owner_phone"), wantOp: "IS_NOT_NULL", wantJSON: `{"propertyApiName":"owner_phone","operator":"IS_NOT_NULL"}`, hasValue: false},

		// 4 text extended operators
		{name: "Like", expr: Like("equip_name", "%Spindle%"), wantOp: "LIKE", wantJSON: `{"propertyApiName":"equip_name","operator":"LIKE","value":"%Spindle%"}`, hasValue: true},
		{name: "ILike", expr: ILike("equip_name", "%spindle%"), wantOp: "ILIKE", wantJSON: `{"propertyApiName":"equip_name","operator":"ILIKE","value":"%spindle%"}`, hasValue: true},
		{name: "IsEmpty", expr: IsEmpty("notes_rich"), wantOp: "IS_EMPTY", wantJSON: `{"propertyApiName":"notes_rich","operator":"IS_EMPTY"}`, hasValue: false},
		{name: "IsNotEmpty", expr: IsNotEmpty("notes_rich"), wantOp: "IS_NOT_EMPTY", wantJSON: `{"propertyApiName":"notes_rich","operator":"IS_NOT_EMPTY"}`, hasValue: false},

		// 4 geo pre-filter operators
		{name: "GeoWithinDistance", expr: GeoWithinDistance("location_point", 31.23, 121.47, 500), wantOp: "GEO_WITHIN_DISTANCE", wantJSON: `{"propertyApiName":"location_point","operator":"GEO_WITHIN_DISTANCE","value":{"centerLat":31.23,"centerLon":121.47,"radiusMeters":500}}`, hasValue: true},
		{name: "GeoBbox", expr: GeoBbox("location_point", 121.4, 31.2, 121.5, 31.3), wantOp: "GEO_BBOX", wantJSON: `{"propertyApiName":"location_point","operator":"GEO_BBOX","value":[121.4,31.2,121.5,31.3]}`, hasValue: true},
		{name: "GeoContainsPoint", expr: GeoContainsPoint("safety_zone", 31.23, 121.47), wantOp: "GEO_CONTAINS_POINT", wantJSON: `{"propertyApiName":"safety_zone","operator":"GEO_CONTAINS_POINT","value":{"pointLat":31.23,"pointLon":121.47}}`, hasValue: true},
		{name: "GeoIntersects", expr: GeoIntersects("safety_zone", polyGeom), wantOp: "GEO_INTERSECTS", wantJSON: `{"propertyApiName":"safety_zone","operator":"GEO_INTERSECTS","value":{"coordinates":[[[121.4,31.2],[121.5,31.2],[121.5,31.3],[121.4,31.3],[121.4,31.2]]],"type":"Polygon"}}`, hasValue: true},

		// 6 time-series pre-filter operators (both nil window and populated window)
		{name: "TsAggCompare_nilWindow", expr: TsAggCompare("spindle_temp_ts", "MAX", "GT", 80.5, nil), wantOp: "TS_AGG_COMPARE", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_AGG_COMPARE","value":{"agg":"MAX","op":"GT","threshold":80.5}}`, hasValue: true},
		{name: "TsAggCompare_withWindow", expr: TsAggCompare("spindle_temp_ts", "AVG", "GTE", 50.0, winRange), wantOp: "TS_AGG_COMPARE", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_AGG_COMPARE","value":{"agg":"AVG","op":"GTE","threshold":50,"window":{"startTime":"2026-12-30T08:00:00Z","endTime":"2026-12-30T09:00:00Z"}}}`, hasValue: true},
		{name: "TsLatestEq_nilWindow", expr: TsLatestEq("spindle_temp_ts", 53.1, nil), wantOp: "TS_LATEST_EQ", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_LATEST_EQ","value":{"value":53.1}}`, hasValue: true},
		{name: "TsLatestEq_withWindow", expr: TsLatestEq("spindle_temp_ts", "FAULT", winLast), wantOp: "TS_LATEST_EQ", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_LATEST_EQ","value":{"value":"FAULT","window":{"last":"24h"}}}`, hasValue: true},
		{name: "TsAnyMatch_nilWindow", expr: TsAnyMatch("spindle_temp_ts", []float64{51.4, 53.1}, nil), wantOp: "TS_ANY_MATCH", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_ANY_MATCH","value":{"values":[51.4,53.1]}}`, hasValue: true},
		{name: "TsAnyMatch_withWindow", expr: TsAnyMatch("spindle_temp_ts", []string{"FAULT", "WARN"}, winLast), wantOp: "TS_ANY_MATCH", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_ANY_MATCH","value":{"values":["FAULT","WARN"],"window":{"last":"24h"}}}`, hasValue: true},
		{name: "TsMatchCount_nilWindow", expr: TsMatchCount("spindle_temp_ts", []string{"OVERHEAT"}, 3, nil), wantOp: "TS_MATCH_COUNT", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_MATCH_COUNT","value":{"minCount":3,"values":["OVERHEAT"]}}`, hasValue: true},
		{name: "TsMatchCount_withWindow", expr: TsMatchCount("spindle_temp_ts", []string{"OVERHEAT"}, 2, winRange), wantOp: "TS_MATCH_COUNT", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_MATCH_COUNT","value":{"minCount":2,"values":["OVERHEAT"],"window":{"startTime":"2026-12-30T08:00:00Z","endTime":"2026-12-30T09:00:00Z"}}}`, hasValue: true},
		{name: "TsHasData_nilWindow", expr: TsHasData("spindle_temp_ts", nil), wantOp: "TS_HAS_DATA", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_HAS_DATA"}`, hasValue: false},
		{name: "TsHasData_withWindow", expr: TsHasData("spindle_temp_ts", winLast), wantOp: "TS_HAS_DATA", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_HAS_DATA","value":{"window":{"last":"24h"}}}`, hasValue: true},
		{name: "TsNoData_nilWindow", expr: TsNoData("spindle_temp_ts", nil), wantOp: "TS_NO_DATA", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_NO_DATA"}`, hasValue: false},
		{name: "TsNoData_withWindow", expr: TsNoData("spindle_temp_ts", winRange), wantOp: "TS_NO_DATA", wantJSON: `{"propertyApiName":"spindle_temp_ts","operator":"TS_NO_DATA","value":{"window":{"startTime":"2026-12-30T08:00:00Z","endTime":"2026-12-30T09:00:00Z"}}}`, hasValue: true},
	}

	seenOps := make(map[string]bool)
	for _, tc := range cases {
		seenOps[tc.wantOp] = true
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.expr)
			if err != nil {
				t.Fatalf("MarshalJSON(%s): %v", tc.name, err)
			}
			if string(raw) != tc.wantJSON {
				t.Fatalf("wire JSON mismatch:\n got: %s\nwant: %s", string(raw), tc.wantJSON)
			}

			wire := tc.expr.ToWire()
			if wire["operator"] != tc.wantOp {
				t.Fatalf("ToWire operator = %v, want %s", wire["operator"], tc.wantOp)
			}
			_, wireHasVal := wire["value"]
			if wireHasVal != tc.hasValue {
				t.Fatalf("ToWire hasValue = %v, want %v (wire=%+v)", wireHasVal, tc.hasValue, wire)
			}
			wireJSON, err := json.Marshal(wire)
			if err != nil {
				t.Fatalf("Marshal(ToWire): %v", err)
			}
			var gotObj, wantObj any
			if err := json.Unmarshal(wireJSON, &gotObj); err != nil {
				t.Fatalf("Unmarshal wireJSON: %v", err)
			}
			if err := json.Unmarshal([]byte(tc.wantJSON), &wantObj); err != nil {
				t.Fatalf("Unmarshal wantJSON: %v", err)
			}
			gotCanon, _ := json.Marshal(gotObj)
			wantCanon, _ := json.Marshal(wantObj)
			if string(gotCanon) != string(wantCanon) {
				t.Fatalf("ToWire JSON mismatch:\n got: %s\nwant: %s", string(gotCanon), string(wantCanon))
			}
		})
	}

	if len(seenOps) != 27 {
		t.Fatalf("expected all 27 backend FilterOperatorEnum operators covered, got %d", len(seenOps))
	}

	// Verify composite AST combining text, geo, and time-series filters
	combo := And(
		Or(Like("equip_name", "%CNC%"), ILike("equip_name", "%lathe%")),
		GeoWithinDistance("location_point", 31.23, 121.47, 1000),
		TsAggCompare("spindle_temp_ts", "MAX", "GT", 75, winLast),
		Not(TsNoData("spindle_temp_ts", nil)),
	)
	comboBytes, err := json.Marshal(combo)
	if err != nil {
		t.Fatalf("Marshal composite AST: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(comboBytes, &parsed); err != nil {
		t.Fatalf("Unmarshal composite AST: %v", err)
	}
	if parsed["logicOperator"] != "AND" {
		t.Fatalf("expected top-level AND, got %v", parsed["logicOperator"])
	}
	conds, ok := parsed["conditions"].([]any)
	if !ok || len(conds) != 4 {
		t.Fatalf("expected 4 top-level conditions, got %+v", parsed["conditions"])
	}
}
