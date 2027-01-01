package osdk

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type tckFixtures struct {
	schema      map[string]any
	queryCases  map[string]any
	actionCases map[string]any
	errCases    map[string]any
}

func loadTCKFixtures(t *testing.T) tckFixtures {
	t.Helper()
	candidates := []string{
		filepath.Join("..", "..", "tck", "fixtures"),
		filepath.Join("tck", "fixtures"),
	}
	dir := candidates[0]
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "schema.json")); err == nil {
			dir = c
			break
		}
	}
	load := func(name string) map[string]any {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read fixture %s: %v", name, err)
		}
		var out map[string]any
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil {
			t.Fatalf("parse fixture %s: %v", name, err)
		}
		return out
	}
	return tckFixtures{
		schema:      load("schema.json"),
		queryCases:  load("query-cases.json"),
		actionCases: load("action-cases.json"),
		errCases:    load("error-and-masking-cases.json"),
	}
}

type recordedRequest struct {
	Method  string
	Path    string
	Headers http.Header
	Body    map[string]any
	RawBody string
}

type tckMockServer struct {
	server     *httptest.Server
	fixtures   tckFixtures
	oauthCalls atomic.Int32

	mu       sync.Mutex
	requests []recordedRequest
}

func newTCKMockServer(t *testing.T) *tckMockServer {
	t.Helper()
	fx := loadTCKFixtures(t)
	ms := &tckMockServer{fixtures: fx}

	writeJSON := func(w http.ResponseWriter, status int, payload any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(payload)
	}

	ms.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var bodyMap map[string]any
		var rawBody string
		if r.Body != nil {
			var buf strings.Builder
			tmp := make([]byte, 4096)
			for {
				n, err := r.Body.Read(tmp)
				if n > 0 {
					buf.Write(tmp[:n])
				}
				if err != nil {
					break
				}
			}
			rawBody = buf.String()
			if strings.TrimSpace(rawBody) != "" && strings.HasPrefix(strings.TrimSpace(rawBody), "{") {
				dec := json.NewDecoder(strings.NewReader(rawBody))
				dec.UseNumber()
				_ = dec.Decode(&bodyMap)
			}
		}

		ms.mu.Lock()
		ms.requests = append(ms.requests, recordedRequest{
			Method:  r.Method,
			Path:    r.URL.Path,
			Headers: r.Header.Clone(),
			Body:    bodyMap,
			RawBody: rawBody,
		})
		ms.mu.Unlock()

		// OAuth2 client_credentials endpoint (no Bearer token required)
		if r.Method == http.MethodPost && r.URL.Path == "/oauth/token" {
			callNum := ms.oauthCalls.Add(1)
			writeJSON(w, http.StatusOK, map[string]any{
				"access_token": "sp-access-token-" + string(rune('0'+callNum)),
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
			return
		}

		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") || auth == "Bearer " || auth == "Bearer invalid" {
			unauth := fx.errCases["unauthorized"].(map[string]any)
			writeJSON(w, http.StatusUnauthorized, unauth["body"])
			return
		}
		tok := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		if tok == "tenant-b-token" {
			forb := fx.errCases["forbiddenCrossTenant"].(map[string]any)
			writeJSON(w, http.StatusForbidden, forb["body"])
			return
		}

		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v1/ontology/sdk/schema" || r.URL.Path == "/api/v1/ontology/schema"):
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": fx.schema})
			return

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ontology/value-types":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": []map[string]any{
					{"name": "sys.currency_cny", "unit": "CNY"},
					{"name": "sys.percent_0_100", "unit": "%"},
					{"name": "sys.temperature_c", "unit": "°C"},
					{"name": "sys.phone_cn", "unit": ""},
				},
			})
			return

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ontology/query":
			if tok == "member-token" {
				writeJSON(w, http.StatusOK, fx.errCases["maskedMemberQueryResponse"])
				return
			}
			if aggs, ok := bodyMap["aggregations"].([]any); ok && len(aggs) > 0 {
				writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": fx.queryCases["aggregateResponse"]})
				return
			}
			if aggs, ok := bodyMap["aggregates"].([]any); ok && len(aggs) > 0 {
				writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": fx.queryCases["aggregateResponse"]})
				return
			}

			rawRecs := fx.queryCases["records"].([]any)
			recs := make([]map[string]any, 0, len(rawRecs))
			for _, item := range rawRecs {
				recs = append(recs, item.(map[string]any))
			}

			if pk, ok := bodyMap["primaryKeyValue"].(string); ok && pk != "" {
				filtered := make([]map[string]any, 0, 1)
				for _, rec := range recs {
					if rec["equip_id"] == pk {
						filtered = append(filtered, rec)
					}
				}
				recs = filtered
			}

			if filters, ok := bodyMap["filters"].(map[string]any); ok {
				filtered := make([]map[string]any, 0, len(recs))
				for _, rec := range recs {
					if evalMockFilter(rec, filters) {
						filtered = append(filtered, rec)
					}
				}
				recs = filtered
			}

			total := len(recs)
			size := 20
			current := 1
			if page, ok := bodyMap["page"].(map[string]any); ok {
				if s, ok := page["size"].(json.Number); ok {
					if n, err := s.Int64(); err == nil {
						size = int(n)
					}
				}
				if c, ok := page["current"].(json.Number); ok {
					if n, err := c.Int64(); err == nil && n > 0 {
						current = int(n)
					}
				}
			}
			start := (current - 1) * size
			var paged []map[string]any
			if size == 0 || start >= len(recs) {
				paged = []map[string]any{}
			} else {
				end := start + size
				if end > len(recs) {
					end = len(recs)
				}
				paged = recs[start:end]
			}

			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"records":          paged,
					"page":             map[string]any{"total": total, "current": current, "size": size},
					"maskedProperties": map[string]string{},
				},
			})
			return

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/view-runtime/dashboard/query":
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": fx.queryCases["derivedMetricResponse"]})
			return

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/ontology/objects/") && strings.HasSuffix(r.URL.Path, ":query") && strings.Contains(r.URL.Path, "/timeseries/"):
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": fx.queryCases["timeSeriesResponse"]})
			return

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/actions/objects/"):
			if input, ok := bodyMap["input"].(map[string]any); ok {
				if fc, ok := input["forceConflict"].(bool); ok && fc {
					conf := fx.errCases["conflict"].(map[string]any)
					writeJSON(w, http.StatusConflict, conf["body"])
					return
				}
			}
			switch {
			case strings.HasSuffix(r.URL.Path, "/validate"):
				writeJSON(w, http.StatusOK, fx.actionCases["validateResponse"])
			case strings.HasSuffix(r.URL.Path, "/dry-run"):
				writeJSON(w, http.StatusOK, fx.actionCases["dryRunResponse"])
			case strings.HasSuffix(r.URL.Path, "/stage"):
				writeJSON(w, http.StatusOK, fx.actionCases["stageResponse"])
			case strings.HasSuffix(r.URL.Path, "/run"):
				writeJSON(w, http.StatusOK, fx.actionCases["executeResponse"])
			default:
				writeJSON(w, http.StatusNotFound, map[string]any{"code": "NOT_FOUND", "message": "unknown action phase"})
			}
			return

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/actions/runs/") && strings.HasSuffix(r.URL.Path, "/commit"):
			writeJSON(w, http.StatusOK, fx.actionCases["commitResponse"])
			return

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/actions/runs/") && strings.HasSuffix(r.URL.Path, "/rollback"):
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"action_run_id": "run_stage_001",
					"status":        "ROLLED_BACK",
					"trace_id":      "tr_tck_rb_001",
				},
			})
			return

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/functions/") && strings.HasSuffix(r.URL.Path, "/execute"):
			if forceErr, ok := bodyMap["forceError"].(bool); ok && forceErr {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
					"code":    "FUNCTION_EXECUTION_FAILED",
					"message": "Invalid equipment windowHours",
					"traceId": "tr_tck_fn_err_422",
					"details": map[string]any{"field": "windowHours"},
				})
				return
			}
			writeJSON(w, http.StatusOK, fx.actionCases["functionResponse"])
			return

		default:
			writeJSON(w, http.StatusNotFound, map[string]any{
				"code":    "NOT_FOUND",
				"message": "unhandled path " + r.URL.Path,
				"traceId": "tr_tck_404",
			})
		}
	}))
	t.Cleanup(ms.server.Close)
	return ms
}

