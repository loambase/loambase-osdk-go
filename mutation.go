package osdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// MutationPatch is implemented by generated <Obj>Patch structs so that only
// explicitly set properties are sent on Update/BatchUpdate, preventing Go zero
// values from overwriting unset ontology properties.
type MutationPatch interface {
	ToUpdateMap() map[string]any
}

type primaryKeyProvider interface {
	PrimaryKeyValue() string
}

type mutationOptions struct {
	idempotencyKey string
	hardDelete     *bool
}

// MutationOption configures optional flags and headers for direct object mutations and batch writes.
type MutationOption func(*mutationOptions)

// WithMutationIdempotencyKey attaches an Idempotency-Key header (and request body field for batch writes).
func WithMutationIdempotencyKey(key string) MutationOption {
	return func(o *mutationOptions) {
		if o != nil {
			o.idempotencyKey = strings.TrimSpace(key)
		}
	}
}

// WithHardDelete specifies whether Delete / BatchDelete performs a hard delete (true) or soft delete (false).
func WithHardDelete(hard bool) MutationOption {
	return func(o *mutationOptions) {
		if o != nil {
			v := hard
			o.hardDelete = &v
		}
	}
}

func applyMutationOptions(opts ...MutationOption) mutationOptions {
	var mo mutationOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&mo)
		}
	}
	return mo
}

func mutationHeaders(idempotencyKey string) map[string]string {
	key := strings.TrimSpace(idempotencyKey)
	if key == "" {
		return nil
	}
	return map[string]string{
		"Idempotency-Key": key,
	}
}

// MutationResult holds the governed result of a direct Create, Update, Upsert, Delete, Link, or Unlink operation.
type MutationResult[T any] struct {
	AffectedRows int            `json:"affectedRows,omitempty"`
	Snapshot     T              `json:"-"`
	HasSnapshot  bool           `json:"-"`
	RawSnapshot  map[string]any `json:"snapshot,omitempty"`
	RuleDecision map[string]any `json:"ruleDecision,omitempty"`
	TraceID      string         `json:"traceId,omitempty"`
}

// BatchWriteMode identifies the operation mode for a governed ontology batch write.
type BatchWriteMode string

const (
	BatchWriteModeCreate BatchWriteMode = "CREATE"
	BatchWriteModeUpsert BatchWriteMode = "UPSERT"
	BatchWriteModeUpdate BatchWriteMode = "UPDATE"
	BatchWriteModeDelete BatchWriteMode = "DELETE"
)

// BatchWriteItem represents a single record mutation inside a governed BatchWriteRequest.
// Properties accepts a MutationPatch, map[string]any, or any JSON-serializable struct.
type BatchWriteItem struct {
	PrimaryKeyValue string `json:"primaryKeyValue,omitempty"`
	Properties      any    `json:"propertiesByPropertyApiName,omitempty"`
}

// BatchWriteRequest configures a governed POST /api/v1/ontology/objects/{obj}:batch-write request.
// When Atomic is nil, it defaults to true.
type BatchWriteRequest struct {
	Mode           BatchWriteMode   `json:"mode"`
	Atomic         *bool            `json:"atomic,omitempty"`
	HardDelete     *bool            `json:"hardDelete,omitempty"`
	Items          []BatchWriteItem `json:"items"`
	IdempotencyKey string           `json:"idempotencyKey,omitempty"`
}

// BatchWriteItemResult holds the per-item outcome of a governed batch write.
type BatchWriteItemResult[T any] struct {
	Index        int            `json:"index"`
	PrimaryKey   string         `json:"primaryKey,omitempty"`
	OK           bool           `json:"ok"`
	AffectedRows int            `json:"affectedRows,omitempty"`
	Snapshot     T              `json:"-"`
	HasSnapshot  bool           `json:"-"`
	RawSnapshot  map[string]any `json:"snapshot,omitempty"`
	ErrorCode    string         `json:"errorCode,omitempty"`
	ErrorMessage string         `json:"errorMessage,omitempty"`
}

