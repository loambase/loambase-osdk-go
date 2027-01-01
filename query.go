package osdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"strings"
)

func decodeJSONWithNumber(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(dst)
}

// SortSpec specifies ordering on a single ontology property.
type SortSpec struct {
	PropertyAPIName string `json:"propertyApiName"`
	Direction       string `json:"direction"`
}

// AggregateSpec specifies an aggregation expression or published ontology metric.
type AggregateSpec struct {
	PropertyAPIName string `json:"propertyApiName,omitempty"`
	MetricAPIName   string `json:"metricApiName,omitempty"`
	Operator        string `json:"operator,omitempty"`
	Alias           string `json:"alias,omitempty"`
}

// PageResult holds a typed page of ontology records together with pagination metadata
// and Column-Level Security (CLS) masking metadata.
type PageResult[T any] struct {
	Records          []T               `json:"records"`
	Total            int64             `json:"total"`
	ExactTotal       *int64            `json:"exactTotal,omitempty"`
	HasExactTotal    bool              `json:"hasExactTotal"`
	HasMore          *bool             `json:"hasMore,omitempty"`
	NextCursor       string            `json:"nextCursor,omitempty"`
	Current          int               `json:"current"`
	Size             int               `json:"size"`
	MaskedProperties map[string]string `json:"maskedProperties,omitempty"`
	Warnings         []string          `json:"warnings,omitempty"`
}

type rawPageMeta struct {
	Total         *int64 `json:"total"`
	Current       int    `json:"current"`
	Size          int    `json:"size"`
	HasMore       *bool  `json:"hasMore,omitempty"`
	HasExactTotal *bool  `json:"hasExactTotal,omitempty"`
	NextCursor    string `json:"nextCursor,omitempty"`
}

type rawQueryResponse[T any] struct {
	Records          []T               `json:"records"`
	Items            []T               `json:"items"`
	Aggregations     []T               `json:"aggregations"`
	Page             *rawPageMeta      `json:"page"`
	Total            *int64            `json:"total"`
	Current          *int              `json:"current"`
	Size             *int              `json:"size"`
	HasMore          *bool             `json:"hasMore"`
	HasExactTotal    *bool             `json:"hasExactTotal"`
	NextCursor       string            `json:"nextCursor"`
	MaskedProperties map[string]string `json:"maskedProperties"`
	Warnings         []string          `json:"warnings"`
}

func (r *rawQueryResponse[T]) toPageResult(defaultCurrent, defaultSize int) *PageResult[T] {
	records := r.Records
	if len(records) == 0 && len(r.Aggregations) > 0 {
		records = r.Aggregations
	} else if len(records) == 0 && len(r.Items) > 0 {
		records = r.Items
	}
	if records == nil {
		records = []T{}
	}

	current := defaultCurrent
	if current <= 0 {
		current = 1
	}
	size := defaultSize
	if size <= 0 {
		size = len(records)
	}

	var (
		rawTotal      *int64
		rawHasExact   *bool
		hasMore       *bool
		nextCursor    string
		hasPageObject bool
	)

	if r.Page != nil {
		hasPageObject = true
		rawTotal = r.Page.Total
		rawHasExact = r.Page.HasExactTotal
		hasMore = r.Page.HasMore
		nextCursor = r.Page.NextCursor
		if r.Page.Current > 0 {
			current = r.Page.Current
		}
		if r.Page.Size > 0 {
			size = r.Page.Size
		}
	} else {
		rawTotal = r.Total
		rawHasExact = r.HasExactTotal
		hasMore = r.HasMore
		nextCursor = r.NextCursor
		if r.Current != nil && *r.Current > 0 {
			current = *r.Current
		}
		if r.Size != nil && *r.Size > 0 {
			size = *r.Size
		}
	}

	var (
		exactTotal    *int64
		hasExactTotal bool
		total         int64
	)

	if rawHasExact != nil && !*rawHasExact {
		hasExactTotal = false
		exactTotal = nil
		total = int64(len(records))
	} else if rawTotal != nil && *rawTotal >= 0 {
		v := *rawTotal
		exactTotal = &v
		hasExactTotal = true
		total = v
	} else if rawTotal != nil && *rawTotal < 0 {
		hasExactTotal = false
		exactTotal = nil
		total = int64(len(records))
	} else if hasPageObject {
		hasExactTotal = false
		exactTotal = nil
		total = int64(len(records))
	} else {
		v := int64(len(records))
		exactTotal = &v
		hasExactTotal = true
		total = v
	}

	if hasMore == nil {
		if nextCursor != "" {
			t := true
			hasMore = &t
		} else if hasExactTotal {
			covered := int64(len(records))
			if size > 0 {
				covered = int64(current-1)*int64(size) + int64(len(records))
			}
			m := len(records) > 0 && covered < total
			hasMore = &m
		}
	}

	return &PageResult[T]{
		Records:          records,
		Total:            total,
		ExactTotal:       exactTotal,
		HasExactTotal:    hasExactTotal,
		HasMore:          hasMore,
		NextCursor:       nextCursor,
		Current:          current,
		Size:             size,
		MaskedProperties: r.MaskedProperties,
		Warnings:         r.Warnings,
	}
}

