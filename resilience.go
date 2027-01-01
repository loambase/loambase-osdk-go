package osdk

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	randv2 "math/rand/v2"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMaxRetries = 2
	defaultBaseDelay  = 250 * time.Millisecond
	defaultMaxDelay   = 5 * time.Second
)

// RetryConfig configures safe automatic retries with exponential backoff and jitter.
// Zero values use defaults (MaxRetries=2, BaseDelay=250ms, MaxDelay=5s).
// Set MaxRetries < 0 or Config.DisableRetry = true to disable retries completely.
type RetryConfig struct {
	MaxRetries    int
	BaseDelay     time.Duration
	MaxDelay      time.Duration
	DisableJitter bool
}

type resolvedRetryConfig struct {
	maxRetries    int
	baseDelay     time.Duration
	maxDelay      time.Duration
	disableJitter bool
}

func resolveRetryConfig(cfg Config) resolvedRetryConfig {
	if cfg.DisableRetry || (cfg.Retry != nil && cfg.Retry.MaxRetries < 0) {
		return resolvedRetryConfig{maxRetries: 0}
	}
	res := resolvedRetryConfig{
		maxRetries: defaultMaxRetries,
		baseDelay:  defaultBaseDelay,
		maxDelay:   defaultMaxDelay,
	}
	if cfg.Retry != nil {
		if cfg.Retry.MaxRetries > 0 {
			res.maxRetries = cfg.Retry.MaxRetries
		}
		if cfg.Retry.BaseDelay > 0 {
			res.baseDelay = cfg.Retry.BaseDelay
		}
		if cfg.Retry.MaxDelay > 0 {
			res.maxDelay = cfg.Retry.MaxDelay
		}
		res.disableJitter = cfg.Retry.DisableJitter
	}
	if res.maxDelay < res.baseDelay {
		res.maxDelay = res.baseDelay
	}
	return res
}

// RequestEvent describes an outgoing HTTP attempt observed by RequestObserver.
type RequestEvent struct {
	Method      string
	URL         string
	Path        string
	Attempt     int
	Traceparent string
	TraceID     string
	Headers     http.Header
}

// ResponseEvent describes a completed HTTP response observed by RequestObserver.
type ResponseEvent struct {
	Method      string
	URL         string
	Path        string
	Attempt     int
	StatusCode  int
	Duration    time.Duration
	Traceparent string
	TraceID     string
	Headers     http.Header
}

// ErrorEvent describes a failed HTTP attempt observed by RequestObserver.
type ErrorEvent struct {
	Method      string
	URL         string
	Path        string
	Attempt     int
	StatusCode  int
	Duration    time.Duration
	Traceparent string
	TraceID     string
	Err         error
	WillRetry   bool
}

// RequestObserver provides optional lifecycle hooks for logging, metrics, and tracing.
type RequestObserver struct {
	OnRequest  func(ctx context.Context, ev RequestEvent)
	OnResponse func(ctx context.Context, ev ResponseEvent)
	OnError    func(ctx context.Context, ev ErrorEvent)
}

// GenerateTraceparent creates a valid random W3C traceparent header ("00-<32hex>-<16hex>-01").
func GenerateTraceparent() string {
	var traceBytes [16]byte
	var spanBytes [8]byte
	_, _ = rand.Read(traceBytes[:])
	_, _ = rand.Read(spanBytes[:])
	return fmt.Sprintf("00-%s-%s-01", hex.EncodeToString(traceBytes[:]), hex.EncodeToString(spanBytes[:]))
}

// ExtractTraceIDFromTraceparent extracts the 32-hex trace-id from a W3C traceparent header.
func ExtractTraceIDFromTraceparent(traceparent string) string {
	parts := strings.Split(strings.TrimSpace(traceparent), "-")
	if len(parts) < 4 {
		return ""
	}
	traceID := strings.ToLower(strings.TrimSpace(parts[1]))
	if len(traceID) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(traceID); err != nil {
		return ""
	}
	return traceID
}

