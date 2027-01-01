package osdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTypedFieldsAll12FieldTypesAndOrderBySpec(t *testing.T) {
	type equipStatus string
	const (
		statusRunning equipStatus = "RUNNING"
		statusIdle    equipStatus = "IDLE"
		statusFault   equipStatus = "FAULT"
	)

	var (
		fName   = NewStringField("equip_name")
		fStatus = NewEnumField[equipStatus]("status")
		fLine   = NewNumberField[int32]("line_no")
		fCycles = NewNumberField[int64]("cycle_count")
		fOee    = NewNumberField[float64]("oee_pct")
		fCost   = NewDecimalField("unit_cost_cny")
		fCrit   = NewBoolField("is_critical")
		fDate   = NewDateField("commissioned_date")
		fTags   = NewArrayField("tags")
		fSpec   = NewStructField("spec_payload")
		fPoint  = NewGeoPointField("location_point")
		fZone   = NewGeoShapeField("safety_zone")
		fMedia  = NewMediaField("manual_doc")
		fTemp   = NewTimeSeriesField("spindle_temp_ts")
	)

	if fName.Name() != "equip_name" || fStatus.Name() != "status" || fOee.Name() != "oee_pct" ||
		fCost.Name() != "unit_cost_cny" || fCrit.Name() != "is_critical" || fDate.Name() != "commissioned_date" ||
		fTags.Name() != "tags" || fSpec.Name() != "spec_payload" || fPoint.Name() != "location_point" ||
		fZone.Name() != "safety_zone" || fMedia.Name() != "manual_doc" || fTemp.Name() != "spindle_temp_ts" {
		t.Fatal("unexpected field Name()")
	}

	win := &TsWindow{Last: "24h"}
	poly := map[string]any{"type": "Polygon", "coordinates": [][][]float64{{{121.4, 31.2}, {121.5, 31.2}, {121.5, 31.3}, {121.4, 31.2}}}}
	var decimalStrVar = "99999.95"

	exprs := []struct {
		name     string
		expr     FilterExpr
		wantOp   string
		wantJSON string
	}{
		{"StringEq", fName.Eq("CNC-1"), "EQUALS", `{"propertyApiName":"equip_name","operator":"EQUALS","value":"CNC-1"}`},
		{"StringNe", fName.Ne("CNC-2"), "NOT_EQUALS", `{"propertyApiName":"equip_name","operator":"NOT_EQUALS","value":"CNC-2"}`},
		{"StringIn", fName.In("A", "B"), "IN", `{"propertyApiName":"equip_name","operator":"IN","value":["A","B"]}`},
		{"StringNotIn", fName.NotIn("C"), "NOT_IN", `{"propertyApiName":"equip_name","operator":"NOT_IN","value":["C"]}`},
		{"StringContains", fName.Contains("CNC"), "CONTAINS", `{"propertyApiName":"equip_name","operator":"CONTAINS","value":"CNC"}`},
		{"StringLike", fName.Like("%CNC%"), "LIKE", `{"propertyApiName":"equip_name","operator":"LIKE","value":"%CNC%"}`},
		{"StringILike", fName.ILike("%cnc%"), "ILIKE", `{"propertyApiName":"equip_name","operator":"ILIKE","value":"%cnc%"}`},
		{"StringStartsWith", fName.StartsWith("CNC"), "STARTS_WITH", `{"propertyApiName":"equip_name","operator":"STARTS_WITH","value":"CNC"}`},
		{"StringEndsWith", fName.EndsWith("-1"), "ENDS_WITH", `{"propertyApiName":"equip_name","operator":"ENDS_WITH","value":"-1"}`},
		{"StringIsNull", fName.IsNull(), "IS_NULL", `{"propertyApiName":"equip_name","operator":"IS_NULL"}`},
		{"StringIsNotNull", fName.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"equip_name","operator":"IS_NOT_NULL"}`},
		{"StringIsEmpty", fName.IsEmpty(), "IS_EMPTY", `{"propertyApiName":"equip_name","operator":"IS_EMPTY"}`},
		{"StringIsNotEmpty", fName.IsNotEmpty(), "IS_NOT_EMPTY", `{"propertyApiName":"equip_name","operator":"IS_NOT_EMPTY"}`},

		// EnumField without any string(...) cast
		{"EnumEq", fStatus.Eq(statusRunning), "EQUALS", `{"propertyApiName":"status","operator":"EQUALS","value":"RUNNING"}`},
		{"EnumNe", fStatus.Ne(statusFault), "NOT_EQUALS", `{"propertyApiName":"status","operator":"NOT_EQUALS","value":"FAULT"}`},
		{"EnumIn", fStatus.In(statusRunning, statusIdle), "IN", `{"propertyApiName":"status","operator":"IN","value":["RUNNING","IDLE"]}`},
		{"EnumNotIn", fStatus.NotIn(statusFault), "NOT_IN", `{"propertyApiName":"status","operator":"NOT_IN","value":["FAULT"]}`},
		{"EnumIsNull", fStatus.IsNull(), "IS_NULL", `{"propertyApiName":"status","operator":"IS_NULL"}`},
		{"EnumIsNotNull", fStatus.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"status","operator":"IS_NOT_NULL"}`},

		// NumberField int32/int64/float64
		{"Int32Eq", fLine.Eq(1), "EQUALS", `{"propertyApiName":"line_no","operator":"EQUALS","value":1}`},
		{"Int32Ne", fLine.Ne(2), "NOT_EQUALS", `{"propertyApiName":"line_no","operator":"NOT_EQUALS","value":2}`},
		{"Int32In", fLine.In(1, 3), "IN", `{"propertyApiName":"line_no","operator":"IN","value":[1,3]}`},
		{"Int32NotIn", fLine.NotIn(9), "NOT_IN", `{"propertyApiName":"line_no","operator":"NOT_IN","value":[9]}`},
		{"Int64Gt", fCycles.Gt(1000000), "GREATER_THAN", `{"propertyApiName":"cycle_count","operator":"GREATER_THAN","value":1000000}`},
		{"Float64Gte", fOee.Gte(85.5), "GREATER_OR_EQUALS", `{"propertyApiName":"oee_pct","operator":"GREATER_OR_EQUALS","value":85.5}`},
		{"Float64Lt", fOee.Lt(99.9), "LESS_THAN", `{"propertyApiName":"oee_pct","operator":"LESS_THAN","value":99.9}`},
		{"Float64Lte", fOee.Lte(95.0), "LESS_OR_EQUALS", `{"propertyApiName":"oee_pct","operator":"LESS_OR_EQUALS","value":95}`},
		{"Float64IsNull", fOee.IsNull(), "IS_NULL", `{"propertyApiName":"oee_pct","operator":"IS_NULL"}`},
		{"Float64IsNotNull", fOee.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"oee_pct","operator":"IS_NOT_NULL"}`},

		// DecimalField accepting both json.Number and string (const & var)
		{"DecimalEqNum", fCost.Eq(json.Number("1250000.75")), "EQUALS", `{"propertyApiName":"unit_cost_cny","operator":"EQUALS","value":"1250000.75"}`},
		{"DecimalNeStr", fCost.Ne("0.00"), "NOT_EQUALS", `{"propertyApiName":"unit_cost_cny","operator":"NOT_EQUALS","value":"0.00"}`},
		{"DecimalGtVar", fCost.Gt(decimalStrVar), "GREATER_THAN", `{"propertyApiName":"unit_cost_cny","operator":"GREATER_THAN","value":"99999.95"}`},
		{"DecimalGte", fCost.Gte(json.Number("10.50")), "GREATER_OR_EQUALS", `{"propertyApiName":"unit_cost_cny","operator":"GREATER_OR_EQUALS","value":"10.50"}`},
		{"DecimalLt", fCost.Lt("500.00"), "LESS_THAN", `{"propertyApiName":"unit_cost_cny","operator":"LESS_THAN","value":"500.00"}`},
		{"DecimalLte", fCost.Lte(json.Number("500.00")), "LESS_OR_EQUALS", `{"propertyApiName":"unit_cost_cny","operator":"LESS_OR_EQUALS","value":"500.00"}`},
		{"DecimalIn", fCost.In(json.Number("10.50"), decimalStrVar), "IN", `{"propertyApiName":"unit_cost_cny","operator":"IN","value":["10.50","99999.95"]}`},
		{"DecimalNotIn", fCost.NotIn("0.00"), "NOT_IN", `{"propertyApiName":"unit_cost_cny","operator":"NOT_IN","value":["0.00"]}`},
		{"DecimalIsNull", fCost.IsNull(), "IS_NULL", `{"propertyApiName":"unit_cost_cny","operator":"IS_NULL"}`},
		{"DecimalIsNotNull", fCost.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"unit_cost_cny","operator":"IS_NOT_NULL"}`},

		// BoolField
		{"BoolEq", fCrit.Eq(true), "EQUALS", `{"propertyApiName":"is_critical","operator":"EQUALS","value":true}`},
		{"BoolNe", fCrit.Ne(false), "NOT_EQUALS", `{"propertyApiName":"is_critical","operator":"NOT_EQUALS","value":false}`},
		{"BoolIsTrue", fCrit.IsTrue(), "EQUALS", `{"propertyApiName":"is_critical","operator":"EQUALS","value":true}`},
		{"BoolIsFalse", fCrit.IsFalse(), "EQUALS", `{"propertyApiName":"is_critical","operator":"EQUALS","value":false}`},
		{"BoolIsNull", fCrit.IsNull(), "IS_NULL", `{"propertyApiName":"is_critical","operator":"IS_NULL"}`},
		{"BoolIsNotNull", fCrit.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"is_critical","operator":"IS_NOT_NULL"}`},

		// DateField
		{"DateEq", fDate.Eq("2025-01-01"), "EQUALS", `{"propertyApiName":"commissioned_date","operator":"EQUALS","value":"2025-01-01"}`},
		{"DateNe", fDate.Ne("2024-01-01"), "NOT_EQUALS", `{"propertyApiName":"commissioned_date","operator":"NOT_EQUALS","value":"2024-01-01"}`},
		{"DateGt", fDate.Gt("2024-01-01"), "GREATER_THAN", `{"propertyApiName":"commissioned_date","operator":"GREATER_THAN","value":"2024-01-01"}`},
		{"DateGte", fDate.Gte("2024-06-01"), "GREATER_OR_EQUALS", `{"propertyApiName":"commissioned_date","operator":"GREATER_OR_EQUALS","value":"2024-06-01"}`},
		{"DateLt", fDate.Lt("2026-01-01"), "LESS_THAN", `{"propertyApiName":"commissioned_date","operator":"LESS_THAN","value":"2026-01-01"}`},
		{"DateLte", fDate.Lte("2026-12-31"), "LESS_OR_EQUALS", `{"propertyApiName":"commissioned_date","operator":"LESS_OR_EQUALS","value":"2026-12-31"}`},
		{"DateIn", fDate.In("2025-01-01", "2025-02-01"), "IN", `{"propertyApiName":"commissioned_date","operator":"IN","value":["2025-01-01","2025-02-01"]}`},
		{"DateNotIn", fDate.NotIn("2020-01-01"), "NOT_IN", `{"propertyApiName":"commissioned_date","operator":"NOT_IN","value":["2020-01-01"]}`},
		{"DateIsNull", fDate.IsNull(), "IS_NULL", `{"propertyApiName":"commissioned_date","operator":"IS_NULL"}`},
		{"DateIsNotNull", fDate.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"commissioned_date","operator":"IS_NOT_NULL"}`},

		// ArrayField
		{"ArrayContains", fTags.Contains("bottleneck"), "CONTAINS", `{"propertyApiName":"tags","operator":"CONTAINS","value":"bottleneck"}`},
		{"ArrayIsNull", fTags.IsNull(), "IS_NULL", `{"propertyApiName":"tags","operator":"IS_NULL"}`},
		{"ArrayIsNotNull", fTags.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"tags","operator":"IS_NOT_NULL"}`},
		{"ArrayIsEmpty", fTags.IsEmpty(), "IS_EMPTY", `{"propertyApiName":"tags","operator":"IS_EMPTY"}`},
		{"ArrayIsNotEmpty", fTags.IsNotEmpty(), "IS_NOT_EMPTY", `{"propertyApiName":"tags","operator":"IS_NOT_EMPTY"}`},

		// StructField
		{"StructContains", fSpec.Contains("siemens"), "CONTAINS", `{"propertyApiName":"spec_payload","operator":"CONTAINS","value":"siemens"}`},
		{"StructLike", fSpec.Like("%v2%"), "LIKE", `{"propertyApiName":"spec_payload","operator":"LIKE","value":"%v2%"}`},
		{"StructILike", fSpec.ILike("%V2%"), "ILIKE", `{"propertyApiName":"spec_payload","operator":"ILIKE","value":"%V2%"}`},
		{"StructIsNull", fSpec.IsNull(), "IS_NULL", `{"propertyApiName":"spec_payload","operator":"IS_NULL"}`},
		{"StructIsNotNull", fSpec.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"spec_payload","operator":"IS_NOT_NULL"}`},

		// GeoPointField & GeoShapeField
		{"GeoPointBbox", fPoint.GeoBbox(121.4, 31.2, 121.5, 31.3), "GEO_BBOX", `{"propertyApiName":"location_point","operator":"GEO_BBOX","value":[121.4,31.2,121.5,31.3]}`},
		{"GeoPointWithin", fPoint.GeoWithinDistance(31.23, 121.47, 500), "GEO_WITHIN_DISTANCE", `{"propertyApiName":"location_point","operator":"GEO_WITHIN_DISTANCE","value":{"centerLat":31.23,"centerLon":121.47,"radiusMeters":500}}`},
		{"GeoPointIntersects", fPoint.GeoIntersects(poly), "GEO_INTERSECTS", `{"propertyApiName":"location_point","operator":"GEO_INTERSECTS","value":{"coordinates":[[[121.4,31.2],[121.5,31.2],[121.5,31.3],[121.4,31.2]]],"type":"Polygon"}}`},
		{"GeoPointIsNull", fPoint.IsNull(), "IS_NULL", `{"propertyApiName":"location_point","operator":"IS_NULL"}`},
		{"GeoPointIsNotNull", fPoint.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"location_point","operator":"IS_NOT_NULL"}`},
		{"GeoShapeBbox", fZone.GeoBbox(121.4, 31.2, 121.5, 31.3), "GEO_BBOX", `{"propertyApiName":"safety_zone","operator":"GEO_BBOX","value":[121.4,31.2,121.5,31.3]}`},
		{"GeoShapeContainsPoint", fZone.GeoContainsPoint(31.23, 121.47), "GEO_CONTAINS_POINT", `{"propertyApiName":"safety_zone","operator":"GEO_CONTAINS_POINT","value":{"pointLat":31.23,"pointLon":121.47}}`},
		{"GeoShapeIntersects", fZone.GeoIntersects(poly), "GEO_INTERSECTS", `{"propertyApiName":"safety_zone","operator":"GEO_INTERSECTS","value":{"coordinates":[[[121.4,31.2],[121.5,31.2],[121.5,31.3],[121.4,31.2]]],"type":"Polygon"}}`},
		{"GeoShapeIsNull", fZone.IsNull(), "IS_NULL", `{"propertyApiName":"safety_zone","operator":"IS_NULL"}`},
		{"GeoShapeIsNotNull", fZone.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"safety_zone","operator":"IS_NOT_NULL"}`},

		// MediaField
		{"MediaIsNull", fMedia.IsNull(), "IS_NULL", `{"propertyApiName":"manual_doc","operator":"IS_NULL"}`},
		{"MediaIsNotNull", fMedia.IsNotNull(), "IS_NOT_NULL", `{"propertyApiName":"manual_doc","operator":"IS_NOT_NULL"}`},
		{"MediaIsEmpty", fMedia.IsEmpty(), "IS_EMPTY", `{"propertyApiName":"manual_doc","operator":"IS_EMPTY"}`},
		{"MediaIsNotEmpty", fMedia.IsNotEmpty(), "IS_NOT_EMPTY", `{"propertyApiName":"manual_doc","operator":"IS_NOT_EMPTY"}`},

		// TimeSeriesField
		{"TsHasData", fTemp.TsHasData(nil), "TS_HAS_DATA", `{"propertyApiName":"spindle_temp_ts","operator":"TS_HAS_DATA"}`},
		{"TsNoData", fTemp.TsNoData(win), "TS_NO_DATA", `{"propertyApiName":"spindle_temp_ts","operator":"TS_NO_DATA","value":{"window":{"last":"24h"}}}`},
		{"TsAggCompare", fTemp.TsAggCompare("MAX", "GT", 80.5, win), "TS_AGG_COMPARE", `{"propertyApiName":"spindle_temp_ts","operator":"TS_AGG_COMPARE","value":{"agg":"MAX","op":"GT","threshold":80.5,"window":{"last":"24h"}}}`},
		{"TsLatestEq", fTemp.TsLatestEq(53.1, nil), "TS_LATEST_EQ", `{"propertyApiName":"spindle_temp_ts","operator":"TS_LATEST_EQ","value":{"value":53.1}}`},
		{"TsAnyMatch", fTemp.TsAnyMatch([]float64{51.4, 53.1}, nil), "TS_ANY_MATCH", `{"propertyApiName":"spindle_temp_ts","operator":"TS_ANY_MATCH","value":{"values":[51.4,53.1]}}`},
		{"TsMatchCount", fTemp.TsMatchCount([]string{"WARN"}, 2, win), "TS_MATCH_COUNT", `{"propertyApiName":"spindle_temp_ts","operator":"TS_MATCH_COUNT","value":{"minCount":2,"values":["WARN"],"window":{"last":"24h"}}}`},
	}

	seenOps := make(map[string]bool)
	for _, tc := range exprs {
		seenOps[tc.wantOp] = true
		raw, err := json.Marshal(tc.expr)
		if err != nil {
			t.Fatalf("%s marshal: %v", tc.name, err)
		}
		if string(raw) != tc.wantJSON {
			t.Fatalf("%s JSON mismatch:\n got: %s\nwant: %s", tc.name, string(raw), tc.wantJSON)
		}
	}
	if len(seenOps) != 27 {
		t.Fatalf("expected all 27 filter operators covered by typed fields, got %d", len(seenOps))
	}

	// Verify typed SortSpec + OrderBySpec on ObjectSet
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = decodeJSONWithNumber(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"records":[],"page":{"total":0,"current":1,"size":20}}}`))
	}))
	defer srv.Close()

	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat"})
	_, err := NewObjectSet[map[string]any](client, "tck_equipment").
		Where(fStatus.Eq(statusRunning), fOee.Gte(80)).
		OrderBySpec(fOee.Desc(), fName.Asc(), fStatus.Asc(), fCost.Desc(), fDate.Asc()).
		FetchPage(context.Background())
	if err != nil {
		t.Fatalf("OrderBySpec FetchPage: %v", err)
	}
	sorts, ok := gotBody["sorts"].([]any)
	if !ok || len(sorts) != 5 {
		t.Fatalf("expected 5 SortSpecs, got %+v", gotBody["sorts"])
	}
	s0 := sorts[0].(map[string]any)
	s1 := sorts[1].(map[string]any)
	if s0["propertyApiName"] != "oee_pct" || s0["direction"] != "DESC" || s1["propertyApiName"] != "equip_name" || s1["direction"] != "ASC" {
		t.Fatalf("unexpected sorts wire payload: %+v", sorts)
	}
}

func TestPageIteratorLazyPaginationAndGet(t *testing.T) {
	type eq struct {
		EquipID string `json:"equip_id"`
	}

	allItems := []eq{{EquipID: "EQ-1"}, {EquipID: "EQ-2"}, {EquipID: "EQ-3"}, {EquipID: "EQ-4"}, {EquipID: "EQ-5"}}
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = decodeJSONWithNumber(raw, &body)

		w.Header().Set("Content-Type", "application/json")
		if pk, ok := body["primaryKeyValue"].(string); ok && pk != "" {
			for _, item := range allItems {
				if item.EquipID == pk {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"code": 200,
						"data": map[string]any{"records": []eq{item}, "page": map[string]any{"total": 1, "current": 1, "size": 1}},
					})
					return
				}
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"records":[],"page":{"total":0,"current":1,"size":1}}}`))
			return
		}

		pageObj := body["page"].(map[string]any)
		current, _ := pageObj["current"].(json.Number).Int64()
		size, _ := pageObj["size"].(json.Number).Int64()
		start := int((current - 1) * size)
		end := start + int(size)
		if start > len(allItems) {
			start = len(allItems)
		}
		if end > len(allItems) {
			end = len(allItems)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{
				"records": allItems[start:end],
				"page":    map[string]any{"total": len(allItems), "current": current, "size": size},
			},
		})
	}))
	defer srv.Close()

	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat"})
	set := NewObjectSet[eq](client, "tck_equipment")

	// 1. Full iteration streams 3 pages (2 + 2 + 1)
	it := set.Iterate(ctx, 2)
	var got []string
	for it.Next() {
		got = append(got, it.Item().EquipID)
	}
	if err := it.Err(); err != nil {
		t.Fatalf("Iterate Err: %v", err)
	}
	if len(got) != 5 || got[0] != "EQ-1" || got[4] != "EQ-5" {
		t.Fatalf("unexpected iterated items: %+v", got)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected exactly 3 page fetches, got %d", calls.Load())
	}

	// 2. Early break after 1 item fetches ONLY 1 page (lazy!)
	calls.Store(0)
	itEarly := set.Iterate(ctx, 2)
	if !itEarly.Next() || itEarly.Item().EquipID != "EQ-1" {
		t.Fatalf("expected first item EQ-1, got %+v err=%v", itEarly.Item(), itEarly.Err())
	}
	if calls.Load() != 1 {
		t.Fatalf("lazy iterator should only fetch 1 page before break, got %d", calls.Load())
	}

	// 3. Context cancellation mid-iteration
	cancelCtx, cancel := context.WithCancel(ctx)
	itCancel := set.Iterate(cancelCtx, 2)
	if !itCancel.Next() || !itCancel.Next() {
		t.Fatalf("expected first 2 items from page 1")
	}
	cancel()
	if itCancel.Next() {
		t.Fatal("expected Next() to return false after context cancel")
	}
	if !errors.Is(itCancel.Err(), context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", itCancel.Err())
	}

	// 4. Get(ctx, pk) found and 404 NotFound
	found, err := set.Get(ctx, "EQ-3")
	if err != nil || found.EquipID != "EQ-3" {
		t.Fatalf("Get(EQ-3) failed: found=%+v err=%v", found, err)
	}
	_, err = set.Get(ctx, "EQ-999")
	if !IsNotFound(err) {
		t.Fatalf("expected IsNotFound for EQ-999, got %v", err)
	}
}