// BatchWriteResult holds the aggregate and per-item results of a governed batch write.
type BatchWriteResult[T any] struct {
	Mode           string                    `json:"mode,omitempty"`
	Atomic         bool                      `json:"atomic"`
	TotalCount     int                       `json:"totalCount"`
	SucceededCount int                       `json:"succeededCount"`
	FailedCount    int                       `json:"failedCount"`
	Results        []BatchWriteItemResult[T] `json:"results"`
	TraceID        string                    `json:"traceId,omitempty"`
}

// AllSucceeded reports whether every item in the batch write succeeded.
func (r *BatchWriteResult[T]) AllSucceeded() bool {
	if r == nil {
		return false
	}
	if r.FailedCount > 0 {
		return false
	}
	for _, item := range r.Results {
		if !item.OK {
			return false
		}
	}
	return true
}

func payloadToMap(payload any) (map[string]any, error) {
	if isNilInputValue(payload) {
		return map[string]any{}, nil
	}
	if patch, ok := payload.(MutationPatch); ok {
		m := patch.ToUpdateMap()
		if m == nil {
			return map[string]any{}, nil
		}
		out := make(map[string]any, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out, nil
	}
	if m, ok := payload.(map[string]any); ok {
		out := make(map[string]any, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out, nil
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("osdk: marshal mutation payload: %w", err)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := decodeJSONWithNumber(trimmed, &out); err != nil {
		return nil, fmt.Errorf("osdk: mutation payload must serialize to a JSON object: %w", err)
	}
	if out == nil {
		return map[string]any{}, nil
	}
	return out, nil
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// decodeMutationSnapshot decodes both flat snapshots ({ "equip_id": "..." })
// and nested snapshots ({ "<objectName>": { ... } } or { "default": { ... } })
// using json.Decoder.UseNumber() so decimal and int64 precision is preserved.
func decodeMutationSnapshot[T any](objectName string, rawSnap json.RawMessage) (T, map[string]any, bool, error) {
	var zero T
	trimmed := bytes.TrimSpace(rawSnap)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return zero, nil, false, nil
	}

	var topMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &topMap); err != nil {
		var typed T
		if decErr := decodeJSONWithNumber(trimmed, &typed); decErr != nil {
			return zero, nil, false, fmt.Errorf("osdk: decode mutation snapshot: %w", decErr)
		}
		return typed, nil, true, nil
	}
	if len(topMap) == 0 {
		return zero, map[string]any{}, false, nil
	}

	targetRaw := trimmed
	allNestedObjects := true
	for _, v := range topMap {
		if !isJSONObject(v) {
			allNestedObjects = false
			break
		}
	}
	if objectName != "" {
		if nested, ok := topMap[objectName]; ok && isJSONObject(nested) && (len(topMap) == 1 || allNestedObjects) {
			targetRaw = bytes.TrimSpace(nested)
		} else if defNested, ok := topMap["default"]; ok && isJSONObject(defNested) && len(topMap) == 1 {
			targetRaw = bytes.TrimSpace(defNested)
		}
	} else if defNested, ok := topMap["default"]; ok && isJSONObject(defNested) && len(topMap) == 1 {
		targetRaw = bytes.TrimSpace(defNested)
	}

	var rawMap map[string]any
	if err := decodeJSONWithNumber(targetRaw, &rawMap); err != nil {
		return zero, nil, false, fmt.Errorf("osdk: decode raw mutation snapshot: %w", err)
	}
	if len(rawMap) == 0 {
		return zero, rawMap, false, nil
	}

	var typed T
	if err := decodeJSONWithNumber(targetRaw, &typed); err != nil {
		return zero, rawMap, false, fmt.Errorf("osdk: decode typed mutation snapshot: %w", err)
	}
	return typed, rawMap, true, nil
}

type rawMutationWire struct {
	AffectedRows int             `json:"affectedRows"`
	Snapshot     json.RawMessage `json:"snapshot"`
	RuleDecision map[string]any  `json:"ruleDecision"`
	TraceID      string          `json:"traceId"`
	TraceIDSnake string          `json:"trace_id"`
}

func decodeMutationResult[T any](objectName string, wire rawMutationWire, headerTraceID string) (*MutationResult[T], error) {
	snap, rawMap, hasSnap, err := decodeMutationSnapshot[T](objectName, wire.Snapshot)
	if err != nil {
		return nil, err
	}
	traceID := wire.TraceID
	if traceID == "" {
		traceID = wire.TraceIDSnake
	}
	if traceID == "" {
		traceID = headerTraceID
	}
	return &MutationResult[T]{
		AffectedRows: wire.AffectedRows,
		Snapshot:     snap,
		HasSnapshot:  hasSnap,
		RawSnapshot:  rawMap,
		RuleDecision: wire.RuleDecision,
		TraceID:      traceID,
	}, nil
}

// Create inserts a new ontology instance via POST /api/v1/ontology/objects/{obj}.
// payload accepts a typed struct (such as a generated <Obj>CreateInput), MutationPatch, or map[string]any.
func (s *ObjectSet[T]) Create(ctx context.Context, payload any, opts ...MutationOption) (*MutationResult[T], error) {
	if s == nil || s.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	props, err := payloadToMap(payload)
	if err != nil {
		return nil, err
	}
	mo := applyMutationOptions(opts...)
	body := map[string]any{
		"objectName":                  s.objectName,
		"propertiesByPropertyApiName": props,
	}
	path := fmt.Sprintf("/api/v1/ontology/objects/%s", url.PathEscape(s.objectName))
	var wire rawMutationWire
	traceID, err := s.client.doJSON(ctx, http.MethodPost, path, body, mutationHeaders(mo.idempotencyKey), &wire)
	if err != nil {
		return nil, err
	}
	return decodeMutationResult[T](s.objectName, wire, traceID)
}

// Update partially updates an ontology instance by primary key via PUT /api/v1/ontology/objects/{obj}/{pk}.
// patch accepts a MutationPatch (e.g. generated *<Obj>Patch), map[string]any, or struct.
func (s *ObjectSet[T]) Update(ctx context.Context, primaryKey string, patch any, opts ...MutationOption) (*MutationResult[T], error) {
	if s == nil || s.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	if strings.TrimSpace(primaryKey) == "" {
		return nil, errors.New("osdk: primaryKey is required")
	}
	updates, err := payloadToMap(patch)
	if err != nil {
		return nil, err
	}
	mo := applyMutationOptions(opts...)
	body := map[string]any{
		"objectName":               s.objectName,
		"primaryKeyValue":          primaryKey,
		"updatesByPropertyApiName": updates,
	}
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/%s",
		url.PathEscape(s.objectName),
		url.PathEscape(primaryKey),
	)
	var wire rawMutationWire
	traceID, err := s.client.doJSON(ctx, http.MethodPut, path, body, mutationHeaders(mo.idempotencyKey), &wire)
	if err != nil {
		return nil, err
	}
	return decodeMutationResult[T](s.objectName, wire, traceID)
}

// Upsert creates or updates an ontology instance via POST /api/v1/ontology/objects/{obj}/upsert.
func (s *ObjectSet[T]) Upsert(ctx context.Context, primaryKey string, payload any, opts ...MutationOption) (*MutationResult[T], error) {
	if s == nil || s.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	if strings.TrimSpace(primaryKey) == "" && !isNilInputValue(payload) {
		if provider, ok := payload.(primaryKeyProvider); ok {
			primaryKey = provider.PrimaryKeyValue()
		}
	}
	props, err := payloadToMap(payload)
	if err != nil {
		return nil, err
	}
	mo := applyMutationOptions(opts...)
	body := map[string]any{
		"objectName":                  s.objectName,
		"primaryKeyValue":             primaryKey,
		"propertiesByPropertyApiName": props,
	}
	path := fmt.Sprintf("/api/v1/ontology/objects/%s/upsert", url.PathEscape(s.objectName))
	var wire rawMutationWire
	traceID, err := s.client.doJSON(ctx, http.MethodPost, path, body, mutationHeaders(mo.idempotencyKey), &wire)
	if err != nil {
		return nil, err
	}
	return decodeMutationResult[T](s.objectName, wire, traceID)
}

// Delete removes an ontology instance by primary key via DELETE /api/v1/ontology/objects/{obj}/{pk}.
// Use WithHardDelete(true) to perform a hard delete instead of a soft delete.
func (s *ObjectSet[T]) Delete(ctx context.Context, primaryKey string, opts ...MutationOption) (*MutationResult[T], error) {
	if s == nil || s.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	if strings.TrimSpace(primaryKey) == "" {
		return nil, errors.New("osdk: primaryKey is required")
	}
	mo := applyMutationOptions(opts...)
	body := map[string]any{
		"objectName":      s.objectName,
		"primaryKeyValue": primaryKey,
	}
	if mo.hardDelete != nil {
		body["hardDelete"] = *mo.hardDelete
	}
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/%s",
		url.PathEscape(s.objectName),
		url.PathEscape(primaryKey),
	)
	var wire rawMutationWire
	traceID, err := s.client.doJSON(ctx, http.MethodDelete, path, body, mutationHeaders(mo.idempotencyKey), &wire)
	if err != nil {
		return nil, err
	}
	return decodeMutationResult[T](s.objectName, wire, traceID)
}