func (m *tckMockServer) lastRequest(t *testing.T) recordedRequest {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.requests) == 0 {
		t.Fatal("no requests recorded")
	}
	return m.requests[len(m.requests)-1]
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	default:
		return 0, false
	}
}

func evalMockFilter(rec map[string]any, cond map[string]any) bool {
	if children, ok := cond["conditions"].([]any); ok {
		logic := strings.ToUpper(stringVal(cond["logicOperator"]))
		if logic == "" {
			logic = "AND"
		}
		switch logic {
		case "OR":
			for _, ch := range children {
				if evalMockFilter(rec, ch.(map[string]any)) {
					return true
				}
			}
			return false
		case "NOT":
			for _, ch := range children {
				if !evalMockFilter(rec, ch.(map[string]any)) {
					return true
				}
			}
			return false
		default:
			for _, ch := range children {
				if !evalMockFilter(rec, ch.(map[string]any)) {
					return false
				}
			}
			return true
		}
	}
	field := stringVal(cond["propertyApiName"])
	op := strings.ToUpper(stringVal(cond["operator"]))
	actual := rec[field]
	expected := cond["value"]
	switch op {
	case "EQUALS":
		return stringVal(actual) == stringVal(expected)
	case "NOT_EQUALS":
		return stringVal(actual) != stringVal(expected)
	case "GREATER_THAN":
		a, okA := toFloat(actual)
		b, okB := toFloat(expected)
		return okA && okB && a > b
	case "GREATER_OR_EQUALS":
		a, okA := toFloat(actual)
		b, okB := toFloat(expected)
		return okA && okB && a >= b
	case "LESS_THAN":
		a, okA := toFloat(actual)
		b, okB := toFloat(expected)
		return okA && okB && a < b
	case "LESS_OR_EQUALS":
		a, okA := toFloat(actual)
		b, okB := toFloat(expected)
		return okA && okB && a <= b
	default:
		return true
	}
}