// FormatMaskedField safely formats a potentially CLS-masked or nil typed struct field value for display.
// It guarantees masked tokens ("***", "sha256:...") never crash formatting or yield "NaN".
func FormatMaskedField(val any, field string, masked map[string]string) string {
	const (
		fallback    = "—"
		maskedLabel = "•••"
	)

	if val != nil {
		rv := reflect.ValueOf(val)
		for rv.Kind() == reflect.Ptr {
			if rv.IsNil() {
				val = nil
				break
			}
			rv = rv.Elem()
			val = rv.Interface()
		}
	}

	if masked != nil {
		if strategy, isMasked := masked[field]; isMasked && strategy != "" {
			if s, ok := extractStringLike(val); ok && strings.TrimSpace(s) != "" && s != "***" {
				return s
			}
			return maskedLabel
		}
	}
	if val == nil {
		return fallback
	}
	switch v := val.(type) {
	case string:
		if v == "***" {
			return maskedLabel
		}
		if strings.HasPrefix(v, "sha256:") {
			return v
		}
		if v == "" {
			return fallback
		}
		return v
	case json.Number:
		s := strings.TrimSpace(v.String())
		if s == "***" {
			return maskedLabel
		}
		if s == "" || strings.EqualFold(s, "NaN") {
			return fallback
		}
		return s
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fallback
		}
		return fmt.Sprintf("%g", v)
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fallback
		}
		return fmt.Sprintf("%g", f)
	default:
		if rv := reflect.ValueOf(val); rv.Kind() == reflect.String {
			s := rv.String()
			if s == "***" {
				return maskedLabel
			}
			if strings.HasPrefix(s, "sha256:") {
				return s
			}
			if s == "" {
				return fallback
			}
			return s
		}
		out := fmt.Sprint(v)
		if out == "***" {
			return maskedLabel
		}
		if out == "" || strings.EqualFold(out, "NaN") {
			return fallback
		}
		return out
	}
}

func extractStringLike(val any) (string, bool) {
	if val == nil {
		return "", false
	}
	switch v := val.(type) {
	case string:
		return v, true
	case json.Number:
		return v.String(), true
	default:
		rv := reflect.ValueOf(val)
		if rv.Kind() == reflect.String {
			return rv.String(), true
		}
		return "", false
	}
}

// FormatMaskedValue safely formats a potentially CLS-masked or nil field value for display.
// It guarantees masked tokens ("***", "sha256:...") never crash formatting or yield "NaN".
func FormatMaskedValue(row map[string]any, field string, masked map[string]string) string {
	if row == nil {
		return "—"
	}
	val, ok := row[field]
	if !ok {
		val = nil
	}
	return FormatMaskedField(val, field, masked)
}

// ObjectSetSource is implemented by *ObjectSet[T] and generated *<Obj>Repository wrappers,
// allowing generic functions like Aggregate, Traverse, and SearchAround to accept either seamlessly.
type ObjectSetSource[T any] interface {
	AsObjectSet() *ObjectSet[T]
}

func unwrapObjectSet[T any](src ObjectSetSource[T]) *ObjectSet[T] {
	if src == nil {
		return nil
	}
	rv := reflect.ValueOf(src)
	if rv.Kind() == reflect.Ptr && rv.IsNil() {
		return nil
	}
	return src.AsObjectSet()
}

// ObjectSet is an immutable, chainable, generic query builder for a LoamBase Ontology ObjectType.
type ObjectSet[T any] struct {
	client     *Client
	objectName string
	filters    []FilterExpr
	sorts      []SortSpec
	selected   []string
	limit      *int
	offset     *int
	primaryKey string
	forceEmpty bool
}