// BatchWrite executes a governed batch mutation via POST /api/v1/ontology/objects/{obj}:batch-write.
func (s *ObjectSet[T]) BatchWrite(ctx context.Context, req BatchWriteRequest, opts ...MutationOption) (*BatchWriteResult[T], error) {
	if s == nil || s.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	mode := BatchWriteMode(strings.ToUpper(strings.TrimSpace(string(req.Mode))))
	if mode == "" {
		return nil, errors.New("osdk: BatchWriteRequest.Mode is required")
	}

	mo := applyMutationOptions(opts...)
	atomicVal := true
	if req.Atomic != nil {
		atomicVal = *req.Atomic
	}
	hardDelete := req.HardDelete
	if mo.hardDelete != nil {
		hardDelete = mo.hardDelete
	}
	idemKey := strings.TrimSpace(req.IdempotencyKey)
	if mo.idempotencyKey != "" {
		idemKey = mo.idempotencyKey
	}

	wireItems := make([]map[string]any, 0, len(req.Items))
	for i, item := range req.Items {
		entry := map[string]any{}
		pk := strings.TrimSpace(item.PrimaryKeyValue)
		if pk == "" && !isNilInputValue(item.Properties) {
			if provider, ok := item.Properties.(primaryKeyProvider); ok {
				pk = strings.TrimSpace(provider.PrimaryKeyValue())
			}
		}
		if pk != "" {
			entry["primaryKeyValue"] = pk
		}
		if !isNilInputValue(item.Properties) {
			props, err := payloadToMap(item.Properties)
			if err != nil {
				return nil, fmt.Errorf("osdk: batch write item[%d]: %w", i, err)
			}
			entry["propertiesByPropertyApiName"] = props
		}
		wireItems = append(wireItems, entry)
	}

	body := map[string]any{
		"objectName": s.objectName,
		"mode":       string(mode),
		"atomic":     atomicVal,
		"items":      wireItems,
	}
	if hardDelete != nil {
		body["hardDelete"] = *hardDelete
	}
	if idemKey != "" {
		body["idempotencyKey"] = idemKey
	}

	path := fmt.Sprintf("/api/v1/ontology/objects/%s:batch-write", url.PathEscape(s.objectName))
	var wire struct {
		Mode           string `json:"mode"`
		Atomic         *bool  `json:"atomic"`
		TotalCount     *int   `json:"totalCount"`
		SucceededCount *int   `json:"succeededCount"`
		FailedCount    *int   `json:"failedCount"`
		TraceID        string `json:"traceId"`
		TraceIDSnake   string `json:"trace_id"`
		Results        []struct {
			Index           int             `json:"index"`
			PrimaryKey      string          `json:"primaryKey"`
			PrimaryKeyValue string          `json:"primaryKeyValue"`
			OK              bool            `json:"ok"`
			AffectedRows    int             `json:"affectedRows"`
			Snapshot        json.RawMessage `json:"snapshot"`
			ErrorCode       json.RawMessage `json:"errorCode"`
			ErrorMessage    string          `json:"errorMessage"`
		} `json:"results"`
	}

	traceID, err := s.client.doJSON(ctx, http.MethodPost, path, body, mutationHeaders(idemKey), &wire)
	if err != nil {
		return nil, err
	}

	itemsOut := make([]BatchWriteItemResult[T], 0, len(wire.Results))
	computedOK := 0
	computedFailed := 0
	for i, rawItem := range wire.Results {
		snap, rawMap, hasSnap, err := decodeMutationSnapshot[T](s.objectName, rawItem.Snapshot)
		if err != nil {
			return nil, fmt.Errorf("osdk: decode batch write result[%d] snapshot: %w", i, err)
		}
		pk := rawItem.PrimaryKey
		if pk == "" {
			pk = rawItem.PrimaryKeyValue
		}
		if rawItem.OK {
			computedOK++
		} else {
			computedFailed++
		}
		itemsOut = append(itemsOut, BatchWriteItemResult[T]{
			Index:        rawItem.Index,
			PrimaryKey:   pk,
			OK:           rawItem.OK,
			AffectedRows: rawItem.AffectedRows,
			Snapshot:     snap,
			HasSnapshot:  hasSnap,
			RawSnapshot:  rawMap,
			ErrorCode:    rawJSONCodeToString(rawItem.ErrorCode),
			ErrorMessage: rawItem.ErrorMessage,
		})
	}

	resMode := wire.Mode
	if resMode == "" {
		resMode = string(mode)
	}
	resAtomic := atomicVal
	if wire.Atomic != nil {
		resAtomic = *wire.Atomic
	}
	totalCount := len(itemsOut)
	if wire.TotalCount != nil {
		totalCount = *wire.TotalCount
	}
	succeededCount := computedOK
	if wire.SucceededCount != nil {
		succeededCount = *wire.SucceededCount
	}
	failedCount := computedFailed
	if wire.FailedCount != nil {
		failedCount = *wire.FailedCount
	}
	resTraceID := wire.TraceID
	if resTraceID == "" {
		resTraceID = wire.TraceIDSnake
	}
	if resTraceID == "" {
		resTraceID = traceID
	}

	return &BatchWriteResult[T]{
		Mode:           resMode,
		Atomic:         resAtomic,
		TotalCount:     totalCount,
		SucceededCount: succeededCount,
		FailedCount:    failedCount,
		Results:        itemsOut,
		TraceID:        resTraceID,
	}, nil
}