func stringVal(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	default:
		return ""
	}
}

// TCK-01: PAT & Service Principal Auth + X-Workspace-Id / X-Tenant-Id + 401/403 parsing.
func TestTCK01_AuthHeadersErrorsAndServicePrincipalCaching(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()

	client, err := NewClient(Config{
		BaseURL:        ms.server.URL,
		Token:          "pat-valid-token",
		WorkspaceID:    "ws_tck_standard",
		TenantID:       "tenant-1",
		DefaultHeaders: map[string]string{"X-Custom-Client": "go-tck"},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	schema, err := client.GetSchema(ctx)
	if err != nil {
		t.Fatalf("GetSchema: %v", err)
	}
	if schema["workspaceId"] != "ws_tck_standard" {
		t.Fatalf("unexpected workspaceId: %v", schema["workspaceId"])
	}
	req := ms.lastRequest(t)
	if req.Headers.Get("Authorization") != "Bearer pat-valid-token" {
		t.Fatalf("missing/wrong Authorization header: %q", req.Headers.Get("Authorization"))
	}
	if req.Headers.Get("X-Workspace-Id") != "ws_tck_standard" {
		t.Fatalf("missing/wrong X-Workspace-Id: %q", req.Headers.Get("X-Workspace-Id"))
	}
	if req.Headers.Get("X-Tenant-Id") != "tenant-1" {
		t.Fatalf("missing/wrong X-Tenant-Id: %q", req.Headers.Get("X-Tenant-Id"))
	}
	if req.Headers.Get("X-Custom-Client") != "go-tck" {
		t.Fatalf("missing DefaultHeaders: %q", req.Headers.Get("X-Custom-Client"))
	}

	vts, err := client.ListValueTypes(ctx)
	if err != nil {
		t.Fatalf("ListValueTypes: %v", err)
	}
	if len(vts) != 4 || vts[0].EffectiveName() != "sys.currency_cny" || vts[0].Unit != "CNY" {
		t.Fatalf("unexpected value types: %+v", vts)
	}

	// 401 Unauthorized
	unauthClient, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "invalid"})
	_, err = unauthClient.GetSchema(ctx)
	if !IsUnauthorized(err) {
		t.Fatalf("expected IsUnauthorized, got %v", err)
	}
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != "UNAUTHORIZED" || apiErr.TraceID != "tr_tck_401" || apiErr.StatusCode != 401 {
		t.Fatalf("unexpected 401 error fields: %+v", apiErr)
	}

	// 403 Cross-Tenant Forbidden
	forbClient, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "tenant-b-token"})
	_, err = forbClient.GetSchema(ctx)
	if !IsForbidden(err) {
		t.Fatalf("expected IsForbidden, got %v", err)
	}
	if !errors.As(err, &apiErr) || apiErr.Code != "CROSS_TENANT_FORBIDDEN" || apiErr.TraceID != "tr_tck_403" || apiErr.StatusCode != 403 {
		t.Fatalf("unexpected 403 error fields: %+v", apiErr)
	}

	// ServicePrincipalTokenProvider concurrency-safe OAuth2 caching + expiry refresh
	nowMu := sync.Mutex{}
	currentTime := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	sp, err := NewServicePrincipalTokenProvider(ServicePrincipalConfig{
		TokenURL:     ms.server.URL + "/oauth/token",
		ClientID:     "sp-client-01",
		ClientSecret: "sp-secret-xyz",
		Scope:        "ontology:read",
		TenantID:     "tenant-1",
		RefreshSkew:  60 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewServicePrincipalTokenProvider: %v", err)
	}
	sp.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return currentTime
	}

	spClient, err := NewClient(Config{
		BaseURL:       ms.server.URL,
		TokenProvider: sp,
		WorkspaceID:   "ws_tck_standard",
		TenantID:      "tenant-1",
	})
	if err != nil {
		t.Fatalf("NewClient(SP): %v", err)
	}

	// Concurrent token fetches should trigger only ONE /oauth/token request.
	var wg sync.WaitGroup
	const workers = 12
	tokens := make([]string, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tokens[idx], errs[idx] = sp.Token(ctx)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d error: %v", i, errs[i])
		}
		if tokens[i] != "sp-access-token-1" {
			t.Fatalf("worker %d got token %q, want sp-access-token-1", i, tokens[i])
		}
	}
	if got := ms.oauthCalls.Load(); got != 1 {
		t.Fatalf("expected 1 cached oauth call, got %d", got)
	}

	// Use the cached token in an actual API call.
	if _, err := spClient.ListValueTypes(ctx); err != nil {
		t.Fatalf("spClient.ListValueTypes: %v", err)
	}
	if got := ms.lastRequest(t).Headers.Get("Authorization"); got != "Bearer sp-access-token-1" {
		t.Fatalf("expected SP bearer token, got %q", got)
	}

	// Advance clock past (3600s - 60s skew) -> should refresh automatically.
	nowMu.Lock()
	currentTime = currentTime.Add(3550 * time.Second)
	nowMu.Unlock()

	refreshed, err := sp.Token(ctx)
	if err != nil {
		t.Fatalf("sp.Token refresh: %v", err)
	}
	if refreshed != "sp-access-token-2" || ms.oauthCalls.Load() != 2 {
		t.Fatalf("expected refreshed token sp-access-token-2 with 2 calls, got %q (calls=%d)", refreshed, ms.oauthCalls.Load())
	}
}