func isRetrySafeRequest(method, path string, headers http.Header) bool {
	upperMethod := strings.ToUpper(strings.TrimSpace(method))
	switch upperMethod {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if headers != nil && strings.TrimSpace(headers.Get("Idempotency-Key")) != "" {
		return true
	}
	if upperMethod != http.MethodPost {
		return false
	}
	cleanPath := path
	if idx := strings.IndexByte(cleanPath, '?'); idx >= 0 {
		cleanPath = cleanPath[:idx]
	}
	cleanPath = strings.TrimRight(cleanPath, "/")
	switch {
	case strings.HasSuffix(cleanPath, "/query"),
		strings.Contains(cleanPath, "/query:"),
		strings.HasSuffix(cleanPath, ":query"),
		strings.HasSuffix(cleanPath, ":evaluate"),
		strings.HasSuffix(cleanPath, ":evaluate-batch"),
		strings.HasSuffix(cleanPath, "/explain"),
		strings.HasSuffix(cleanPath, "/dashboard/query"),
		strings.HasSuffix(cleanPath, "/slices"),
		strings.HasSuffix(cleanPath, ":convert-unit"):
		return true
	default:
		return false
	}
}

func isRetryableStatusCode(statusCode int) bool {
	switch statusCode {
	case http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func isTransientNetworkError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

func parseRetryAfter(val string, now time.Time) (time.Duration, bool) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return 0, false
	}
	if secs, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(secs) && !math.IsInf(secs, 0) {
		if secs < 0 {
			secs = 0
		}
		return time.Duration(secs * float64(time.Second)), true
	}
	if parsed, err := http.ParseTime(trimmed); err == nil {
		d := parsed.Sub(now)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

func (rc resolvedRetryConfig) computeBackoff(attempt int, retryAfterHeader string, now time.Time) time.Duration {
	if d, ok := parseRetryAfter(retryAfterHeader, now); ok {
		if rc.maxDelay > 0 && d > rc.maxDelay {
			return rc.maxDelay
		}
		return d
	}

	delay := rc.baseDelay
	if delay <= 0 {
		delay = defaultBaseDelay
	}
	for i := 0; i < attempt; i++ {
		if rc.maxDelay > 0 && delay >= rc.maxDelay/2 {
			delay = rc.maxDelay
			break
		}
		delay *= 2
	}
	if rc.maxDelay > 0 && delay > rc.maxDelay {
		delay = rc.maxDelay
	}
	if !rc.disableJitter && delay > 0 {
		half := delay / 2
		if half > 0 {
			delay = half + time.Duration(randv2.Int64N(int64(half)+1))
		}
	}
	return delay
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// NewClientFromEnv creates a LoamBase OSDK Client from standard LOAMBASE_* environment variables.
// Supported variables:
//   - LOAMBASE_BASE_URL (or LOAMBASE_URL)
//   - LOAMBASE_TOKEN (or LOAMBASE_API_TOKEN)
//   - LOAMBASE_CLIENT_ID, LOAMBASE_CLIENT_SECRET, LOAMBASE_TOKEN_URL, LOAMBASE_OAUTH_SCOPE
//   - LOAMBASE_WORKSPACE_ID, LOAMBASE_TENANT_ID
//   - LOAMBASE_TIMEOUT_MS (or LOAMBASE_TIMEOUT)
//   - LOAMBASE_MAX_RETRIES
func NewClientFromEnv(opts ...func(*Config)) (*Client, error) {
	return NewClientFromLookup(os.Getenv, opts...)
}

// NewClientFromLookup creates a LoamBase OSDK Client using a custom env lookup function (ideal for unit tests).
func NewClientFromLookup(lookup func(string) string, opts ...func(*Config)) (*Client, error) {
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(lookup(k)); v != "" {
				return v
			}
		}
		return ""
	}

	cfg := Config{
		BaseURL:     get("LOAMBASE_BASE_URL", "LOAMBASE_URL"),
		Token:       get("LOAMBASE_TOKEN", "LOAMBASE_API_TOKEN"),
		WorkspaceID: get("LOAMBASE_WORKSPACE_ID"),
		TenantID:    get("LOAMBASE_TENANT_ID"),
	}

	if msRaw := get("LOAMBASE_TIMEOUT_MS"); msRaw != "" {
		if ms, err := strconv.ParseInt(msRaw, 10, 64); err == nil && ms > 0 {
			cfg.Timeout = time.Duration(ms) * time.Millisecond
		}
	} else if durRaw := get("LOAMBASE_TIMEOUT"); durRaw != "" {
		if d, err := time.ParseDuration(durRaw); err == nil && d > 0 {
			cfg.Timeout = d
		} else if secs, err := strconv.ParseFloat(durRaw, 64); err == nil && secs > 0 {
			cfg.Timeout = time.Duration(secs * float64(time.Second))
		}
	}

	if retriesRaw := get("LOAMBASE_MAX_RETRIES"); retriesRaw != "" {
		if n, err := strconv.Atoi(retriesRaw); err == nil {
			if n <= 0 {
				cfg.DisableRetry = true
			} else {
				cfg.Retry = &RetryConfig{MaxRetries: n}
			}
		}
	}

	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, errors.New("osdk: LOAMBASE_BASE_URL (or LOAMBASE_URL) is required")
	}

	if cfg.TokenProvider == nil && strings.TrimSpace(cfg.Token) == "" {
		clientID := get("LOAMBASE_CLIENT_ID")
		clientSecret := get("LOAMBASE_CLIENT_SECRET")
		if clientID != "" && clientSecret != "" {
			tokenURL := get("LOAMBASE_TOKEN_URL")
			if tokenURL == "" {
				tokenURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/") + "/api/v1/iam/oauth/token"
			}
			sp, err := NewServicePrincipalTokenProvider(ServicePrincipalConfig{
				TokenURL:     tokenURL,
				ClientID:     clientID,
				ClientSecret: clientSecret,
				Scope:        get("LOAMBASE_OAUTH_SCOPE", "LOAMBASE_SCOPE"),
				TenantID:     cfg.TenantID,
				HTTPClient:   cfg.HTTPClient,
			})
			if err != nil {
				return nil, err
			}
			cfg.TokenProvider = sp
		}
	}

	return NewClient(cfg)
}

// SchemaVerificationResult reports whether the live Ontology schema matches the generated SDK fingerprint.
type SchemaVerificationResult struct {
	Compatible          bool   `json:"compatible"`
	ExpectedFingerprint string `json:"expectedFingerprint"`
	LiveFingerprint     string `json:"liveFingerprint"`
	ObjectCount         int    `json:"objectCount"`
	FunctionCount       int    `json:"functionCount"`
}

// VerifySchema fetches GET /api/v1/ontology/sdk/schema (falling back to /object-types/schemas + /functions
// on 404), computes its canonical fingerprint, and compares it against expectedFingerprint.
func (c *Client) VerifySchema(ctx context.Context, expectedFingerprint string) (*SchemaVerificationResult, error) {
	if c == nil {
		return nil, errors.New("osdk: client is nil")
	}
	schema, err := c.GetSchema(ctx)
	if err != nil {
		return nil, err
	}
	live := ComputeSchemaFingerprint(schema)
	expected := strings.TrimSpace(expectedFingerprint)
	return &SchemaVerificationResult{
		Compatible:          expected != "" && strings.EqualFold(expected, live),
		ExpectedFingerprint: expected,
		LiveFingerprint:     live,
		ObjectCount:         len(extractSchemaMapSlice(schema, "objectTypes", "objects", "records")),
		FunctionCount:       len(extractSchemaMapSlice(schema, "functions")),
	}, nil
}

type schemaFingerprintObject struct {
	Name    string   `json:"name"`
	PK      string   `json:"pk"`
	Props   []string `json:"props"`
	Links   []string `json:"links"`
	Metrics []string `json:"metrics"`
	Actions []string `json:"actions"`
}

type schemaFingerprintPayload struct {
	Objects   []schemaFingerprintObject `json:"objects"`
	Functions []string                  `json:"functions"`
}

// ComputeSchemaFingerprint computes the deterministic 12-char lowercase hex SHA-256 fingerprint
// of an Ontology schema document, matching the canonical OSDK computeSchemaFingerprint algorithm byte-for-byte.
func ComputeSchemaFingerprint(schema map[string]any) string {
	rawObjects := extractSchemaMapSlice(schema, "objectTypes", "objects", "records")
	objects := make([]schemaFingerprintObject, 0, len(rawObjects))
	for _, ot := range rawObjects {
		name := firstNonEmptySchemaString(ot, "name", "objectName", "apiName", "id")
		if name == "" {
			continue
		}
		pk := firstNonEmptySchemaString(ot, "primaryKeyProperty", "primaryKey")
		rawProps := extractSchemaMapSlice(ot, "properties")
		if pk == "" {
			for _, p := range rawProps {
				if b, ok := p["primaryKey"].(bool); ok && b {
					pk = firstNonEmptySchemaString(p, "propertyApiName", "apiName")
					if pk != "" {
						break
					}
				}
			}
		}

		props := make([]string, 0, len(rawProps))
		for _, p := range rawProps {
			apiName := firstNonEmptySchemaString(p, "propertyApiName", "apiName")
			dt := strings.ToUpper(firstNonEmptySchemaString(p, "dataType"))
			if dt == "" {
				dt = "STRING"
			}
			vt := firstNonEmptySchemaString(p, "valueTypeRef", "valueTypeName")
			writable := "rw"
			if w, ok := p["writable"].(bool); ok && !w {
				writable = "ro"
			} else if strings.EqualFold(firstNonEmptySchemaString(p, "propertyKind"), "DERIVED") {
				writable = "ro"
			}
			entry := fmt.Sprintf("%s:%s:%s:%s", apiName, dt, vt, writable)
			if entry != "" {
				props = append(props, entry)
			}
		}
		sort.Strings(props)

		rawLinks := extractSchemaMapSlice(ot, "links")
		links := make([]string, 0, len(rawLinks))
		for _, l := range rawLinks {
			linkName := firstNonEmptySchemaString(l, "linkName", "apiName")
			target := firstNonEmptySchemaString(l, "targetObjectName", "relatedObjectName")
			entry := fmt.Sprintf("%s->%s", linkName, target)
			if entry != "" {
				links = append(links, entry)
			}
		}
		sort.Strings(links)

		rawMetrics := extractSchemaMapSlice(ot, "metrics")
		metrics := make([]string, 0, len(rawMetrics))
		for _, m := range rawMetrics {
			mName := firstNonEmptySchemaString(m, "metricApiName", "apiName")
			mType := strings.ToUpper(firstNonEmptySchemaString(m, "metricType"))
			if mType == "" {
				mType = "BASE"
			}
			entry := fmt.Sprintf("%s:%s", mName, mType)
			if entry != "" {
				metrics = append(metrics, entry)
			}
		}
		sort.Strings(metrics)

		rawActions := extractSchemaMapSlice(ot, "actions")
		actions := make([]string, 0, len(rawActions))
		for _, a := range rawActions {
			aName := firstNonEmptySchemaString(a, "apiName", "name")
			binding := strings.ToUpper(firstNonEmptySchemaString(a, "bindingType", "bindingMode"))
			if binding == "" {
				binding = "SINGLE_INSTANCE"
			}
			entry := fmt.Sprintf("%s:%s", aName, binding)
			if entry != "" {
				actions = append(actions, entry)
			}
		}
		sort.Strings(actions)

		objects = append(objects, schemaFingerprintObject{
			Name:    name,
			PK:      pk,
			Props:   props,
			Links:   links,
			Metrics: metrics,
			Actions: actions,
		})
	}
	sort.Slice(objects, func(i, j int) bool {
		return objects[i].Name < objects[j].Name
	})

	rawFuncs := extractSchemaMapSlice(schema, "functions")
	functions := make([]string, 0, len(rawFuncs))
	for _, f := range rawFuncs {
		apiName := firstNonEmptySchemaString(f, "apiName", "name")
		scope := strings.ToUpper(firstNonEmptySchemaString(f, "scopeType"))
		if scope == "" {
			scope = "GLOBAL"
		}
		target := firstNonEmptySchemaString(f, "targetObjectName")
		entry := fmt.Sprintf("%s:%s:%s", apiName, scope, target)
		if entry != "" {
			functions = append(functions, entry)
		}
	}
	sort.Strings(functions)

	payload := schemaFingerprintPayload{
		Objects:   objects,
		Functions: functions,
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
	canonical := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))

	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])[:12]
}

func extractSchemaMapSlice(m map[string]any, keys ...string) []map[string]any {
	if m == nil {
		return nil
	}
	for _, k := range keys {
		raw, ok := m[k]
		if !ok || raw == nil {
			continue
		}
		switch s := raw.(type) {
		case []map[string]any:
			return s
		case []any:
			out := make([]map[string]any, 0, len(s))
			for _, item := range s {
				if mp, ok := item.(map[string]any); ok {
					out = append(out, mp)
				}
			}
			return out
		}
	}
	return nil
}

func firstNonEmptySchemaString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		raw, ok := m[k]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case string:
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		case json.Number:
			if trimmed := strings.TrimSpace(v.String()); trimmed != "" {
				return trimmed
			}
		default:
			if trimmed := strings.TrimSpace(fmt.Sprint(v)); trimmed != "" && trimmed != "<nil>" {
				return trimmed
			}
		}
	}
	return ""
}