// BatchCreate creates multiple ontology instances via governed batch write (mode=CREATE).
func (s *ObjectSet[T]) BatchCreate(ctx context.Context, items []any, atomic bool, opts ...MutationOption) (*BatchWriteResult[T], error) {
	batchItems := make([]BatchWriteItem, 0, len(items))
	for _, item := range items {
		switch v := item.(type) {
		case BatchWriteItem:
			batchItems = append(batchItems, v)
		case *BatchWriteItem:
			if v != nil {
				batchItems = append(batchItems, *v)
			}
		default:
			bi := BatchWriteItem{Properties: item}
			if !isNilInputValue(item) {
				if provider, ok := item.(primaryKeyProvider); ok {
					bi.PrimaryKeyValue = provider.PrimaryKeyValue()
				}
			}
			batchItems = append(batchItems, bi)
		}
	}
	a := atomic
	return s.BatchWrite(ctx, BatchWriteRequest{
		Mode:   BatchWriteModeCreate,
		Atomic: &a,
		Items:  batchItems,
	}, opts...)
}

// BatchUpsert upserts multiple ontology instances via governed batch write (mode=UPSERT).
func (s *ObjectSet[T]) BatchUpsert(ctx context.Context, items []BatchWriteItem, atomic bool, opts ...MutationOption) (*BatchWriteResult[T], error) {
	a := atomic
	return s.BatchWrite(ctx, BatchWriteRequest{
		Mode:   BatchWriteModeUpsert,
		Atomic: &a,
		Items:  items,
	}, opts...)
}