// NewObjectSet creates a typed ObjectSet bound to objectName.
func NewObjectSet[T any](client *Client, objectName string) *ObjectSet[T] {
	return &ObjectSet[T]{
		client:     client,
		objectName: objectName,
	}
}

// ObjectName returns the ontology ObjectType API name bound to this ObjectSet.
func (s *ObjectSet[T]) ObjectName() string { return s.objectName }

// AsObjectSet returns s itself (implementing ObjectSetSource[T]).
func (s *ObjectSet[T]) AsObjectSet() *ObjectSet[T] { return s }

func (s *ObjectSet[T]) clone() *ObjectSet[T] {
	cp := &ObjectSet[T]{
		client:     s.client,
		objectName: s.objectName,
		primaryKey: s.primaryKey,
		forceEmpty: s.forceEmpty,
	}
	if len(s.filters) > 0 {
		cp.filters = append([]FilterExpr(nil), s.filters...)
	}
	if len(s.sorts) > 0 {
		cp.sorts = append([]SortSpec(nil), s.sorts...)
	}
	if len(s.selected) > 0 {
		cp.selected = append([]string(nil), s.selected...)
	}
	if s.limit != nil {
		v := *s.limit
		cp.limit = &v
	}
	if s.offset != nil {
		v := *s.offset
		cp.offset = &v
	}
	return cp
}

// Where returns a new ObjectSet with the provided filter expressions appended.
func (s *ObjectSet[T]) Where(exprs ...FilterExpr) *ObjectSet[T] {
	cp := s.clone()
	for _, e := range exprs {
		if !e.IsZero() {
			cp.filters = append(cp.filters, e)
		}
	}
	return cp
}

// OrderBy returns a new ObjectSet with a sort directive appended (direction: "ASC" or "DESC").
func (s *ObjectSet[T]) OrderBy(field, direction string) *ObjectSet[T] {
	cp := s.clone()
	dir := strings.ToUpper(strings.TrimSpace(direction))
	if dir != "DESC" {
		dir = "ASC"
	}
	cp.sorts = append(cp.sorts, SortSpec{
		PropertyAPIName: field,
		Direction:       dir,
	})
	return cp
}

// OrderBySpec returns a new ObjectSet with strongly-typed SortSpec directives appended
// (e.g. ontology.TckEquipmentFields.OeePct.Desc()).
func (s *ObjectSet[T]) OrderBySpec(specs ...SortSpec) *ObjectSet[T] {
	cp := s.clone()
	for _, sp := range specs {
		field := strings.TrimSpace(sp.PropertyAPIName)
		if field == "" {
			continue
		}
		dir := strings.ToUpper(strings.TrimSpace(sp.Direction))
		if dir != "DESC" {
			dir = "ASC"
		}
		cp.sorts = append(cp.sorts, SortSpec{
			PropertyAPIName: field,
			Direction:       dir,
		})
	}
	return cp
}

// Select returns a new ObjectSet restricted to the specified property API names.
func (s *ObjectSet[T]) Select(fields ...string) *ObjectSet[T] {
	cp := s.clone()
	for _, f := range fields {
		if strings.TrimSpace(f) != "" {
			cp.selected = append(cp.selected, f)
		}
	}
	return cp
}

// Limit returns a new ObjectSet with page size set to n.
func (s *ObjectSet[T]) Limit(n int) *ObjectSet[T] {
	cp := s.clone()
	cp.limit = &n
	return cp
}

// Offset returns a new ObjectSet with offset set to n.
func (s *ObjectSet[T]) Offset(n int) *ObjectSet[T] {
	cp := s.clone()
	cp.offset = &n
	return cp
}

// PrimaryKey returns a new ObjectSet scoped to a single instance primary key value.
func (s *ObjectSet[T]) PrimaryKey(pk string) *ObjectSet[T] {
	cp := s.clone()
	cp.primaryKey = pk
	return cp
}