func TestSearchAroundAndEmptyShortCircuit(t *testing.T) {
	type equipment struct {
		EquipID string `json:"equip_id"`
	}
	type workOrder struct {
		WoID     string `json:"wo_id"`
		Severity string `json:"severity"`
	}

	var queryCount atomic.Int32
	var lastTargetBody map[string]any
	mode := "linked"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queryCount.Add(1)
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = decodeJSONWithNumber(raw, &body)
		w.Header().Set("Content-Type", "application/json")

		if body["objectName"] == "tck_equipment" {
			if mode == "empty" {
				_, _ = w.Write([]byte(`{"code":200,"data":{"records":[{"equip_id":"EQ-9","equipment_work_orders":[]}],"page":{"total":1,"current":1,"size":200}}}`))
				return
			}
			// Return duplicate WO-1001 across two equipments + unique WO-1002
			_, _ = w.Write([]byte(`{"code":200,"data":{"records":[
				{"equip_id":"EQ-1","equipment_work_orders":[{"wo_id":"WO-1001"},{"wo_id":"WO-1002"}]},
				{"equip_id":"EQ-2","equipment_work_orders":[{"wo_id":"WO-1001"}]}
			],"page":{"total":2,"current":1,"size":200}}}`))
			return
		}
		lastTargetBody = body
		_, _ = w.Write([]byte(`{"code":200,"data":{"records":[{"wo_id":"WO-1001","severity":"HIGH"},{"wo_id":"WO-1002","severity":"LOW"}],"page":{"total":2,"current":1,"size":20}}}`))
	}))
	defer srv.Close()

	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat"})

	// 1. Linked SearchAround deduplicates PKs and returns filterable *ObjectSet[workOrder]
	src := NewObjectSet[equipment](client, "tck_equipment").Where(Eq("status", "FAULT"))
	woSet, err := SearchAround[workOrder](ctx, src, "equipment_work_orders", "tck_work_order", "wo_id")
	if err != nil {
		t.Fatalf("SearchAround: %v", err)
	}
	page, err := woSet.Where(Eq("severity", "HIGH")).FetchPage(ctx)
	if err != nil || len(page.Records) != 2 {
		t.Fatalf("SearchAround target FetchPage failed: page=%+v err=%v", page, err)
	}
	filterJSON, _ := json.Marshal(lastTargetBody["filters"])
	if !strings.Contains(string(filterJSON), `"operator":"IN","propertyApiName":"wo_id","value":["WO-1001","WO-1002"]`) {
		t.Fatalf("expected deduplicated IN filter on target ObjectSet, got %s", string(filterJSON))
	}

	// 2. Zero linked targets -> short-circuited empty ObjectSet makes ZERO HTTP calls!
	mode = "empty"
	queryCount.Store(0)
	emptySet, err := SearchAround[workOrder](ctx, src, "equipment_work_orders", "tck_work_order", "wo_id")
	if err != nil {
		t.Fatalf("SearchAround empty: %v", err)
	}
	if queryCount.Load() != 1 {
		t.Fatalf("expected 1 join query, got %d", queryCount.Load())
	}
	queryCount.Store(0)

	ep, err := emptySet.Where(Eq("severity", "HIGH")).FetchPage(ctx)
	if err != nil || len(ep.Records) != 0 || ep.Total != 0 {
		t.Fatalf("emptySet.FetchPage unexpected: %+v err=%v", ep, err)
	}
	all, err := emptySet.FetchAll(ctx)
	if err != nil || len(all) != 0 {
		t.Fatalf("emptySet.FetchAll unexpected: %+v err=%v", all, err)
	}
	cnt, err := emptySet.Count(ctx)
	if err != nil || cnt != 0 {
		t.Fatalf("emptySet.Count unexpected: %d err=%v", cnt, err)
	}
	it := emptySet.Iterate(ctx, 10)
	if it.Next() || it.Err() != nil {
		t.Fatalf("emptySet.Iterate should yield 0 items")
	}
	agg, err := Aggregate[map[string]any](ctx, emptySet, []string{"severity"}, nil)
	if err != nil || len(agg.Records) != 0 {
		t.Fatalf("emptySet Aggregate unexpected: %+v err=%v", agg, err)
	}
	nested, err := SearchAround[equipment](ctx, emptySet, "back_equip", "tck_equipment", "equip_id")
	if err != nil {
		t.Fatalf("nested SearchAround on emptySet: %v", err)
	}
	if _, err := nested.FetchPage(ctx); err != nil {
		t.Fatalf("nested.FetchPage: %v", err)
	}
	if queryCount.Load() != 0 {
		t.Fatalf("short-circuited empty ObjectSet must issue ZERO HTTP requests, got %d", queryCount.Load())
	}
}

