package osdk

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Error represents a structured error returned by LoamBase Foundry APIs.
// Details holds either map[string]any (legacy/object details) or []any (Spring ApiErrorDetail arrays).
type Error struct {
	StatusCode int
	Code       string
	Message    string
	TraceID    string
	Details    any
}

// DetailsMap returns Details as map[string]any when the server returned a JSON object, or nil otherwise.
func (e *Error) DetailsMap() map[string]any {
	if e == nil {
		return nil
	}
	m, _ := e.Details.(map[string]any)
	return m
}

// DetailsList returns Details as []any when the server returned a JSON array, or nil otherwise.
func (e *Error) DetailsList() []any {
	if e == nil {
		return nil
	}
	s, _ := e.Details.([]any)
	return s
}

// Error implements the standard error interface.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	var b strings.Builder
	b.WriteString("loambase osdk error")
	parts := make([]string, 0, 3)
	if e.StatusCode != 0 {
		parts = append(parts, fmt.Sprintf("status=%d", e.StatusCode))
	}
	if e.Code != "" {
		parts = append(parts, "code="+e.Code)
	}
	if e.TraceID != "" {
		parts = append(parts, "traceId="+e.TraceID)
	}
	if len(parts) > 0 {
		b.WriteString(" (")
		b.WriteString(strings.Join(parts, ", "))
		b.WriteString(")")
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	return b.String()
}

// IsUnauthorized reports whether err is a LoamBase 401 / UNAUTHORIZED error.
func IsUnauthorized(err error) bool {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.StatusCode == http.StatusUnauthorized ||
		strings.EqualFold(apiErr.Code, "UNAUTHORIZED")
}

// IsForbidden reports whether err is a LoamBase 403 / FORBIDDEN / POLICY_DENIED error.
func IsForbidden(err error) bool {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		return false
	}
	upper := strings.ToUpper(apiErr.Code)
	return apiErr.StatusCode == http.StatusForbidden ||
		strings.Contains(upper, "FORBIDDEN") ||
		strings.Contains(upper, "DENIED")
}

// IsConflict reports whether err is a LoamBase 409 / CONFLICT error.
func IsConflict(err error) bool {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.StatusCode == http.StatusConflict ||
		strings.Contains(strings.ToUpper(apiErr.Code), "CONFLICT")
}

// IsNotFound reports whether err is a LoamBase 404 / NOT_FOUND error.
func IsNotFound(err error) bool {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.StatusCode == http.StatusNotFound ||
		strings.EqualFold(apiErr.Code, "NOT_FOUND")
}

// Retryable reports whether the error is a transient HTTP status safe to retry for reads or idempotent writes.
func (e *Error) Retryable() bool {
	if e == nil {
		return false
	}
	switch e.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// FixHint returns a deterministic, self-repairable diagnostic hint for operators and Code Agents.
func (e *Error) FixHint() string {
	if e == nil {
		return ""
	}
	codeUpper := strings.ToUpper(e.Code)
	msgLower := strings.ToLower(e.Message)
	switch {
	case e.StatusCode == http.StatusUnauthorized || codeUpper == "UNAUTHORIZED":
		return "Authentication token is missing, invalid, or expired. Refresh credentials or run `osdk init`."
	case e.StatusCode == http.StatusForbidden || strings.Contains(codeUpper, "FORBIDDEN"):
		return "Principal lacks RBAC/RLS permission for this operation. Check policies with `osdk permission ls`."
	case e.StatusCode == http.StatusConflict || strings.Contains(codeUpper, "CONFLICT"):
		if strings.Contains(msgLower, "draft") || strings.Contains(msgLower, "publish") || strings.Contains(e.Message, "未发布") || strings.Contains(e.Message, "状态不允许") {
			return "Target ontology object is in DRAFT state. Publish it first via `osdk schema publish <object>`."
		}
		return "Write conflict or duplicate Idempotency-Key. Re-read latest state or pass a fresh Idempotency-Key."
	case e.StatusCode == http.StatusNotFound || codeUpper == "NOT_FOUND":
		return "Target object, primary key, action, or function was not found. Verify apiName in `.loambase/ontology-manifest.json`."
	case e.StatusCode == http.StatusBadRequest || e.StatusCode == http.StatusUnprocessableEntity:
		return "Request validation failed. Check field wire names, required inputs, and DECIMAL precision in `.loambase/ontology-manifest.json`."
	case e.Retryable():
		return fmt.Sprintf("Transient HTTP %d error. Safe reads and writes with an Idempotency-Key can be retried with backoff.", e.StatusCode)
	default:
		return ""
	}
}

// SuggestedCommand returns a recommended `osdk` CLI command to diagnose or remediate the error when applicable.
func (e *Error) SuggestedCommand() string {
	if e == nil {
		return ""
	}
	codeUpper := strings.ToUpper(e.Code)
	msgLower := strings.ToLower(e.Message)
	switch {
	case e.StatusCode == http.StatusUnauthorized || codeUpper == "UNAUTHORIZED":
		return "osdk init"
	case e.StatusCode == http.StatusForbidden || strings.Contains(codeUpper, "FORBIDDEN"):
		return "osdk permission ls"
	case e.StatusCode == http.StatusConflict && (strings.Contains(msgLower, "draft") || strings.Contains(msgLower, "publish") || strings.Contains(e.Message, "未发布") || strings.Contains(e.Message, "状态不允许")):
		return "osdk schema publish <object>"
	case e.StatusCode == http.StatusNotFound || codeUpper == "NOT_FOUND":
		return "osdk schema ls --json"
	case e.StatusCode == http.StatusBadRequest || e.StatusCode == http.StatusUnprocessableEntity:
		return "osdk verify . --json"
	default:
		return ""
	}
}

func rawJSONCodeToString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return strings.TrimSpace(s)
	}
	return string(trimmed)
}