// TCK-02: 16 physical types deserialization including json.Number / high-precision decimal / int64 / time.Time.
func TestTCK02_All16PhysicalTypesDeserialization(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()

	type tckEquipment struct {
		EquipID          string         `json:"equip_id"`
		EquipName        string         `json:"equip_name"`
		NotesRich        string         `json:"notes_rich"`
		Status           string         `json:"status"`
		LineNo           int32          `json:"line_no"`
		CycleCount       int64          `json:"cycle_count"`
		OeePct           float64        `json:"oee_pct"`
		UnitCostCny      json.Number    `json:"unit_cost_cny"`
		IsCritical       bool           `json:"is_critical"`
		CommissionedDate string         `json:"commissioned_date"`
		LastHeartbeatAt  time.Time      `json:"last_heartbeat_at"`
		Tags             []string       `json:"tags"`
		SpecPayload      map[string]any `json:"spec_payload"`
		LocationPoint    map[string]any `json:"location_point"`
		SafetyZone       map[string]any `json:"safety_zone"`
		ManualDoc        string         `json:"manual_doc"`
		InspectionPhotos []string       `json:"inspection_photos"`
		OwnerPhone       string         `json:"owner_phone"`
	}

	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok", WorkspaceID: "ws_tck_standard"})
	page, err := NewObjectSet[tckEquipment](client, "tck_equipment").FetchPage(ctx)
	if err != nil {
		t.Fatalf("FetchPage: %v", err)
	}
	if len(page.Records) != 2 || page.Total != 2 {
		t.Fatalf("expected 2 records, got len=%d total=%d", len(page.Records), page.Total)
	}

	eq := page.Records[0]
	if eq.EquipID != "EQ-001" || eq.Status != "RUNNING" || eq.LineNo != 1 {
		t.Fatalf("unexpected basic fields: %+v", eq)
	}
	if eq.CycleCount != 900719925474001 {
		t.Fatalf("int64 precision lost: got %d, want 900719925474001", eq.CycleCount)
	}
	if eq.OeePct != 88.5 {
		t.Fatalf("unexpected oee_pct: %v", eq.OeePct)
	}
	if eq.UnitCostCny.String() != "1250000.75" {
		t.Fatalf("decimal precision/string mismatch: got %q, want %q", eq.UnitCostCny.String(), "1250000.75")
	}
	if !eq.IsCritical || eq.CommissionedDate != "2024-03-15" {
		t.Fatalf("unexpected bool/date: critical=%v date=%q", eq.IsCritical, eq.CommissionedDate)
	}
	wantHB := time.Date(2026, 12, 30, 8, 30, 0, 0, time.UTC)
	if !eq.LastHeartbeatAt.Equal(wantHB) {
		t.Fatalf("timestamp mismatch: got %v, want %v", eq.LastHeartbeatAt, wantHB)
	}
	if !reflect.DeepEqual(eq.Tags, []string{"bottleneck", "cnc-5axis"}) {
		t.Fatalf("unexpected tags: %+v", eq.Tags)
	}
	if eq.SpecPayload["vendor"] != "Shenyang-CNC" {
		t.Fatalf("unexpected spec_payload: %+v", eq.SpecPayload)
	}
	if eq.LocationPoint["type"] != "Point" || eq.SafetyZone["type"] != "Polygon" {
		t.Fatalf("unexpected geo fields: point=%+v zone=%+v", eq.LocationPoint, eq.SafetyZone)
	}
	if eq.ManualDoc != "media_doc_001" || len(eq.InspectionPhotos) != 2 {
		t.Fatalf("unexpected media fields: doc=%q photos=%+v", eq.ManualDoc, eq.InspectionPhotos)
	}
}