func TestExecuteFunctionOnObjectSyncAndAsync(t *testing.T) {
	var paths []string
	var bodies []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, string(raw))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Trace-Id", "tr_obj_fn_1")
		if strings.HasSuffix(r.URL.Path, ":execute-async") {
			_, _ = w.Write([]byte(`{"code":200,"data":{"runId":"run_async_9","status":"RUNNING"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"runId":"run_obj_7","status":"SUCCEEDED","output":{"riskScore":0.9125,"level":"CRITICAL"}}}`))
	}))
	defer srv.Close()

	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat"})

	type riskParams struct {
		WindowHours int64 `json:"windowHours"`
	}
	type riskOut struct {
		RiskScore json.Number `json:"riskScore"`
		Level     string      `json:"level"`
	}

	// 1. Generic ExecuteFunctionOnObject
	typedRes, err := ExecuteFunctionOnObject[riskOut](ctx, client, "tck_equipment", "EQ-001", "calc_equipment_risk_score", riskParams{WindowHours: 48})
	if err != nil {
		t.Fatalf("ExecuteFunctionOnObject: %v", err)
	}
	if typedRes.RunID != "run_obj_7" || typedRes.Status != "SUCCEEDED" || typedRes.Output.Level != "CRITICAL" || typedRes.Output.RiskScore.String() != "0.9125" {
		t.Fatalf("unexpected typedRes: %+v", typedRes)
	}

	// 2. FunctionClient.ExecuteOnObject
	rawRes, err := client.Functions().ExecuteOnObject(ctx, "tck_equipment", "EQ-001", "calc_equipment_risk_score", nil)
	if err != nil {
		t.Fatalf("ExecuteOnObject: %v", err)
	}
	if rawRes.Output["level"] != "CRITICAL" {
		t.Fatalf("unexpected rawRes: %+v", rawRes)
	}

	// 3. FunctionClient.ExecuteOnObjectAsync
	asyncRes, err := client.Functions().ExecuteOnObjectAsync(ctx, "tck_equipment", "EQ-001", "calc_equipment_risk_score", map[string]any{"windowHours": 72})
	if err != nil {
		t.Fatalf("ExecuteOnObjectAsync: %v", err)
	}
	if asyncRes.RunID != "run_async_9" || asyncRes.Status != "RUNNING" {
		t.Fatalf("unexpected asyncRes: %+v", asyncRes)
	}

	wantPaths := []string{
		"/api/v1/ontology/objects/tck_equipment/instances/EQ-001/functions/calc_equipment_risk_score:execute",
		"/api/v1/ontology/objects/tck_equipment/instances/EQ-001/functions/calc_equipment_risk_score:execute",
		"/api/v1/ontology/objects/tck_equipment/instances/EQ-001/functions/calc_equipment_risk_score:execute-async",
	}
	for i, want := range wantPaths {
		if paths[i] != want {
			t.Fatalf("call[%d] path = %q, want %q", i, paths[i], want)
		}
	}
	if bodies[0] != `{"windowHours":48}` || bodies[1] != `{}` {
		t.Fatalf("unexpected bodies: %+v", bodies)
	}
}