func (s *ObjectSet[T]) buildQueryBody(overridePage map[string]any) map[string]any {
	body := map[string]any{
		"objectName": s.objectName,
	}
	if s.primaryKey != "" {
		body["primaryKeyValue"] = s.primaryKey
	}
	if filterWire := buildFilterWire(s.filters); filterWire != nil {
		body["filters"] = filterWire
	}
	if len(s.sorts) > 0 {
		body["sorts"] = s.sorts
	}
	if len(s.selected) > 0 {
		body["projection"] = map[string]any{
			"propertyApiNames": s.selected,
		}
	}
	if overridePage != nil {
		body["page"] = overridePage
	} else if s.limit != nil || s.offset != nil {
		size := 20
		if s.limit != nil {
			size = *s.limit
		}
		current := 1
		if s.offset != nil && size > 0 {
			current = (*s.offset / size) + 1
		}
		body["page"] = map[string]any{
			"current": current,
			"size":    size,
		}
	}
	return body
}

// FetchPage executes the ontology query and returns a single typed PageResult[T].
func (s *ObjectSet[T]) FetchPage(ctx context.Context) (*PageResult[T], error) {
	defaultCurrent := 1
	defaultSize := 20
	if s.limit != nil {
		defaultSize = *s.limit
		if s.offset != nil && defaultSize > 0 {
			defaultCurrent = (*s.offset / defaultSize) + 1
		}
	}
	if s.forceEmpty {
		zero := int64(0)
		noMore := false
		return &PageResult[T]{
			Records:       []T{},
			Total:         0,
			ExactTotal:    &zero,
			HasExactTotal: true,
			HasMore:       &noMore,
			Current:       defaultCurrent,
			Size:          defaultSize,
		}, nil
	}
	body := s.buildQueryBody(nil)
	var raw rawQueryResponse[T]
	if _, err := s.client.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query", body, nil, &raw); err != nil {
		return nil, err
	}
	return raw.toPageResult(defaultCurrent, defaultSize), nil
}

// Get fetches a single object instance by primary key.
// Returns a 404 *Error (osdk.IsNotFound) if no matching record exists.
func (s *ObjectSet[T]) Get(ctx context.Context, primaryKey string) (*T, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	pk := strings.TrimSpace(primaryKey)
	if pk == "" {
		return nil, errors.New("osdk: primaryKey is required")
	}
	page, err := s.PrimaryKey(pk).Limit(1).FetchPage(ctx)
	if err != nil {
		return nil, err
	}
	if len(page.Records) == 0 {
		return nil, &Error{
			StatusCode: http.StatusNotFound,
			Code:       "NOT_FOUND",
			Message:    fmt.Sprintf("%s %q not found", s.objectName, pk),
		}
	}
	rec := page.Records[0]
	return &rec, nil
}

// FetchAll paginates through all matching records and returns them as a flat slice.
func (s *ObjectSet[T]) FetchAll(ctx context.Context) ([]T, error) {
	if s.forceEmpty {
		return []T{}, nil
	}
	pageSize := 100
	if s.limit != nil && *s.limit > 0 {
		pageSize = *s.limit
	}
	current := 1
	if s.offset != nil && *s.offset > 0 {
		current = (*s.offset / pageSize) + 1
	}

	var all []T
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body := s.buildQueryBody(map[string]any{
			"current": current,
			"size":    pageSize,
		})
		var raw rawQueryResponse[T]
		if _, err := s.client.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query", body, nil, &raw); err != nil {
			return nil, err
		}
		page := raw.toPageResult(current, pageSize)
		all = append(all, page.Records...)
		if len(page.Records) == 0 || (page.HasMore != nil && !*page.HasMore) || len(page.Records) < pageSize {
			break
		}
		if page.HasExactTotal && int64(len(all)) >= page.Total {
			break
		}
		current++
	}
	if all == nil {
		return []T{}, nil
	}
	return all, nil
}

// PageIterator lazily streams records from an ObjectSet page-by-page without loading the entire dataset into memory.
type PageIterator[T any] struct {
	ctx        context.Context
	set        *ObjectSet[T]
	pageSize   int
	current    int
	buf        []T
	idx        int
	yielded    int64
	done       bool
	err        error
	hasCurrent bool
	currItem   T
}