func decodeRawDetails(raw json.RawMessage) any {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var out any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil
	}
	return out
}

func parseAPIError(statusCode int, body []byte, headerTraceID string) *Error {
	apiErr := &Error{
		StatusCode: statusCode,
		TraceID:    headerTraceID,
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		apiErr.Message = http.StatusText(statusCode)
		return apiErr
	}

	var envelope struct {
		Code             json.RawMessage `json:"code"`
		Message          string          `json:"message"`
		TraceID          string          `json:"traceId"`
		TraceIDSnake     string          `json:"trace_id"`
		Details          json.RawMessage `json:"details"`
		ErrorRaw         json.RawMessage `json:"error"`
		ErrorDescription string          `json:"error_description"`
	}

	if err := json.Unmarshal(trimmed, &envelope); err == nil {
		topCode := rawJSONCodeToString(envelope.Code)
		topMsg := strings.TrimSpace(envelope.Message)
		if envelope.TraceID != "" {
			apiErr.TraceID = envelope.TraceID
		} else if envelope.TraceIDSnake != "" {
			apiErr.TraceID = envelope.TraceIDSnake
		}

		errTrimmed := bytes.TrimSpace(envelope.ErrorRaw)
		if len(errTrimmed) > 0 && !bytes.Equal(errTrimmed, []byte("null")) {
			switch errTrimmed[0] {
			case '{':
				var errObj struct {
					Code         json.RawMessage `json:"code"`
					Message      string          `json:"message"`
					TraceID      string          `json:"traceId"`
					TraceIDSnake string          `json:"trace_id"`
					Details      json.RawMessage `json:"details"`
				}
				if err := json.Unmarshal(errTrimmed, &errObj); err == nil {
					if nestedCode := rawJSONCodeToString(errObj.Code); nestedCode != "" {
						apiErr.Code = nestedCode
					}
					if nestedMsg := strings.TrimSpace(errObj.Message); nestedMsg != "" {
						apiErr.Message = nestedMsg
					}
					if apiErr.TraceID == "" {
						if errObj.TraceID != "" {
							apiErr.TraceID = errObj.TraceID
						} else if errObj.TraceIDSnake != "" {
							apiErr.TraceID = errObj.TraceIDSnake
						}
					}
					if d := decodeRawDetails(errObj.Details); d != nil {
						apiErr.Details = d
					}
				}
			case '"':
				var errStr string
				if err := json.Unmarshal(errTrimmed, &errStr); err == nil {
					errStr = strings.TrimSpace(errStr)
					if errStr != "" {
						if apiErr.Code == "" {
							apiErr.Code = errStr
						}
						if apiErr.Message == "" {
							if desc := strings.TrimSpace(envelope.ErrorDescription); desc != "" {
								apiErr.Message = desc
							} else {
								apiErr.Message = errStr
							}
						}
					}
				}
			}
		}

		if apiErr.Code == "" {
			apiErr.Code = topCode
		}
		if apiErr.Message == "" {
			apiErr.Message = topMsg
		}
		if apiErr.Details == nil {
			apiErr.Details = decodeRawDetails(envelope.Details)
		}
	}

	if apiErr.Message == "" {
		msg := string(trimmed)
		if len(msg) > 512 {
			msg = msg[:512]
		}
		apiErr.Message = msg
	}
	return apiErr
}
