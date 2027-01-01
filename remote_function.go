package osdk

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// RemoteFunctionContext carries ontology invocation metadata extracted from a REMOTE_HTTP function call.
type RemoteFunctionContext struct {
	APIName     string
	ObjectName  string
	PrimaryKey  string
	TraceID     string
	Traceparent string
}

// SignRemoteFunctionRequest computes the HMAC-SHA256 signature header ("sha256=<hex>")
// over timestamp + "." + body using secret.
func SignRemoteFunctionRequest(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifyRemoteFunctionSignature verifies an incoming REMOTE_HTTP function request signature
// using constant-time hmac.Equal over timestamp + "." + body against "sha256=<hex>".
func VerifyRemoteFunctionSignature(secret, timestamp, signatureHeader string, body []byte) bool {
	if secret == "" {
		return false
	}
	ts := strings.TrimSpace(timestamp)
	sig := strings.TrimSpace(signatureHeader)
	if ts == "" || sig == "" {
		return false
	}
	if !strings.HasPrefix(strings.ToLower(sig), "sha256=") {
		return false
	}
	providedHex := strings.TrimSpace(sig[len("sha256="):])
	providedBytes, err := hex.DecodeString(providedHex)
	if err != nil || len(providedBytes) != sha256.Size {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(body)
	expectedBytes := mac.Sum(nil)
	return hmac.Equal(providedBytes, expectedBytes)
}

func writeRemoteFunctionJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}

// NewFunctionHTTPHandler builds a zero-dependency net/http.Handler for serving LoamBase REMOTE_HTTP
// external ontology functions. When secret != "", incoming requests are verified against
// X-LoamBase-Timestamp and X-LoamBase-Signature using constant-time HMAC-SHA256 verification.
// Request bodies of shape { "apiName", "input", "_ontologyContext" } are decoded into In with
// json.Decoder.UseNumber(), passed to fn along with RemoteFunctionContext, and written back as
// { "success": true, "resultJson": out }.
func NewFunctionHTTPHandler[In any, Out any](
	secret string,
	fn func(context.Context, In, RemoteFunctionContext) (Out, error),
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeRemoteFunctionJSON(w, http.StatusMethodNotAllowed, map[string]any{
				"success":      false,
				"errorCode":    "METHOD_NOT_ALLOWED",
				"error":        "method not allowed",
				"errorMessage": "method not allowed",
			})
			return
		}
		if fn == nil {
			writeRemoteFunctionJSON(w, http.StatusInternalServerError, map[string]any{
				"success":      false,
				"errorCode":    "FUNCTION_HANDLER_NIL",
				"error":        "remote function handler is nil",
				"errorMessage": "remote function handler is nil",
			})
			return
		}

		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			msg := "failed to read request body: " + err.Error()
			writeRemoteFunctionJSON(w, http.StatusBadRequest, map[string]any{
				"success":      false,
				"errorCode":    "INVALID_REQUEST_BODY",
				"error":        msg,
				"errorMessage": msg,
			})
			return
		}

		if secret != "" {
			ts := r.Header.Get("X-LoamBase-Timestamp")
			sig := r.Header.Get("X-LoamBase-Signature")
			if sig == "" {
				sig = r.Header.Get("X-LoamBase-Signature-256")
			}
			if !VerifyRemoteFunctionSignature(secret, ts, sig, rawBody) {
				msg := "invalid or missing remote function signature"
				writeRemoteFunctionJSON(w, http.StatusUnauthorized, map[string]any{
					"success":      false,
					"errorCode":    "INVALID_SIGNATURE",
					"error":        msg,
					"errorMessage": msg,
				})
				return
			}
		}

		trimmed := bytes.TrimSpace(rawBody)
		if len(trimmed) == 0 {
			trimmed = []byte("{}")
		}

		var envelope struct {
			APIName         string          `json:"apiName"`
			APINameSnake    string          `json:"api_name"`
			Input           json.RawMessage `json:"input"`
			OntologyContext json.RawMessage `json:"_ontologyContext"`
		}
		if err := decodeJSONWithNumber(trimmed, &envelope); err != nil {
			msg := "invalid JSON request body: " + err.Error()
			writeRemoteFunctionJSON(w, http.StatusBadRequest, map[string]any{
				"success":      false,
				"errorCode":    "INVALID_JSON",
				"error":        msg,
				"errorMessage": msg,
			})
			return
		}

		ontCtxRaw := bytes.TrimSpace(envelope.OntologyContext)
		inputRaw := bytes.TrimSpace(envelope.Input)
		if (len(ontCtxRaw) == 0 || bytes.Equal(ontCtxRaw, []byte("null"))) && len(inputRaw) > 0 && inputRaw[0] == '{' {
			var inputProbe map[string]json.RawMessage
			if err := json.Unmarshal(inputRaw, &inputProbe); err == nil {
				if nested, ok := inputProbe["_ontologyContext"]; ok {
					ontCtxRaw = bytes.TrimSpace(nested)
				}
			}
		}

		var ontCtx struct {
			ObjectName    string `json:"objectName"`
			ObjectNameSn  string `json:"object_name"`
			PrimaryKey    string `json:"primaryKey"`
			PrimaryKeyVal string `json:"primaryKeyValue"`
			PrimaryKeySn  string `json:"primary_key"`
			TraceID       string `json:"traceId"`
			TraceIDSn     string `json:"trace_id"`
		}
		if len(ontCtxRaw) > 0 && !bytes.Equal(ontCtxRaw, []byte("null")) {
			_ = decodeJSONWithNumber(ontCtxRaw, &ontCtx)
		}

		traceparent := strings.TrimSpace(r.Header.Get("traceparent"))
		traceID := strings.TrimSpace(r.Header.Get("X-Trace-Id"))
		if traceID == "" {
			traceID = strings.TrimSpace(ontCtx.TraceID)
		}
		if traceID == "" {
			traceID = strings.TrimSpace(ontCtx.TraceIDSn)
		}
		if traceID == "" {
			traceID = ExtractTraceIDFromTraceparent(traceparent)
		}

		apiName := strings.TrimSpace(envelope.APIName)
		if apiName == "" {
			apiName = strings.TrimSpace(envelope.APINameSnake)
		}
		if apiName == "" {
			apiName = strings.TrimSpace(r.Header.Get("X-LoamBase-Function"))
		}
		if apiName == "" {
			apiName = strings.TrimSpace(r.Header.Get("X-LoamBase-Api-Name"))
		}

		objectName := strings.TrimSpace(ontCtx.ObjectName)
		if objectName == "" {
			objectName = strings.TrimSpace(ontCtx.ObjectNameSn)
		}
		if objectName == "" {
			objectName = strings.TrimSpace(r.Header.Get("X-LoamBase-Object-Name"))
		}

		primaryKey := strings.TrimSpace(ontCtx.PrimaryKey)
		if primaryKey == "" {
			primaryKey = strings.TrimSpace(ontCtx.PrimaryKeyVal)
		}
		if primaryKey == "" {
			primaryKey = strings.TrimSpace(ontCtx.PrimaryKeySn)
		}
		if primaryKey == "" {
			primaryKey = strings.TrimSpace(r.Header.Get("X-LoamBase-Primary-Key"))
		}

		fnCtx := RemoteFunctionContext{
			APIName:     apiName,
			ObjectName:  objectName,
			PrimaryKey:  primaryKey,
			TraceID:     traceID,
			Traceparent: traceparent,
		}

		var payloadToDecode []byte
		switch {
		case len(inputRaw) > 0 && !bytes.Equal(inputRaw, []byte("null")):
			payloadToDecode = inputRaw
		case envelope.APIName == "" && envelope.APINameSnake == "" && len(envelope.OntologyContext) == 0:
			payloadToDecode = trimmed
		default:
			payloadToDecode = []byte("{}")
		}

		var in In
		if err := decodeJSONWithNumber(payloadToDecode, &in); err != nil {
			msg := "invalid function input: " + err.Error()
			writeRemoteFunctionJSON(w, http.StatusBadRequest, map[string]any{
				"success":      false,
				"errorCode":    "INVALID_INPUT",
				"error":        msg,
				"errorMessage": msg,
			})
			return
		}

		out, err := fn(r.Context(), in, fnCtx)
		if err != nil {
			status := http.StatusInternalServerError
			errCode := "FUNCTION_EXECUTION_ERROR"
			var apiErr *Error
			if errors.As(err, &apiErr) {
				if apiErr.StatusCode >= 400 && apiErr.StatusCode < 600 {
					status = apiErr.StatusCode
				}
				if strings.TrimSpace(apiErr.Code) != "" {
					errCode = apiErr.Code
				}
			}
			writeRemoteFunctionJSON(w, status, map[string]any{
				"success":      false,
				"errorCode":    errCode,
				"error":        err.Error(),
				"errorMessage": err.Error(),
			})
			return
		}

		writeRemoteFunctionJSON(w, http.StatusOK, map[string]any{
			"success":    true,
			"resultJson": out,
		})
	})
}