// Iterate creates a lazy PageIterator streaming matching records in pages of pageSize.
// When pageSize <= 0, it falls back to the ObjectSet limit or 100.
func (s *ObjectSet[T]) Iterate(ctx context.Context, pageSize int) *PageIterator[T] {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.client == nil {
		return &PageIterator[T]{
			ctx:  ctx,
			done: true,
			err:  errors.New("osdk: ObjectSet is nil"),
		}
	}
	if s.forceEmpty {
		return &PageIterator[T]{
			ctx:  ctx,
			set:  s,
			done: true,
		}
	}
	ps := pageSize
	if ps <= 0 {
		if s.limit != nil && *s.limit > 0 {
			ps = *s.limit
		} else {
			ps = 100
		}
	}
	startPage := 1
	if s.offset != nil && *s.offset > 0 {
		startPage = (*s.offset / ps) + 1
	}
	return &PageIterator[T]{
		ctx:      ctx,
		set:      s.clone(),
		pageSize: ps,
		current:  startPage,
	}
}

// Next advances the iterator to the next record, fetching the next page only when needed.
// It returns false when iteration is complete or an error occurs (check Err()).
func (it *PageIterator[T]) Next() bool {
	if it == nil || it.err != nil {
		return false
	}
	if it.idx < len(it.buf) {
		it.currItem = it.buf[it.idx]
		it.idx++
		it.hasCurrent = true
		return true
	}
	if it.done {
		it.hasCurrent = false
		return false
	}
	if err := it.ctx.Err(); err != nil {
		it.err = err
		it.done = true
		it.hasCurrent = false
		return false
	}

	body := it.set.buildQueryBody(map[string]any{
		"current": it.current,
		"size":    it.pageSize,
	})
	var raw rawQueryResponse[T]
	if _, err := it.set.client.doJSON(it.ctx, http.MethodPost, "/api/v1/ontology/query", body, nil, &raw); err != nil {
		it.err = err
		it.done = true
		it.hasCurrent = false
		return false
	}
	page := raw.toPageResult(it.current, it.pageSize)
	if len(page.Records) == 0 {
		it.done = true
		it.hasCurrent = false
		return false
	}
	it.buf = page.Records
	it.currItem = it.buf[0]
	it.idx = 1
	it.hasCurrent = true
	it.yielded += int64(len(page.Records))
	it.current++
	if (page.HasMore != nil && !*page.HasMore) || len(page.Records) < it.pageSize {
		it.done = true
	} else if page.HasExactTotal && it.yielded >= page.Total {
		it.done = true
	}
	return true
}

// Item returns the current record positioned by the most recent successful Next() call.
func (it *PageIterator[T]) Item() T {
	if it == nil || !it.hasCurrent {
		var zero T
		return zero
	}
	return it.currItem
}

// Err returns the first error encountered during iteration, if any.
func (it *PageIterator[T]) Err() error {
	if it == nil {
		return nil
	}
	return it.err
}

// Count returns the total number of records matching the current ObjectSet filters.
func (s *ObjectSet[T]) Count(ctx context.Context) (int64, error) {
	if s.forceEmpty {
		return 0, nil
	}
	body := s.buildQueryBody(map[string]any{
		"current":    1,
		"size":       1,
		"countTotal": true,
	})
	var raw rawQueryResponse[map[string]any]
	if _, err := s.client.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query", body, nil, &raw); err != nil {
		return 0, err
	}
	return raw.toPageResult(1, 1).Total, nil
}

// Aggregate executes a typed grouped aggregation query against POST /api/v1/ontology/query,
// decoding each aggregation row directly into Row with json.Decoder.UseNumber() enabled.
func Aggregate[Row any, Source any](
	ctx context.Context,
	src ObjectSetSource[Source],
	groupBy []string,
	aggs []AggregateSpec,
) (*PageResult[Row], error) {
	set := unwrapObjectSet(src)
	if set == nil || set.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	if set.forceEmpty {
		zero := int64(0)
		noMore := false
		return &PageResult[Row]{
			Records:       []Row{},
			Total:         0,
			ExactTotal:    &zero,
			HasExactTotal: true,
			HasMore:       &noMore,
			Current:       1,
			Size:          20,
		}, nil
	}
	body := set.buildQueryBody(nil)
	if len(groupBy) > 0 {
		gb := make([]map[string]any, 0, len(groupBy))
		for _, field := range groupBy {
			if strings.TrimSpace(field) != "" {
				gb = append(gb, map[string]any{"propertyApiName": field})
			}
		}
		body["groupBy"] = gb
	}
	if len(aggs) > 0 {
		// Emit both "aggregations" (backend QuerySpec) and "aggregates" (TCK mock compatibility).
		body["aggregations"] = aggs
		body["aggregates"] = aggs
	}

	var raw rawQueryResponse[Row]
	if _, err := set.client.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query", body, nil, &raw); err != nil {
		return nil, err
	}
	return raw.toPageResult(1, 20), nil
}

