package osdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const defaultHTTPTimeout = 60 * time.Second

// TokenProvider supplies bearer access tokens for authenticating LoamBase API requests.
type TokenProvider interface {
	Token(ctx context.Context) (string, error)
}

// PatTokenProvider supplies a static Personal Access Token (PAT) or bearer JWT.
type PatTokenProvider struct {
	token string
}

// NewPatTokenProvider creates a static TokenProvider backed by a PAT or JWT string.
func NewPatTokenProvider(token string) *PatTokenProvider {
	return &PatTokenProvider{token: strings.TrimSpace(token)}
}

// Token returns the configured PAT token.
func (p *PatTokenProvider) Token(_ context.Context) (string, error) {
	if p == nil || p.token == "" {
		return "", errors.New("osdk: empty PAT token")
	}
	return p.token, nil
}

// ServicePrincipalConfig configures an OAuth2 client_credentials TokenProvider.
type ServicePrincipalConfig struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	Scope        string
	TenantID     string
	HTTPClient   *http.Client
	RefreshSkew  time.Duration
}

// ServicePrincipalTokenProvider fetches and caches OAuth2 client_credentials tokens
// in a concurrency-safe manner using sync.RWMutex.
type ServicePrincipalTokenProvider struct {
	tokenURL     string
	clientID     string
	clientSecret string
	scope        string
	tenantID     string
	httpClient   *http.Client
	refreshSkew  time.Duration
	now          func() time.Time

	mu          sync.RWMutex
	accessToken string
	expiresAt   time.Time
}