// BatchUpdate updates multiple ontology instances via governed batch write (mode=UPDATE).
func (s *ObjectSet[T]) BatchUpdate(ctx context.Context, items []BatchWriteItem, atomic bool, opts ...MutationOption) (*BatchWriteResult[T], error) {
	a := atomic
	return s.BatchWrite(ctx, BatchWriteRequest{
		Mode:   BatchWriteModeUpdate,
		Atomic: &a,
		Items:  items,
	}, opts...)
}

// BatchDelete deletes multiple ontology instances by primary key via governed batch write (mode=DELETE).
func (s *ObjectSet[T]) BatchDelete(ctx context.Context, primaryKeys []string, atomic bool, opts ...MutationOption) (*BatchWriteResult[T], error) {
	batchItems := make([]BatchWriteItem, 0, len(primaryKeys))
	for _, pk := range primaryKeys {
		batchItems = append(batchItems, BatchWriteItem{PrimaryKeyValue: pk})
	}
	a := atomic
	return s.BatchWrite(ctx, BatchWriteRequest{
		Mode:   BatchWriteModeDelete,
		Atomic: &a,
		Items:  batchItems,
	}, opts...)
}

// Link creates a semantic link between sourcePrimaryKey and targetPrimaryKey via
// POST /api/v1/ontology/objects/{obj}/{sourcePk}/links/{linkName}.
func (s *ObjectSet[T]) Link(ctx context.Context, sourcePrimaryKey, linkName, targetPrimaryKey string) (*MutationResult[map[string]any], error) {
	if s == nil || s.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	if strings.TrimSpace(sourcePrimaryKey) == "" || strings.TrimSpace(linkName) == "" || strings.TrimSpace(targetPrimaryKey) == "" {
		return nil, errors.New("osdk: sourcePrimaryKey, linkName, and targetPrimaryKey are required")
	}
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/%s/links/%s",
		url.PathEscape(s.objectName),
		url.PathEscape(sourcePrimaryKey),
		url.PathEscape(linkName),
	)
	body := map[string]any{
		"targetPrimaryKey": targetPrimaryKey,
	}
	var wire rawMutationWire
	traceID, err := s.client.doJSON(ctx, http.MethodPost, path, body, nil, &wire)
	if err != nil {
		return nil, err
	}
	return decodeMutationResult[map[string]any](s.objectName, wire, traceID)
}

// Unlink removes a semantic link between sourcePrimaryKey and targetPrimaryKey via
// DELETE /api/v1/ontology/objects/{obj}/{sourcePk}/links/{linkName}.
func (s *ObjectSet[T]) Unlink(ctx context.Context, sourcePrimaryKey, linkName, targetPrimaryKey string) (*MutationResult[map[string]any], error) {
	if s == nil || s.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	if strings.TrimSpace(sourcePrimaryKey) == "" || strings.TrimSpace(linkName) == "" || strings.TrimSpace(targetPrimaryKey) == "" {
		return nil, errors.New("osdk: sourcePrimaryKey, linkName, and targetPrimaryKey are required")
	}
	path := fmt.Sprintf(
		"/api/v1/ontology/objects/%s/%s/links/%s",
		url.PathEscape(s.objectName),
		url.PathEscape(sourcePrimaryKey),
		url.PathEscape(linkName),
	)
	body := map[string]any{
		"targetPrimaryKey": targetPrimaryKey,
	}
	var wire rawMutationWire
	traceID, err := s.client.doJSON(ctx, http.MethodDelete, path, body, nil, &wire)
	if err != nil {
		return nil, err
	}
	return decodeMutationResult[map[string]any](s.objectName, wire, traceID)
}