// Aggregate executes a grouped aggregation query against POST /api/v1/ontology/query.
func (s *ObjectSet[T]) Aggregate(
	ctx context.Context,
	groupBy []string,
	aggs []AggregateSpec,
) (*PageResult[map[string]any], error) {
	return Aggregate[map[string]any](ctx, s, groupBy, aggs)
}

// Traverse navigates a LinkType from a specific source object instance primaryKey and decodes
// each joined target object directly into Target with json.Decoder.UseNumber() enabled.
func Traverse[Target any, Source any](
	ctx context.Context,
	src ObjectSetSource[Source],
	linkName string,
	primaryKey string,
) (*PageResult[Target], error) {
	set := unwrapObjectSet(src)
	if set == nil || set.client == nil {
		return nil, errors.New("osdk: ObjectSet is nil")
	}
	joinSpec := map[string]any{
		"linkName":   linkName,
		"alias":      linkName,
		"projection": map[string]any{"all": true},
	}
	if len(set.selected) > 0 {
		joinSpec["projection"] = map[string]any{"propertyApiNames": set.selected}
	}
	if filterWire := buildFilterWire(set.filters); filterWire != nil {
		joinSpec["filters"] = filterWire
	}
	if set.limit != nil || set.offset != nil {
		size := 20
		if set.limit != nil {
			size = *set.limit
		}
		current := 1
		if set.offset != nil && size > 0 {
			current = (*set.offset / size) + 1
		}
		joinSpec["page"] = map[string]any{"current": current, "size": size}
	}

	body := map[string]any{
		"objectName":      set.objectName,
		"primaryKeyValue": primaryKey,
		"joins":           []map[string]any{joinSpec},
	}

	var raw rawQueryResponse[map[string]json.RawMessage]
	if _, err := set.client.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query", body, nil, &raw); err != nil {
		return nil, err
	}

	page := raw.toPageResult(1, 20)
	joined := make([]Target, 0)
	for _, rec := range page.Records {
		rawTarget, ok := rec[linkName]
		if !ok {
			continue
		}
		trimmed := bytes.TrimSpace(rawTarget)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		switch trimmed[0] {
		case '[':
			var elems []json.RawMessage
			if err := json.Unmarshal(trimmed, &elems); err != nil {
				return nil, fmt.Errorf("osdk: decode traversed %q array: %w", linkName, err)
			}
			for _, elem := range elems {
				et := bytes.TrimSpace(elem)
				if len(et) == 0 || bytes.Equal(et, []byte("null")) {
					continue
				}
				var item Target
				if err := decodeJSONWithNumber(et, &item); err != nil {
					return nil, fmt.Errorf("osdk: decode traversed %q record: %w", linkName, err)
				}
				joined = append(joined, item)
			}
		case '{':
			var item Target
			if err := decodeJSONWithNumber(trimmed, &item); err != nil {
				return nil, fmt.Errorf("osdk: decode traversed %q record: %w", linkName, err)
			}
			joined = append(joined, item)
		}
	}

	n := int64(len(joined))
	noMore := false
	return &PageResult[Target]{
		Records:          joined,
		Total:            n,
		ExactTotal:       &n,
		HasExactTotal:    true,
		HasMore:          &noMore,
		Current:          1,
		Size:             len(joined),
		MaskedProperties: raw.MaskedProperties,
		Warnings:         raw.Warnings,
	}, nil
}

// Traverse navigates a LinkType from a specific source object instance primaryKey.
func (s *ObjectSet[T]) Traverse(
	ctx context.Context,
	linkName string,
	primaryKey string,
) (*PageResult[map[string]any], error) {
	return Traverse[map[string]any](ctx, s, linkName, primaryKey)
}