func TestSafeRetry429RetryAfterUnsafePostNoRetryAndCancel(t *testing.T) {
	ctx := context.Background()

	// 1. Safe GET retries on 429 honoring Retry-After and succeeds on 3rd attempt
	var getAttempts atomic.Int32
	var postUnsafeAttempts atomic.Int32
	var postIdemAttempts atomic.Int32
	var queryAttempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/ontology/value-types":
			n := getAttempts.Add(1)
			if n == 1 {
				w.Header().Set("Retry-After", "2")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"code":"RATE_LIMITED","message":"slow down"}`))
				return
			}
			if n == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"code":"UNAVAILABLE","message":"restarting"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":200,"data":[{"name":"sys.currency_cny"}]}`))
		case "/api/v1/ontology/query":
			n := queryAttempts.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"code":"BAD_GATEWAY","message":"upstream reset"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"records":[],"page":{"total":0,"current":1,"size":20}}}`))
		case "/api/v1/ontology/objects/tck_equipment":
			if r.Header.Get("Idempotency-Key") != "" {
				n := postIdemAttempts.Add(1)
				if n == 1 {
					w.WriteHeader(http.StatusGatewayTimeout)
					_, _ = w.Write([]byte(`{"code":"TIMEOUT","message":"try again"}`))
					return
				}
				_, _ = w.Write([]byte(`{"code":200,"data":{"affectedRows":1,"snapshot":{"equip_id":"EQ-IDEM"}}}`))
				return
			}
			postUnsafeAttempts.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"UNAVAILABLE","message":"unsafe post"}`))
		}
	}))
	defer srv.Close()

	var recordedSleeps []time.Duration
	client, err := NewClient(Config{
		BaseURL: srv.URL,
		Token:   "pat",
		Retry: &RetryConfig{
			MaxRetries:    2,
			BaseDelay:     100 * time.Millisecond,
			MaxDelay:      5 * time.Second,
			DisableJitter: true,
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.sleepFn = func(_ context.Context, d time.Duration) error {
		recordedSleeps = append(recordedSleeps, d)
		return nil
	}

	vts, err := client.ListValueTypes(ctx)
	if err != nil || len(vts) != 1 {
		t.Fatalf("ListValueTypes retry failed: vts=%+v err=%v", vts, err)
	}
	if getAttempts.Load() != 3 {
		t.Fatalf("expected 3 GET attempts, got %d", getAttempts.Load())
	}
	if len(recordedSleeps) != 2 || recordedSleeps[0] != 2*time.Second || recordedSleeps[1] != 200*time.Millisecond {
		t.Fatalf("expected sleeps [2s (Retry-After), 200ms (2x base)], got %+v", recordedSleeps)
	}

	// 2. Read-only POST /api/v1/ontology/query retries on 502
	if _, err := NewObjectSet[map[string]any](client, "tck_equipment").FetchPage(ctx); err != nil {
		t.Fatalf("read-only POST /query should retry: %v", err)
	}
	if queryAttempts.Load() != 2 {
		t.Fatalf("expected 2 /query attempts, got %d", queryAttempts.Load())
	}

	// 3. Unsafe POST without Idempotency-Key MUST NOT retry on 503
	_, err = NewObjectSet[map[string]any](client, "tck_equipment").Create(ctx, map[string]any{"equip_id": "EQ-UNSAFE"})
	if err == nil {
		t.Fatal("expected error for unsafe POST 503")
	}
	if postUnsafeAttempts.Load() != 1 {
		t.Fatalf("unsafe POST without Idempotency-Key must NOT retry, got %d attempts", postUnsafeAttempts.Load())
	}

	// 4. POST WITH Idempotency-Key DOES retry safely on 504
	res, err := NewObjectSet[map[string]any](client, "tck_equipment").Create(
		ctx,
		map[string]any{"equip_id": "EQ-IDEM"},
		WithMutationIdempotencyKey("idem-create-1"),
	)
	if err != nil || res.AffectedRows != 1 {
		t.Fatalf("idempotent POST should retry and succeed: res=%+v err=%v", res, err)
	}
	if postIdemAttempts.Load() != 2 {
		t.Fatalf("expected 2 idempotent POST attempts, got %d", postIdemAttempts.Load())
	}

	// 5. DisableRetry / MaxRetries < 0 disables all retries
	getAttempts.Store(0)
	noRetryClient, _ := NewClient(Config{BaseURL: srv.URL, Token: "pat", DisableRetry: true})
	if _, err := noRetryClient.ListValueTypes(ctx); err == nil {
		t.Fatal("expected 429 error with DisableRetry=true")
	}
	if getAttempts.Load() != 1 {
		t.Fatalf("DisableRetry=true should make 1 attempt, got %d", getAttempts.Load())
	}

	// 6. Real sleepWithContext respects ctx.Done() immediately during backoff
	getAttempts.Store(0)
	slowRetryClient, _ := NewClient(Config{
		BaseURL: srv.URL,
		Token:   "pat",
		Retry: &RetryConfig{
			MaxRetries:    2,
			BaseDelay:     5 * time.Second,
			MaxDelay:      10 * time.Second,
			DisableJitter: true,
		},
	})
	cancelCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = slowRetryClient.ListValueTypes(cancelCtx)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded during backoff sleep, got %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("backoff sleep did not respect ctx.Done() promptly: took %v", elapsed)
	}
}

func TestRequestObserverAndW3CTraceparent(t *testing.T) {
	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	const wantTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"

	genTP := GenerateTraceparent()
	if gotID := ExtractTraceIDFromTraceparent(genTP); len(gotID) != 32 {
		t.Fatalf("GenerateTraceparent produced invalid traceparent %q (traceID=%q)", genTP, gotID)
	}

	var gotTPHeader, gotTraceIDHeader string
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTPHeader = r.Header.Get("traceparent")
		gotTraceIDHeader = r.Header.Get("X-Trace-Id")
		w.Header().Set("Content-Type", "application/json")
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"TEMP","message":"busy"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"data":[]}`))
	}))
	defer srv.Close()

	var (
		mu      sync.Mutex
		reqEvs  []RequestEvent
		respEvs []ResponseEvent
		errEvs  []ErrorEvent
	)

	client, err := NewClient(Config{
		BaseURL: srv.URL,
		Token:   "pat",
		Retry:   &RetryConfig{MaxRetries: 1, BaseDelay: time.Millisecond, DisableJitter: true},
		TraceparentProvider: func(_ context.Context) string {
			return tp
		},
		Observer: &RequestObserver{
			OnRequest: func(_ context.Context, ev RequestEvent) {
				mu.Lock()
				reqEvs = append(reqEvs, ev)
				mu.Unlock()
			},
			OnResponse: func(_ context.Context, ev ResponseEvent) {
				mu.Lock()
				respEvs = append(respEvs, ev)
				mu.Unlock()
			},
			OnError: func(_ context.Context, ev ErrorEvent) {
				mu.Lock()
				errEvs = append(errEvs, ev)
				mu.Unlock()
			},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	if _, err := client.ListValueTypes(context.Background()); err != nil {
		t.Fatalf("ListValueTypes: %v", err)
	}

	if gotTPHeader != tp || gotTraceIDHeader != wantTraceID {
		t.Fatalf("traceparent/X-Trace-Id headers mismatch: tp=%q traceId=%q", gotTPHeader, gotTraceIDHeader)
	}
	if len(reqEvs) != 2 || len(respEvs) != 2 || len(errEvs) != 1 {
		t.Fatalf("observer event counts mismatch: req=%d resp=%d err=%d", len(reqEvs), len(respEvs), len(errEvs))
	}
	if reqEvs[0].Attempt != 0 || reqEvs[1].Attempt != 1 || reqEvs[0].TraceID != wantTraceID {
		t.Fatalf("unexpected request events: %+v", reqEvs)
	}
	if !errEvs[0].WillRetry || errEvs[0].StatusCode != 503 {
		t.Fatalf("unexpected error event: %+v", errEvs[0])
	}
	if respEvs[1].StatusCode != 200 || respEvs[1].Traceparent != tp {
		t.Fatalf("unexpected response event: %+v", respEvs[1])
	}
}

func TestNewClientFromLookupAndVerifySchema(t *testing.T) {
	// 1. Missing BaseURL returns error
	if _, err := NewClientFromLookup(func(string) string { return "" }); err == nil {
		t.Fatal("expected error when LOAMBASE_BASE_URL is missing")
	}

	// 2. PAT mode + env vars + option override
	env := map[string]string{
		"LOAMBASE_BASE_URL":     "https://api.example.com/",
		"LOAMBASE_TOKEN":        "pat-from-env",
		"LOAMBASE_WORKSPACE_ID": "ws_env",
		"LOAMBASE_TENANT_ID":    "tenant_env",
		"LOAMBASE_TIMEOUT_MS":   "15000",
		"LOAMBASE_MAX_RETRIES":  "3",
	}
	c, err := NewClientFromLookup(func(k string) string { return env[k] }, func(cfg *Config) {
		cfg.TenantID = "tenant_override"
	})
	if err != nil {
		t.Fatalf("NewClientFromLookup PAT: %v", err)
	}
	if c.BaseURL() != "https://api.example.com" || c.WorkspaceID() != "ws_env" || c.TenantID() != "tenant_override" {
		t.Fatalf("unexpected client config: base=%q ws=%q tenant=%q", c.BaseURL(), c.WorkspaceID(), c.TenantID())
	}
	if c.retry.maxRetries != 3 {
		t.Fatalf("expected maxRetries=3, got %d", c.retry.maxRetries)
	}

	// 3. OAuth2 Service Principal mode via LOAMBASE_CLIENT_ID / LOAMBASE_CLIENT_SECRET + VerifySchema
	fx := loadTCKFixtures(t)
	var oauthCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/iam/oauth/token":
			oauthCalls.Add(1)
			if !strings.Contains(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"sp-tok-1","token_type":"Bearer","expires_in":300}`))
		case "/api/v1/ontology/sdk/schema":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": fx.schema})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	spEnv := map[string]string{
		"LOAMBASE_BASE_URL":      srv.URL,
		"LOAMBASE_CLIENT_ID":     "cid-1",
		"LOAMBASE_CLIENT_SECRET": "csec-1",
		"LOAMBASE_WORKSPACE_ID":  "ws_tck_standard",
	}
	spClient, err := NewClientFromLookup(func(k string) string { return spEnv[k] })
	if err != nil {
		t.Fatalf("NewClientFromLookup OAuth: %v", err)
	}

	fp := ComputeSchemaFingerprint(fx.schema)
	if len(fp) != 12 {
		t.Fatalf("expected 12-char hex fingerprint, got %q", fp)
	}

	// Matching fingerprint
	verOK, err := spClient.VerifySchema(context.Background(), fp)
	if err != nil {
		t.Fatalf("VerifySchema: %v", err)
	}
	if !verOK.Compatible || verOK.LiveFingerprint != fp || verOK.ObjectCount != 2 || verOK.FunctionCount != 2 {
		t.Fatalf("unexpected VerifySchema match result: %+v", verOK)
	}
	if oauthCalls.Load() != 1 {
		t.Fatalf("expected 1 OAuth token call, got %d", oauthCalls.Load())
	}

	// Mismatched fingerprint (drift detected)
	verDrift, err := spClient.VerifySchema(context.Background(), "000000000000")
	if err != nil {
		t.Fatalf("VerifySchema drift: %v", err)
	}
	if verDrift.Compatible || verDrift.LiveFingerprint != fp || verDrift.ExpectedFingerprint != "000000000000" {
		t.Fatalf("unexpected VerifySchema drift result: %+v", verDrift)
	}
}