// NewServicePrincipalTokenProvider validates cfg and constructs a concurrency-safe
// OAuth2 client_credentials TokenProvider with in-memory token caching and refresh.
func NewServicePrincipalTokenProvider(cfg ServicePrincipalConfig) (*ServicePrincipalTokenProvider, error) {
	tokenURL := strings.TrimSpace(cfg.TokenURL)
	if tokenURL == "" {
		return nil, errors.New("osdk: ServicePrincipalConfig.TokenURL is required")
	}
	if _, err := url.ParseRequestURI(tokenURL); err != nil {
		return nil, fmt.Errorf("osdk: invalid TokenURL %q: %w", tokenURL, err)
	}
	if strings.TrimSpace(cfg.ClientID) == "" {
		return nil, errors.New("osdk: ServicePrincipalConfig.ClientID is required")
	}
	if strings.TrimSpace(cfg.ClientSecret) == "" {
		return nil, errors.New("osdk: ServicePrincipalConfig.ClientSecret is required")
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	skew := cfg.RefreshSkew
	if skew <= 0 {
		skew = 30 * time.Second
	}
	return &ServicePrincipalTokenProvider{
		tokenURL:     tokenURL,
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		scope:        strings.TrimSpace(cfg.Scope),
		tenantID:     strings.TrimSpace(cfg.TenantID),
		httpClient:   httpClient,
		refreshSkew:  skew,
		now:          time.Now,
	}, nil
}

// Invalidate clears any cached access token so the next Token call refreshes immediately.
func (p *ServicePrincipalTokenProvider) Invalidate() {
	p.mu.Lock()
	p.accessToken = ""
	p.expiresAt = time.Time{}
	p.mu.Unlock()
}

// Token returns a valid cached OAuth2 access token, or fetches a fresh one if absent or expiring.
func (p *ServicePrincipalTokenProvider) Token(ctx context.Context) (string, error) {
	p.mu.RLock()
	if p.accessToken != "" && p.now().Before(p.expiresAt) {
		tok := p.accessToken
		p.mu.RUnlock()
		return tok, nil
	}
	p.mu.RUnlock()

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.accessToken != "" && p.now().Before(p.expiresAt) {
		return p.accessToken, nil
	}

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", p.clientID)
	form.Set("client_secret", p.clientSecret)
	if p.scope != "" {
		form.Set("scope", p.scope)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("osdk: build oauth token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if p.tenantID != "" {
		req.Header.Set("X-Tenant-Id", p.tenantID)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("osdk: oauth token request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("osdk: read oauth token response: %w", err)
	}
	traceID := resp.Header.Get("X-Trace-Id")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", parseAPIError(resp.StatusCode, raw, traceID)
	}

	payload, err := unwrapEnvelopePayload(resp.StatusCode, raw, traceID)
	if err != nil {
		return "", err
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(payload, &tokenResp); err != nil {
		return "", fmt.Errorf("osdk: decode oauth token response: %w", err)
	}
	accessToken := strings.TrimSpace(tokenResp.AccessToken)
	if accessToken == "" {
		return "", errors.New("osdk: oauth token response missing access_token")
	}

	ttl := time.Duration(tokenResp.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	effectiveTTL := ttl - p.refreshSkew
	if effectiveTTL <= 0 {
		effectiveTTL = ttl / 2
	}

	p.accessToken = accessToken
	p.expiresAt = p.now().Add(effectiveTTL)
	return accessToken, nil
}

// Config configures a LoamBase Ontology SDK Client.
type Config struct {
	BaseURL             string
	Token               string
	TokenProvider       TokenProvider
	WorkspaceID         string
	TenantID            string
	HTTPClient          *http.Client
	Timeout             time.Duration
	DefaultHeaders      map[string]string
	Retry               *RetryConfig
	DisableRetry        bool
	Observer            *RequestObserver
	TraceparentProvider func(context.Context) string
}

// Client is the root concurrency-safe HTTP client for LoamBase Foundry Ontology APIs.
type Client struct {
	baseURL             string
	tokenProvider       TokenProvider
	workspaceID         string
	tenantID            string
	httpClient          *http.Client
	defaultHeaders      map[string]string
	retry               resolvedRetryConfig
	observer            *RequestObserver
	traceparentProvider func(context.Context) string
	sleepFn             func(context.Context, time.Duration) error
	nowFn               func() time.Time

	actions     *ActionClient
	metrics     *MetricClient
	functions   *FunctionClient
	timeSeries  *TimeSeriesClient
	decision    *DecisionClient
	workflow    *WorkflowClient
	media       *MediaClient
	permissions *PermissionsClient
}

// NewClient validates cfg and creates a new LoamBase OSDK Client.
func NewClient(cfg Config) (*Client, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("osdk: Config.BaseURL is required")
	}
	if _, err := url.ParseRequestURI(baseURL); err != nil {
		return nil, fmt.Errorf("osdk: invalid BaseURL %q: %w", baseURL, err)
	}

	provider := cfg.TokenProvider
	if provider == nil && strings.TrimSpace(cfg.Token) != "" {
		provider = NewPatTokenProvider(cfg.Token)
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = defaultHTTPTimeout
		}
		httpClient = &http.Client{Timeout: timeout}
	}

	headersCopy := make(map[string]string, len(cfg.DefaultHeaders))
	for k, v := range cfg.DefaultHeaders {
		headersCopy[k] = v
	}

	c := &Client{
		baseURL:             baseURL,
		tokenProvider:       provider,
		workspaceID:         strings.TrimSpace(cfg.WorkspaceID),
		tenantID:            strings.TrimSpace(cfg.TenantID),
		httpClient:          httpClient,
		defaultHeaders:      headersCopy,
		retry:               resolveRetryConfig(cfg),
		observer:            cfg.Observer,
		traceparentProvider: cfg.TraceparentProvider,
		sleepFn:             sleepWithContext,
		nowFn:               time.Now,
	}
	c.actions = &ActionClient{client: c}
	c.metrics = &MetricClient{client: c}
	c.functions = &FunctionClient{client: c}
	c.timeSeries = &TimeSeriesClient{client: c}
	c.decision = &DecisionClient{client: c}
	c.workflow = &WorkflowClient{client: c}
	c.media = &MediaClient{client: c}
	c.permissions = &PermissionsClient{client: c, ttl: defaultPermissionsTTL, now: time.Now}
	return c, nil
}

// BaseURL returns the normalized base URL configured on this client.
func (c *Client) BaseURL() string { return c.baseURL }

// WorkspaceID returns the configured workspace ID header value.
func (c *Client) WorkspaceID() string { return c.workspaceID }

// TenantID returns the configured tenant ID header value.
func (c *Client) TenantID() string { return c.tenantID }

// Actions returns the Action 2PC lifecycle sub-client.
func (c *Client) Actions() *ActionClient { return c.actions }

// Metrics returns the Base and Derived Metric evaluation sub-client.
func (c *Client) Metrics() *MetricClient { return c.metrics }

// Functions returns the Hosted Function execution sub-client.
func (c *Client) Functions() *FunctionClient { return c.functions }

// TimeSeries returns the Time-Series Property query sub-client.
func (c *Client) TimeSeries() *TimeSeriesClient { return c.timeSeries }

// Decision returns the DMN Decision Model evaluation sub-client.
func (c *Client) Decision() *DecisionClient { return c.decision }

// Workflow returns the Workflow instance and human task sub-client.
func (c *Client) Workflow() *WorkflowClient { return c.workflow }

// Media returns the governed unstructured Media upload/stream/binding sub-client.
func (c *Client) Media() *MediaClient { return c.media }

// Permissions returns the cached RBAC and resource permission check sub-client.
func (c *Client) Permissions() *PermissionsClient { return c.permissions }

// ListValueTypes fetches all semantic ValueTypes registered in the workspace.
func (c *Client) ListValueTypes(ctx context.Context) ([]ValueTypeMeta, error) {
	var out []ValueTypeMeta
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/ontology/value-types", nil, nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return []ValueTypeMeta{}, nil
	}
	return out, nil
}

// GetSchema fetches the workspace Ontology schema document via GET /api/v1/ontology/sdk/schema
// (with 404 fallback to GET /api/v1/ontology/object-types/schemas?includeComputed=true&includeActions=true
// + GET /api/v1/ontology/functions, and legacy GET /api/v1/ontology/schema).
func (c *Client) GetSchema(ctx context.Context) (map[string]any, error) {
	return c.fetchSDKSchema(ctx)
}

func isSchemaFallbackError(err error) bool {
	if IsNotFound(err) {
		return true
	}
	var apiErr *Error
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusMethodNotAllowed
}

func decodeSchemaDocument(raw json.RawMessage) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]any{}, nil
	}
	if trimmed[0] == '[' {
		var list []any
		if err := decodeJSONWithNumber(trimmed, &list); err != nil {
			return nil, err
		}
		return map[string]any{"objectTypes": list}, nil
	}
	var doc map[string]any
	if err := decodeJSONWithNumber(trimmed, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		doc = map[string]any{}
	}
	return doc, nil
}