// SearchAround performs a collection-level link traversal across all records matched by source,
// collects the unique linked target primary keys, and returns a new *ObjectSet[Target]
// pre-filtered with In(targetPrimaryKeyField, pks). If zero links match (or source is empty),
// it returns a short-circuited empty *ObjectSet[Target] that avoids redundant HTTP queries.
func SearchAround[Target any, Source any](
	ctx context.Context,
	source ObjectSetSource[Source],
	linkName string,
	targetObjectName string,
	targetPrimaryKeyField string,
) (*ObjectSet[Target], error) {
	src := unwrapObjectSet(source)
	if src == nil || src.client == nil {
		return nil, errors.New("osdk: source ObjectSet is nil")
	}
	if strings.TrimSpace(linkName) == "" {
		return nil, errors.New("osdk: linkName is required")
	}
	if strings.TrimSpace(targetObjectName) == "" {
		return nil, errors.New("osdk: targetObjectName is required")
	}
	if strings.TrimSpace(targetPrimaryKeyField) == "" {
		return nil, errors.New("osdk: targetPrimaryKeyField is required")
	}
	if src.forceEmpty {
		return &ObjectSet[Target]{
			client:     src.client,
			objectName: targetObjectName,
			forceEmpty: true,
		}, nil
	}

	pageSize := 200
	if src.limit != nil && *src.limit > 0 {
		pageSize = *src.limit
	}
	current := 1
	if src.offset != nil && *src.offset > 0 {
		current = (*src.offset / pageSize) + 1
	}

	joinSpec := map[string]any{
		"linkName":   linkName,
		"alias":      linkName,
		"projection": map[string]any{"propertyApiNames": []string{targetPrimaryKeyField}},
	}

	seen := make(map[string]struct{})
	stringPKs := make([]string, 0)
	anyPKs := make([]any, 0)
	allStrings := true

	collectTargetObj := func(rawObj []byte) error {
		var m map[string]any
		if err := decodeJSONWithNumber(rawObj, &m); err != nil {
			return fmt.Errorf("osdk: decode search-around %q target: %w", linkName, err)
		}
		rawPK, ok := m[targetPrimaryKeyField]
		if !ok || rawPK == nil {
			return nil
		}
		var keyStr string
		switch v := rawPK.(type) {
		case string:
			keyStr = v
		case json.Number:
			keyStr = v.String()
			allStrings = false
		default:
			keyStr = fmt.Sprint(v)
			allStrings = false
		}
		if keyStr == "" {
			return nil
		}
		if _, dup := seen[keyStr]; dup {
			return nil
		}
		seen[keyStr] = struct{}{}
		stringPKs = append(stringPKs, keyStr)
		anyPKs = append(anyPKs, rawPK)
		return nil
	}

	var fetched int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body := src.buildQueryBody(map[string]any{
			"current": current,
			"size":    pageSize,
		})
		body["joins"] = []map[string]any{joinSpec}

		var raw rawQueryResponse[map[string]json.RawMessage]
		if _, err := src.client.doJSON(ctx, http.MethodPost, "/api/v1/ontology/query", body, nil, &raw); err != nil {
			return nil, err
		}
		page := raw.toPageResult(current, pageSize)
		for _, rec := range page.Records {
			rawTarget, ok := rec[linkName]
			if !ok {
				continue
			}
			trimmed := bytes.TrimSpace(rawTarget)
			if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
				continue
			}
			switch trimmed[0] {
			case '[':
				var elems []json.RawMessage
				if err := json.Unmarshal(trimmed, &elems); err != nil {
					return nil, fmt.Errorf("osdk: decode search-around %q array: %w", linkName, err)
				}
				for _, elem := range elems {
					et := bytes.TrimSpace(elem)
					if len(et) == 0 || bytes.Equal(et, []byte("null")) {
						continue
					}
					if err := collectTargetObj(et); err != nil {
						return nil, err
					}
				}
			case '{':
				if err := collectTargetObj(trimmed); err != nil {
					return nil, err
				}
			}
		}

		fetched += int64(len(page.Records))
		if len(page.Records) == 0 || (page.HasMore != nil && !*page.HasMore) || len(page.Records) < pageSize {
			break
		}
		if page.HasExactTotal && fetched >= page.Total {
			break
		}
		current++
	}

	if len(stringPKs) == 0 {
		return &ObjectSet[Target]{
			client:     src.client,
			objectName: targetObjectName,
			forceEmpty: true,
		}, nil
	}
	if allStrings {
		return NewObjectSet[Target](src.client, targetObjectName).Where(In(targetPrimaryKeyField, stringPKs)), nil
	}
	return NewObjectSet[Target](src.client, targetObjectName).Where(In(targetPrimaryKeyField, anyPKs)), nil
}
