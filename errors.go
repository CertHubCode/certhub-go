package certhub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Errors the SDK returns. Check them with errors.Is; an HTTP failure is also an
// *APIError (errors.As) with the status, the service's error code and the request id.
var (
	// ErrConfiguration: the client cannot be built (no API key, unknown environment, QMS without a tenant).
	ErrConfiguration = errors.New("certhub: configuration")

	// HTTP failures, matched by an *APIError's status.
	ErrUnauthorized = errors.New("certhub: unauthorized")     // 401
	ErrForbidden    = errors.New("certhub: forbidden")        // 403
	ErrNotFound     = errors.New("certhub: not found")        // 404
	ErrValidation   = errors.New("certhub: validation error") // 422
	ErrReadOnly     = errors.New("certhub: read-only")        // 423
	ErrRateLimited  = errors.New("certhub: rate limited")     // 429
	ErrServer       = errors.New("certhub: server error")     // 5xx

	// Workflow errors (no HTTP response behind them).
	ErrTopicNotFound         = errors.New("certhub: topic not found")
	ErrFieldNotFound         = errors.New("certhub: field not found")
	ErrConnectionNotAllowed  = errors.New("certhub: connection not allowed")
	ErrAmbiguousRelation     = errors.New("certhub: ambiguous relation")
	ErrDuplicateRecords      = errors.New("certhub: duplicate records")
	ErrGlobalElementNotFound = errors.New("certhub: global element not found")
)

// APIError is a non-2xx answer of a CertHub API.
type APIError struct {
	StatusCode int
	Method     string
	URL        string
	// Message is the service's detail text, or a hint for the status.
	Message string
	// Code is the stable machine id of the error ("read_only", "too_many_ids"), when the service sends one.
	Code string
	// Params are structured values that belong to Code ({"limit": 500}).
	Params map[string]any
	// RequestID finds the request's logs at CertHub support: from the body, else the X-Request-ID header.
	RequestID string
	// Detail is the body's "detail" part (a string, an object or FastAPI's list of field errors).
	Detail any
	// Body is the whole decoded error body (or the raw text of a non-JSON answer).
	Body any
}

func (e *APIError) Error() string {
	text := fmt.Sprintf("%d %s %s: %s", e.StatusCode, e.Method, e.URL, e.Message)
	if e.RequestID != "" {
		text += " [request_id " + e.RequestID + "]"
	}
	return text
}

// Is lets errors.Is(err, certhub.ErrNotFound) and the other status errors match.
func (e *APIError) Is(target error) bool {
	switch {
	case target == ErrUnauthorized:
		return e.StatusCode == http.StatusUnauthorized
	case target == ErrForbidden:
		return e.StatusCode == http.StatusForbidden
	case target == ErrNotFound:
		return e.StatusCode == http.StatusNotFound
	case target == ErrValidation:
		return e.StatusCode == http.StatusUnprocessableEntity
	case target == ErrReadOnly:
		return e.StatusCode == http.StatusLocked
	case target == ErrRateLimited:
		return e.StatusCode == http.StatusTooManyRequests
	case target == ErrServer:
		return e.StatusCode >= 500
	}
	return false
}

// ReadOnlyReason, ReadOnlyObjectType and ReadOnlyObjectID describe a 423: CertHub locks
// records by their lifecycle (an approved or running-approval version makes its records
// read-only), and the service names what is locked and why.
func (e *APIError) ReadOnlyReason() string     { return e.field("reason") }
func (e *APIError) ReadOnlyObjectType() string { return e.field("object_type") }
func (e *APIError) ReadOnlyObjectID() string   { return e.field("object_id") }

func (e *APIError) field(name string) string {
	for _, source := range []any{e.Body, e.Detail} {
		if m, ok := source.(map[string]any); ok && m[name] != nil {
			return fmt.Sprint(m[name])
		}
	}
	return ""
}

var statusHints = map[int]string{
	401: "Check the API key (Settings -> API Keys); regenerating a key revokes the old one.",
	403: "The key works, but its user lacks the permission. Check that user's roles in CertHub.",
	404: "Not found. A history ID where a revision ID is expected is the usual cause.",
	423: "Read-only: it belongs to an approved or locked version. Write to a draft version instead.",
}

func detailMessage(detail any) string {
	switch d := detail.(type) {
	case string:
		return d
	case map[string]any:
		// certhub-auth nests FastAPI errors as {"detail": {"message", "code"}}.
		for _, key := range []string{"message", "detail"} {
			if s, ok := d[key].(string); ok {
				return s
			}
		}
	case []any:
		// FastAPI 422: [{"loc": [...], "msg": "...", "type": "..."}]
		var parts []string
		for _, item := range d {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			msg, ok := m["msg"].(string)
			if !ok {
				continue
			}
			var loc []string
			if l, ok := m["loc"].([]any); ok {
				for _, p := range l {
					if p != "body" {
						loc = append(loc, fmt.Sprint(p))
					}
				}
			}
			if len(loc) > 0 {
				parts = append(parts, strings.Join(loc, ".")+": "+msg)
			} else {
				parts = append(parts, msg)
			}
		}
		return strings.Join(parts, "; ")
	}
	return ""
}

// newAPIError builds the error for a failed response from its (already read) body.
func newAPIError(resp *http.Response, raw []byte) *APIError {
	e := &APIError{StatusCode: resp.StatusCode, Method: resp.Request.Method, URL: resp.Request.URL.String()}
	var body any
	if err := json.Unmarshal(raw, &body); err != nil {
		// Some gateways answer in plain text ("401: Invalid API key"); keep it unless it is an HTML page.
		text := strings.TrimSpace(string(raw))
		if text != "" && !strings.HasPrefix(text, "<") {
			if len(text) > 500 {
				text = text[:500]
			}
			body = text
		}
	}
	e.Body = body
	e.Detail = body
	if m, ok := body.(map[string]any); ok {
		if d, has := m["detail"]; has {
			e.Detail = d
		}
		if c, ok := m["code"].(string); ok {
			e.Code = c
		}
		if p, ok := m["params"].(map[string]any); ok {
			e.Params = p
		}
		if r, ok := m["request_id"].(string); ok {
			e.RequestID = r
		}
	}
	if e.RequestID == "" {
		e.RequestID = resp.Header.Get("X-Request-ID")
	}
	message := detailMessage(e.Detail)
	hint := statusHints[resp.StatusCode]
	if message == "" {
		message = hint
	}
	if message == "" {
		// A 500 carries only its code ("internal_error"): name it rather than the bare status phrase.
		message = e.Code
	}
	if message == "" {
		message = http.StatusText(resp.StatusCode)
	}
	if message == "" {
		message = "Request failed"
	}
	if e.Code != "" && !strings.Contains(message, e.Code) {
		message += " [" + e.Code + "]"
	}
	if hint != "" && !strings.Contains(message, hint) {
		message += " (" + hint + ")"
	}
	e.Message = message
	return e
}

// DuplicateRecordsError: Records.Upsert found several records matching; it never guesses which to change.
type DuplicateRecordsError struct {
	Topic   string
	Records []Record
}

func (e *DuplicateRecordsError) Error() string {
	ids := make([]string, len(e.Records))
	for i, r := range e.Records {
		ids[i] = r.ID
	}
	return fmt.Sprintf("%d records in %q match: %s", len(e.Records), e.Topic, strings.Join(ids, ", "))
}

func (e *DuplicateRecordsError) Unwrap() error { return ErrDuplicateRecords }