func (c *Client) fetchSDKSchema(ctx context.Context) (map[string]any, error) {
	var raw json.RawMessage
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/ontology/sdk/schema", nil, nil, &raw); err == nil {
		return decodeSchemaDocument(raw)
	} else if !isSchemaFallbackError(err) {
		return nil, err
	}

	var schemasRaw json.RawMessage
	if _, err := c.doJSON(
		ctx,
		http.MethodGet,
		"/api/v1/ontology/object-types/schemas?includeComputed=true&includeActions=true",
		nil,
		nil,
		&schemasRaw,
	); err != nil {
		if isSchemaFallbackError(err) {
			var legacyRaw json.RawMessage
			if _, legErr := c.doJSON(ctx, http.MethodGet, "/api/v1/ontology/schema", nil, nil, &legacyRaw); legErr != nil {
				return nil, legErr
			}
			return decodeSchemaDocument(legacyRaw)
		}
		return nil, err
	}

	doc, err := decodeSchemaDocument(schemasRaw)
	if err != nil {
		return nil, err
	}

	if _, hasFunctions := doc["functions"]; !hasFunctions {
		var fnsRaw json.RawMessage
		if _, fnErr := c.doJSON(ctx, http.MethodGet, "/api/v1/ontology/functions?current=1&size=200", nil, nil, &fnsRaw); fnErr == nil {
			fnTrimmed := bytes.TrimSpace(fnsRaw)
			var rawList []any
			if len(fnTrimmed) > 0 && fnTrimmed[0] == '[' {
				_ = decodeJSONWithNumber(fnTrimmed, &rawList)
			} else if len(fnTrimmed) > 0 && fnTrimmed[0] == '{' {
				var page map[string]any
				if err := decodeJSONWithNumber(fnTrimmed, &page); err == nil {
					if recs, ok := page["records"].([]any); ok {
						rawList = recs
					}
				}
			}
			activeFns := make([]any, 0, len(rawList))
			for _, item := range rawList {
				mp, ok := item.(map[string]any)
				if !ok {
					continue
				}
				status := strings.ToUpper(strings.TrimSpace(fmt.Sprint(mp["status"])))
				if status == "DELETED" || status == "DISABLED" {
					continue
				}
				activeFns = append(activeFns, mp)
			}
			doc["functions"] = activeFns
		} else if !isSchemaFallbackError(fnErr) {
			return nil, fnErr
		} else {
			doc["functions"] = []any{}
		}
	}

	return doc, nil
}