func TestRemoteFunctionHTTPHandlerAndHMACVerification(t *testing.T) {
	const secret = "whsec_loambase_test_secret"

	type scoreIn struct {
		WindowHours int64       `json:"windowHours"`
		Threshold   json.Number `json:"threshold"`
	}
	type scoreOut struct {
		Score   float64 `json:"score"`
		EquipID string  `json:"equipId"`
	}

	var gotCtx RemoteFunctionContext
	var gotIn scoreIn
	handler := NewFunctionHTTPHandler[scoreIn, scoreOut](secret, func(_ context.Context, in scoreIn, fnCtx RemoteFunctionContext) (scoreOut, error) {
		gotIn = in
		gotCtx = fnCtx
		if in.WindowHours < 0 {
			return scoreOut{}, &Error{StatusCode: http.StatusUnprocessableEntity, Code: "INVALID_WINDOW", Message: "windowHours must be >= 0"}
		}
		return scoreOut{Score: 0.92, EquipID: fnCtx.PrimaryKey}, nil
	})

	body := []byte(`{"apiName":"calc_equipment_risk_score","input":{"windowHours":24,"threshold":12345.6789},"_ontologyContext":{"objectName":"tck_equipment","primaryKey":"EQ-001"}}`)
	ts := "1735689600"
	validSig := SignRemoteFunctionRequest(secret, ts, body)

	// Direct signature verifier unit checks
	if !VerifyRemoteFunctionSignature(secret, ts, validSig, body) {
		t.Fatal("valid HMAC signature rejected")
	}
	if VerifyRemoteFunctionSignature("wrong-secret", ts, validSig, body) {
		t.Fatal("wrong secret should fail verification")
	}
	if VerifyRemoteFunctionSignature(secret, ts, validSig, []byte(`{"tampered":true}`)) {
		t.Fatal("tampered body should fail verification")
	}
	if VerifyRemoteFunctionSignature(secret, "1735689601", validSig, body) {
		t.Fatal("wrong timestamp should fail verification")
	}
	if VerifyRemoteFunctionSignature(secret, ts, "md5=deadbeef", body) || VerifyRemoteFunctionSignature("", ts, validSig, body) {
		t.Fatal("malformed prefix or empty secret should fail")
	}

	// 1. Valid signed HTTP request
	req := httptest.NewRequest(http.MethodPost, "/fn/risk", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-LoamBase-Timestamp", ts)
	req.Header.Set("X-LoamBase-Signature", validSig)
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotIn.WindowHours != 24 || gotIn.Threshold.String() != "12345.6789" {
		t.Fatalf("input decoding mismatch (UseNumber): %+v", gotIn)
	}
	if gotCtx.APIName != "calc_equipment_risk_score" || gotCtx.ObjectName != "tck_equipment" ||
		gotCtx.PrimaryKey != "EQ-001" || gotCtx.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" ||
		gotCtx.Traceparent != "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01" {
		t.Fatalf("unexpected RemoteFunctionContext: %+v", gotCtx)
	}
	var respMap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &respMap); err != nil {
		t.Fatalf("decode response JSON: %v", err)
	}
	if respMap["success"] != true {
		t.Fatalf("expected success=true, got %+v", respMap)
	}
	resultJSON := respMap["resultJson"].(map[string]any)
	if resultJSON["equipId"] != "EQ-001" || resultJSON["score"] != 0.92 {
		t.Fatalf("unexpected resultJson: %+v", resultJSON)
	}

	// 2. Invalid signature -> 401
	badReq := httptest.NewRequest(http.MethodPost, "/fn/risk", bytes.NewReader(body))
	badReq.Header.Set("X-LoamBase-Timestamp", ts)
	badReq.Header.Set("X-LoamBase-Signature", "sha256=0000000000000000000000000000000000000000000000000000000000000000")
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid signature, got %d", badRec.Code)
	}

	// 3. Missing signature -> 401
	missingReq := httptest.NewRequest(http.MethodPost, "/fn/risk", bytes.NewReader(body))
	missingRec := httptest.NewRecorder()
	handler.ServeHTTP(missingRec, missingReq)
	if missingRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing signature, got %d", missingRec.Code)
	}

	// 4. Handler error propagates status code and success=false
	errBody := []byte(`{"apiName":"calc_equipment_risk_score","input":{"windowHours":-1}}`)
	errReq := httptest.NewRequest(http.MethodPost, "/fn/risk", bytes.NewReader(errBody))
	errReq.Header.Set("X-LoamBase-Timestamp", ts)
	errReq.Header.Set("X-LoamBase-Signature", SignRemoteFunctionRequest(secret, ts, errBody))
	errRec := httptest.NewRecorder()
	handler.ServeHTTP(errRec, errReq)
	if errRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for *Error return, got %d: %s", errRec.Code, errRec.Body.String())
	}

	// 5. Method not allowed -> 405
	getReq := httptest.NewRequest(http.MethodGet, "/fn/risk", nil)
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d", getRec.Code)
	}

	// 6. Empty secret allows unsigned local dev calls
	unsignedHandler := NewFunctionHTTPHandler[scoreIn, scoreOut]("", func(_ context.Context, in scoreIn, _ RemoteFunctionContext) (scoreOut, error) {
		return scoreOut{Score: float64(in.WindowHours)}, nil
	})
	uReq := httptest.NewRequest(http.MethodPost, "/fn/dev", bytes.NewReader([]byte(`{"input":{"windowHours":12}}`)))
	uRec := httptest.NewRecorder()
	unsignedHandler.ServeHTTP(uRec, uReq)
	if uRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for unsigned dev handler, got %d: %s", uRec.Code, uRec.Body.String())
	}
}