// TCK-03: Filter AST exact wire JSON equality, Sort, Pagination, FetchAll, Count, Aggregate.
func TestTCK03_FilterASTSortPaginationAndAggregate(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()

	// 1. Exact Filter AST JSON wire equality against query-cases.json expectedFilterWire
	expr := And(
		Eq("status", "RUNNING"),
		Gte("oee_pct", 80),
	)
	gotBytes, err := json.Marshal(expr)
	if err != nil {
		t.Fatalf("marshal FilterExpr: %v", err)
	}
	wantBytes, err := json.Marshal(ms.fixtures.queryCases["expectedFilterWire"])
	if err != nil {
		t.Fatalf("marshal expectedFilterWire: %v", err)
	}
	var gotObj, wantObj any
	_ = json.Unmarshal(gotBytes, &gotObj)
	_ = json.Unmarshal(wantBytes, &wantObj)
	if !reflect.DeepEqual(gotObj, wantObj) {
		t.Fatalf("FilterExpr wire mismatch:\ngot:  %s\nwant: %s", string(gotBytes), string(wantBytes))
	}

	// Verify all filter operators and zero-value preservation
	allOps := Or(
		Eq("zero_int", 0),
		Ne("flag", false),
		Gt("a", 1),
		Lt("b", 2),
		Lte("c", 3),
		In("status", []string{"RUNNING", "IDLE"}),
		Nin("status", []string{"FAULT"}),
		Contains("equip_name", "龙门"),
		StartsWith("equip_id", "EQ-"),
		EndsWith("equip_id", "001"),
		IsNull("deleted_at"),
		IsNotNull("equip_id"),
		Not(Eq("status", "FAULT")),
	)
	wire := allOps.ToWire()
	if wire["logicOperator"] != "OR" {
		t.Fatalf("expected OR group, got %v", wire["logicOperator"])
	}
	conds := wire["conditions"].([]map[string]any)
	if len(conds) != 13 {
		t.Fatalf("expected 13 conditions, got %d", len(conds))
	}
	if _, hasVal := conds[0]["value"]; !hasVal || conds[0]["value"] != 0 {
		t.Fatalf("zero int value must be serialized: %+v", conds[0])
	}
	if _, hasVal := conds[1]["value"]; !hasVal || conds[1]["value"] != false {
		t.Fatalf("false bool value must be serialized: %+v", conds[1])
	}
	if _, hasVal := conds[10]["value"]; hasVal || conds[10]["operator"] != "IS_NULL" {
		t.Fatalf("IS_NULL must omit value: %+v", conds[10])
	}
	if _, hasVal := conds[11]["value"]; hasVal || conds[11]["operator"] != "IS_NOT_NULL" {
		t.Fatalf("IS_NOT_NULL must omit value: %+v", conds[11])
	}

	// 2. Chained ObjectSet query (immutability + wire filter equality + sort + select + limit/offset)
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})
	base := NewObjectSet[map[string]any](client, "tck_equipment")
	filtered := base.
		Where(Eq("status", "RUNNING")).
		Where(Gte("oee_pct", 80)).
		OrderBy("oee_pct", "desc").
		Select("equip_id", "status", "oee_pct").
		Limit(10).
		Offset(0)

	page, err := filtered.FetchPage(ctx)
	if err != nil {
		t.Fatalf("filtered FetchPage: %v", err)
	}
	if len(page.Records) != 1 || page.Records[0]["equip_id"] != "EQ-001" {
		t.Fatalf("expected EQ-001 only, got %+v", page.Records)
	}
	// Confirm chained Where produced exact expectedFilterWire on the wire!
	sentFilterBytes, _ := json.Marshal(ms.lastRequest(t).Body["filters"])
	var sentFilterObj any
	_ = json.Unmarshal(sentFilterBytes, &sentFilterObj)
	if !reflect.DeepEqual(sentFilterObj, wantObj) {
		t.Fatalf("chained Where filter wire mismatch:\ngot:  %s\nwant: %s", string(sentFilterBytes), string(wantBytes))
	}

	// Immutability check: base ObjectSet must still return all 2 records!
	count, err := base.Count(ctx)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected base Count=2 (immutable), got %d", count)
	}

	// FetchAll across multiple pages (pageSize=1 -> 2 requests -> 2 records)
	all, err := base.Limit(1).FetchAll(ctx)
	if err != nil {
		t.Fatalf("FetchAll: %v", err)
	}
	if len(all) != 2 || all[0]["equip_id"] != "EQ-001" || all[1]["equip_id"] != "EQ-002" {
		t.Fatalf("unexpected FetchAll result: %+v", all)
	}

	// PrimaryKey lookup
	pkPage, err := base.PrimaryKey("EQ-002").FetchPage(ctx)
	if err != nil {
		t.Fatalf("PrimaryKey FetchPage: %v", err)
	}
	if len(pkPage.Records) != 1 || pkPage.Records[0]["equip_id"] != "EQ-002" {
		t.Fatalf("unexpected PrimaryKey result: %+v", pkPage.Records)
	}

	// Aggregate
	aggPage, err := base.Aggregate(ctx, []string{"status"}, []AggregateSpec{
		{PropertyAPIName: "unit_cost_cny", Operator: "SUM", Alias: "total_asset_value"},
		{PropertyAPIName: "equip_id", Operator: "COUNT", Alias: "equip_count"},
	})
	if err != nil {
		t.Fatalf("Aggregate: %v", err)
	}
	if len(aggPage.Records) != 2 || aggPage.Total != 2 {
		t.Fatalf("unexpected aggregate records: %+v", aggPage)
	}
	if aggPage.Records[0]["status"] != "RUNNING" {
		t.Fatalf("unexpected first aggregate row: %+v", aggPage.Records[0])
	}
}