func unwrapEnvelopePayload(statusCode int, raw []byte, headerTraceID string) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if trimmed[0] != '{' {
		return trimmed, nil
	}

	var envelope struct {
		Code json.RawMessage `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		return trimmed, nil
	}

	hasCode := len(bytes.TrimSpace(envelope.Code)) > 0
	if hasCode {
		codeStr := rawJSONCodeToString(envelope.Code)
		if !isSuccessEnvelopeCode(codeStr) {
			apiErr := parseAPIError(statusCode, trimmed, headerTraceID)
			if apiErr.Code == "" {
				apiErr.Code = codeStr
			}
			if apiErr.Message == "" {
				apiErr.Message = fmt.Sprintf("request failed with code %s", codeStr)
			}
			return nil, apiErr
		}
		if len(bytes.TrimSpace(envelope.Data)) > 0 {
			return bytes.TrimSpace(envelope.Data), nil
		}
	}

	return trimmed, nil
}

func isSuccessEnvelopeCode(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "", "0", "200", "201", "202", "OK", "SUCCESS":
		return true
	default:
		return false
	}
}

func (c *Client) doJSON(
	ctx context.Context,
	method string,
	path string,
	reqBody any,
	extraHeaders map[string]string,
	out any,
) (string, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	var bodyBytes []byte
	if reqBody != nil {
		var err error
		bodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return "", fmt.Errorf("osdk: marshal request body: %w", err)
		}
	}

	sleepFn := c.sleepFn
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}
	nowFn := c.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}

	fullURL := c.baseURL + path

	for attempt := 0; ; attempt++ {
		var bodyReader io.Reader
		if bodyBytes != nil {
			bodyReader = bytes.NewReader(bodyBytes)
		}

		req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
		if err != nil {
			return "", fmt.Errorf("osdk: create http request: %w", err)
		}

		for k, v := range c.defaultHeaders {
			req.Header.Set(k, v)
		}
		if req.Header.Get("Accept") == "" {
			req.Header.Set("Accept", "application/json")
		}
		if reqBody != nil && req.Header.Get("Content-Type") == "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if c.workspaceID != "" && req.Header.Get("X-Workspace-Id") == "" {
			req.Header.Set("X-Workspace-Id", c.workspaceID)
		}
		if c.tenantID != "" && req.Header.Get("X-Tenant-Id") == "" {
			req.Header.Set("X-Tenant-Id", c.tenantID)
		}
		if c.tokenProvider != nil && req.Header.Get("Authorization") == "" {
			tok, err := c.tokenProvider.Token(ctx)
			if err != nil {
				return "", fmt.Errorf("osdk: obtain auth token: %w", err)
			}
			tok = strings.TrimSpace(tok)
			if tok != "" {
				if strings.HasPrefix(strings.ToLower(tok), "bearer ") {
					req.Header.Set("Authorization", tok)
				} else {
					req.Header.Set("Authorization", "Bearer "+tok)
				}
			}
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}

		if req.Header.Get("traceparent") == "" && c.traceparentProvider != nil {
			if tp := strings.TrimSpace(c.traceparentProvider(ctx)); tp != "" {
				req.Header.Set("traceparent", tp)
			}
		}
		reqTraceparent := strings.TrimSpace(req.Header.Get("traceparent"))
		if reqTraceparent != "" && req.Header.Get("X-Trace-Id") == "" {
			if tid := ExtractTraceIDFromTraceparent(reqTraceparent); tid != "" {
				req.Header.Set("X-Trace-Id", tid)
			}
		}
		reqTraceID := strings.TrimSpace(req.Header.Get("X-Trace-Id"))

		canRetry := attempt < c.retry.maxRetries && isRetrySafeRequest(method, path, req.Header)

		if c.observer != nil && c.observer.OnRequest != nil {
			c.observer.OnRequest(ctx, RequestEvent{
				Method:      method,
				URL:         fullURL,
				Path:        path,
				Attempt:     attempt,
				Traceparent: reqTraceparent,
				TraceID:     reqTraceID,
				Headers:     req.Header.Clone(),
			})
		}

		start := nowFn()
		resp, err := c.httpClient.Do(req)
		dur := nowFn().Sub(start)
		if err != nil {
			wrapped := fmt.Errorf("osdk: http %s %s failed: %w", method, path, err)
			willRetry := canRetry && isTransientNetworkError(ctx, err)
			if c.observer != nil && c.observer.OnError != nil {
				c.observer.OnError(ctx, ErrorEvent{
					Method:      method,
					URL:         fullURL,
					Path:        path,
					Attempt:     attempt,
					Duration:    dur,
					Traceparent: reqTraceparent,
					TraceID:     reqTraceID,
					Err:         wrapped,
					WillRetry:   willRetry,
				})
			}
			if willRetry {
				delay := c.retry.computeBackoff(attempt, "", nowFn())
				if sleepErr := sleepFn(ctx, delay); sleepErr != nil {
					return "", fmt.Errorf("osdk: http %s %s retry canceled: %w", method, path, sleepErr)
				}
				continue
			}
			return "", wrapped
		}

		raw, readErr := io.ReadAll(resp.Body)
		respHeaders := resp.Header.Clone()
		statusCode := resp.StatusCode
		_ = resp.Body.Close()

		traceID := respHeaders.Get("X-Trace-Id")
		obsTraceID := traceID
		if obsTraceID == "" {
			obsTraceID = reqTraceID
		}

		if c.observer != nil && c.observer.OnResponse != nil {
			c.observer.OnResponse(ctx, ResponseEvent{
				Method:      method,
				URL:         fullURL,
				Path:        path,
				Attempt:     attempt,
				StatusCode:  statusCode,
				Duration:    dur,
				Traceparent: reqTraceparent,
				TraceID:     obsTraceID,
				Headers:     respHeaders,
			})
		}

		if readErr != nil {
			wrapped := fmt.Errorf("osdk: read response body: %w", readErr)
			willRetry := canRetry && isTransientNetworkError(ctx, readErr)
			if c.observer != nil && c.observer.OnError != nil {
				c.observer.OnError(ctx, ErrorEvent{
					Method:      method,
					URL:         fullURL,
					Path:        path,
					Attempt:     attempt,
					StatusCode:  statusCode,
					Duration:    dur,
					Traceparent: reqTraceparent,
					TraceID:     obsTraceID,
					Err:         wrapped,
					WillRetry:   willRetry,
				})
			}
			if willRetry {
				delay := c.retry.computeBackoff(attempt, "", nowFn())
				if sleepErr := sleepFn(ctx, delay); sleepErr != nil {
					return traceID, fmt.Errorf("osdk: http %s %s retry canceled: %w", method, path, sleepErr)
				}
				continue
			}
			return traceID, wrapped
		}

		if statusCode < 200 || statusCode >= 300 {
			apiErr := parseAPIError(statusCode, raw, traceID)
			willRetry := canRetry && isRetryableStatusCode(statusCode)
			if c.observer != nil && c.observer.OnError != nil {
				c.observer.OnError(ctx, ErrorEvent{
					Method:      method,
					URL:         fullURL,
					Path:        path,
					Attempt:     attempt,
					StatusCode:  statusCode,
					Duration:    dur,
					Traceparent: reqTraceparent,
					TraceID:     obsTraceID,
					Err:         apiErr,
					WillRetry:   willRetry,
				})
			}
			if willRetry {
				delay := c.retry.computeBackoff(attempt, respHeaders.Get("Retry-After"), nowFn())
				if sleepErr := sleepFn(ctx, delay); sleepErr != nil {
					return traceID, fmt.Errorf("osdk: http %s %s retry canceled: %w", method, path, sleepErr)
				}
				continue
			}
			return traceID, apiErr
		}

		payload, err := unwrapEnvelopePayload(statusCode, raw, traceID)
		if err != nil {
			if c.observer != nil && c.observer.OnError != nil {
				c.observer.OnError(ctx, ErrorEvent{
					Method:      method,
					URL:         fullURL,
					Path:        path,
					Attempt:     attempt,
					StatusCode:  statusCode,
					Duration:    dur,
					Traceparent: reqTraceparent,
					TraceID:     obsTraceID,
					Err:         err,
					WillRetry:   false,
				})
			}
			return traceID, err
		}
		if out == nil || len(payload) == 0 || bytes.Equal(payload, []byte("null")) {
			return traceID, nil
		}

		dec := json.NewDecoder(bytes.NewReader(payload))
		dec.UseNumber()
		if err := dec.Decode(out); err != nil {
			return traceID, fmt.Errorf("osdk: decode response JSON: %w", err)
		}
		return traceID, nil
	}
}