// TCK-04: Link Traverse, Base & Derived Metrics, TimeSeries Query.
func TestTCK04_LinkTraverseMetricsAndTimeSeries(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})

	// Link traverse
	linked, err := NewObjectSet[map[string]any](client, "tck_equipment").
		Traverse(ctx, "equipment_work_orders", "EQ-001")
	if err != nil {
		t.Fatalf("Traverse: %v", err)
	}
	if len(linked.Records) != 1 || linked.Records[0]["wo_id"] != "WO-1001" || linked.Records[0]["estimated_cost"] != "4800.50" {
		t.Fatalf("unexpected traverse records: %+v", linked.Records)
	}

	// Base Metric
	baseMetric, err := client.Metrics().EvaluateBase(ctx, "tck_equipment", "total_asset_value", &MetricQueryOptions{
		GroupBy: []string{"status"},
	})
	if err != nil {
		t.Fatalf("EvaluateBase: %v", err)
	}
	if len(baseMetric.Rows) != 2 || baseMetric.Value == nil {
		t.Fatalf("unexpected EvaluateBase result: %+v", baseMetric)
	}

	// Derived Metric
	derivedMetric, err := client.Metrics().EvaluateDerived(ctx, "tck_equipment", "avg_oee_pct", &MetricQueryOptions{
		Filters: []FilterExpr{Eq("status", "RUNNING")},
	})
	if err != nil {
		t.Fatalf("EvaluateDerived: %v", err)
	}
	if val, ok := toFloat(derivedMetric.Value); !ok || val != 74.85 {
		t.Fatalf("expected derived metric 74.85, got %v", derivedMetric.Value)
	}
	if ms.lastRequest(t).Path != "/api/v1/view-runtime/dashboard/query" {
		t.Fatalf("wrong derived metric route: %s", ms.lastRequest(t).Path)
	}

	// TimeSeries Query
	tsRes, err := client.TimeSeries().Query(ctx, "tck_equipment", "spindle_temp_ts", TimeSeriesQueryRequest{
		PrimaryKeys: []string{"EQ-001"},
		StartTime:   "2026-12-30T08:00:00Z",
		EndTime:     "2026-12-30T09:00:00Z",
	})
	if err != nil {
		t.Fatalf("TimeSeries.Query: %v", err)
	}
	if tsRes.PropertyAPIName != "spindle_temp_ts" || len(tsRes.Series) != 1 || len(tsRes.Series[0].Points) != 3 {
		t.Fatalf("unexpected timeseries response: %+v", tsRes)
	}
	if tsRes.Series[0].EffectiveKey() != "EQ-001" {
		t.Fatalf("unexpected series key: %q", tsRes.Series[0].EffectiveKey())
	}
	if ms.lastRequest(t).Path != "/api/v1/ontology/objects/tck_equipment/timeseries/spindle_temp_ts:query" {
		t.Fatalf("wrong timeseries route: %s", ms.lastRequest(t).Path)
	}
}

// TCK-05: Action 2PC Lifecycle (validate, dryRun, stage, commit, rollback, execute) + auto idempotencyKey + 409 Conflict.
func TestTCK05_ActionLifecycleAndConflict(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})

	// Validate (auto-generated hex idempotencyKey)
	valRes, err := client.Actions().Validate(ctx, "tck_equipment", "dispatch_maintenance", ActionRequest{
		PrimaryKeyValue: "EQ-002",
		Input:           map[string]any{"priority": "HIGH", "reason": "spindle overheat"},
	})
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if valRes.ActionRunID != "run_val_001" || valRes.Status != "PENDING" || valRes.TraceID != "tr_tck_val_001" {
		t.Fatalf("unexpected validate result: %+v", valRes)
	}
	req := ms.lastRequest(t)
	if req.Path != "/api/v1/actions/objects/tck_equipment/actions/dispatch_maintenance/validate" {
		t.Fatalf("wrong validate path: %s", req.Path)
	}
	autoKey, _ := req.Body["idempotencyKey"].(string)
	if len(autoKey) != 32 {
		t.Fatalf("expected 32-char hex auto idempotencyKey, got %q", autoKey)
	}
	if _, err := hex.DecodeString(autoKey); err != nil {
		t.Fatalf("auto idempotencyKey is not valid hex: %q (%v)", autoKey, err)
	}
	if req.Headers.Get("Idempotency-Key") != autoKey {
		t.Fatalf("Idempotency-Key header mismatch: %q != %q", req.Headers.Get("Idempotency-Key"), autoKey)
	}

	// DryRun
	dryRes, err := client.Actions().DryRun(ctx, "tck_equipment", "dispatch_maintenance", ActionRequest{
		PrimaryKeyValue: "EQ-002",
		Input:           map[string]any{"priority": "HIGH", "reason": "dry run"},
	})
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if !dryRes.DryRun || dryRes.Status != "DRY_RUN" || dryRes.DryRunResult["primaryKey"] != "EQ-002" {
		t.Fatalf("unexpected dryRun result: %+v", dryRes)
	}
	if ms.lastRequest(t).Body["dryRun"] != true {
		t.Fatalf("expected dryRun=true in body, got %+v", ms.lastRequest(t).Body["dryRun"])
	}

	// Stage -> Commit
	stageRes, err := client.Actions().Stage(ctx, "tck_equipment", "dispatch_maintenance", ActionRequest{
		PrimaryKeyValue: "EQ-002",
		Input:           map[string]any{"priority": "HIGH", "reason": "2pc"},
	})
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if stageRes.ActionRunID != "run_stage_001" || stageRes.Status != "STAGED" || stageRes.StageID != "stg_tck_001" {
		t.Fatalf("unexpected stage result: %+v", stageRes)
	}

	commitRes, err := client.Actions().Commit(ctx, stageRes.ActionRunID)
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if commitRes.Status != "COMMITTED" || commitRes.ResultJSON["workOrderId"] != "WO-2026-009" {
		t.Fatalf("unexpected commit result: %+v", commitRes)
	}
	if ms.lastRequest(t).Path != "/api/v1/actions/runs/run_stage_001/commit" {
		t.Fatalf("wrong commit path: %s", ms.lastRequest(t).Path)
	}

	// Rollback
	rbRes, err := client.Actions().Rollback(ctx, stageRes.ActionRunID)
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if rbRes.Status != "ROLLED_BACK" {
		t.Fatalf("unexpected rollback result: %+v", rbRes)
	}

	// Execute with multi-instance PrimaryKeyValues + explicit IdempotencyKey
	execRes, err := client.Actions().Execute(ctx, "tck_equipment", "batch_mark_status", ActionRequest{
		PrimaryKeyValues: []string{"EQ-001", "EQ-002"},
		Input:            map[string]any{"target_status": "IDLE"},
		IdempotencyKey:   "idem-explicit-001",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if execRes.Status != "SUCCESS" || execRes.ResultJSON["workOrderId"] != "WO-2026-010" {
		t.Fatalf("unexpected execute result: %+v", execRes)
	}
	execReq := ms.lastRequest(t)
	if execReq.Body["idempotencyKey"] != "idem-explicit-001" {
		t.Fatalf("explicit idempotencyKey overwritten: %v", execReq.Body["idempotencyKey"])
	}
	if pks, ok := execReq.Body["primaryKeyValues"].([]any); !ok || len(pks) != 2 {
		t.Fatalf("expected primaryKeyValues len=2, got %+v", execReq.Body["primaryKeyValues"])
	}

	// 409 Conflict
	_, err = client.Actions().Execute(ctx, "tck_equipment", "dispatch_maintenance", ActionRequest{
		PrimaryKeyValue: "EQ-002",
		Input:           map[string]any{"forceConflict": true},
	})
	if !IsConflict(err) {
		t.Fatalf("expected IsConflict, got %v", err)
	}
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != "OBJECT_STATE_CONFLICT" || apiErr.TraceID != "tr_tck_409" {
		t.Fatalf("unexpected 409 error: %+v", apiErr)
	}
	if details := apiErr.DetailsMap(); details["expectedStatus"] != "RUNNING" || details["actualStatus"] != "FAULT" {
		t.Fatalf("unexpected 409 details: %+v", apiErr.Details)
	}
}

// TCK-06: CLS MaskedProperties + FormatMaskedValue safety.
func TestTCK06_CLSMaskingAndFormatMaskedValue(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	memberClient, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "member-token"})

	page, err := NewObjectSet[map[string]any](memberClient, "tck_equipment").FetchPage(ctx)
	if err != nil {
		t.Fatalf("member FetchPage: %v", err)
	}
	if page.MaskedProperties["owner_phone"] != "MASK" {
		t.Fatalf("expected owner_phone=MASK in MaskedProperties, got %+v", page.MaskedProperties)
	}
	row := page.Records[0]
	if got := FormatMaskedValue(row, "owner_phone", page.MaskedProperties); got != "•••" {
		t.Fatalf("expected masked bullet label, got %q", got)
	}
	if got := FormatMaskedValue(row, "unit_cost_cny", page.MaskedProperties); got != "1250000.75" {
		t.Fatalf("expected unmasked decimal string, got %q", got)
	}

	// Additional edge cases for FormatMaskedValue
	if got := FormatMaskedValue(map[string]any{"phone": "138****0001"}, "phone", map[string]string{"phone": "PARTIAL"}); got != "138****0001" {
		t.Fatalf("partial mask mismatch: got %q", got)
	}
	if got := FormatMaskedValue(map[string]any{"id_card": "sha256:abcdef"}, "id_card", nil); got != "sha256:abcdef" {
		t.Fatalf("hash mask mismatch: got %q", got)
	}
	if got := FormatMaskedValue(map[string]any{"x": math.NaN()}, "x", nil); got != "—" {
		t.Fatalf("NaN must render as em-dash, got %q", got)
	}
	if got := FormatMaskedValue(map[string]any{"x": nil}, "x", nil); got != "—" {
		t.Fatalf("nil must render as em-dash, got %q", got)
	}
	if got := FormatMaskedValue(nil, "x", nil); got != "—" {
		t.Fatalf("nil row must render as em-dash, got %q", got)
	}
}

// TCK-07: Hosted Function Execute + structured error contract.
func TestTCK07_HostedFunctionAndErrorBody(t *testing.T) {
	ms := newTCKMockServer(t)
	ctx := context.Background()
	client, _ := NewClient(Config{BaseURL: ms.server.URL, Token: "pat-ok"})

	fnRes, err := client.Functions().Execute(ctx, "calc_equipment_risk_score", map[string]any{
		"equipId":     "EQ-001",
		"windowHours": 24,
	})
	if err != nil {
		t.Fatalf("Functions.Execute: %v", err)
	}
	if fnRes.RunID != "fn_run_001" || fnRes.Status != "SUCCEEDED" || fnRes.TraceID != "tr_tck_fn_001" {
		t.Fatalf("unexpected function result: %+v", fnRes)
	}
	if fnRes.Output["level"] != "HIGH" {
		t.Fatalf("unexpected function output: %+v", fnRes.Output)
	}
	if score, ok := toFloat(fnRes.Output["riskScore"]); !ok || score != 0.87 {
		t.Fatalf("unexpected riskScore: %v", fnRes.Output["riskScore"])
	}

	// Structured error body (code/message/traceId/details)
	_, err = client.Functions().Execute(ctx, "calc_equipment_risk_score", map[string]any{"forceError": true})
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *Error, got %v", err)
	}
	if apiErr.StatusCode != 422 || apiErr.Code != "FUNCTION_EXECUTION_FAILED" || apiErr.TraceID != "tr_tck_fn_err_422" || apiErr.DetailsMap()["field"] != "windowHours" {
		t.Fatalf("unexpected function error fields: %+v", apiErr)
	}
}
