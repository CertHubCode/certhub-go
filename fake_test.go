package certhub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCertHub routes (service, method, path) to responses and records every request,
// like the Python SDK's tests/conftest.py. One httptest server serves every service;
// the first path segment names the service (/techdoc/products/...).
type fakeCertHub struct {
	mu     sync.Mutex
	routes map[string][]handler
	sent   []sent
	server *httptest.Server
}

type sent struct {
	Service, Method, Path string
	Params                url.Values
	JSON                  any
	Header                http.Header
}

// handler is a JSON body (any), a reply, or a func(*http.Request) reply.
type handler any

type reply struct {
	Status int
	Body   any    // JSON-encoded unless Text is set
	Text   string // raw body
	Header map[string]string
}

var testServices = []string{"techdoc", "records", "tracer", "documents", "asset_management", "qms"}

func newFake(t *testing.T) *fakeCertHub {
	t.Helper()
	f := &fakeCertHub{routes: map[string][]handler{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeCertHub) on(service, method, path string, responses ...handler) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[service+" "+method+" "+path] = responses
}

func (f *fakeCertHub) handle(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	service, path := parts[0], "/"
	if len(parts) == 2 {
		path += parts[1]
	}
	raw, _ := io.ReadAll(r.Body)
	var body any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	f.mu.Lock()
	f.sent = append(f.sent, sent{service, r.Method, path, r.URL.Query(), body, r.Header.Clone()})
	key := service + " " + r.Method + " " + path
	queue := f.routes[key]
	var h handler
	if len(queue) > 0 {
		h = queue[0]
		if len(queue) > 1 {
			f.routes[key] = queue[1:]
		}
	}
	f.mu.Unlock()

	if h == nil {
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"detail": "no fake route %s"}`, key)
		return
	}
	if fn, ok := h.(func(*http.Request, any) reply); ok {
		h = fn(r, body)
	}
	rep, ok := h.(reply)
	if !ok {
		rep = reply{Status: 200, Body: h}
	}
	if rep.Text == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	for k, v := range rep.Header {
		w.Header().Set(k, v)
	}
	if rep.Status == 0 {
		rep.Status = 200
	}
	w.WriteHeader(rep.Status)
	if rep.Text != "" {
		_, _ = io.WriteString(w, rep.Text)
	} else if rep.Body != nil {
		_ = json.NewEncoder(w).Encode(rep.Body)
	}
}

func (f *fakeCertHub) calls(service string) []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sent
	for _, s := range f.sent {
		if service == "" || s.Service == service {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeCertHub) baseURLs() map[string]string {
	urls := map[string]string{}
	for _, s := range testServices {
		urls[s] = f.server.URL + "/" + s
	}
	return urls
}

// client is a Client against the fake, with no real backoff.
func (f *fakeCertHub) client(t *testing.T) *Client {
	t.Helper()
	c, err := New(Options{APIKey: "test-key", BaseURLs: f.baseURLs()})
	if err != nil {
		t.Fatal(err)
	}
	c.t.sleep = func(context.Context, time.Duration) error { return nil }
	return c
}

// --- payload builders, shaped like the public OpenAPI responses --------------------

func ktPayload(id, name, historyID string, components []any, columns []any) map[string]any {
	body := map[string]any{
		"_id":                        id,
		"knowledge_topic_name":       name,
		"type":                       "multi_record",
		"knowledge_topic_history_id": historyID,
		"product_history_id":         "prod-hist-1",
		"product_version":            "0.1",
		"knowledge_unit_history_id":  "ku-hist-1",
		"knowledge_unit_version":     "1.0",
		"knowledge_topic_schema":     map[string]any{"components": nonNil(components)},
		"metadata":                   map[string]any{"tenant_id": "t"},
	}
	if columns != nil {
		body["use_case_config"] = map[string]any{"columns": columns, "status": []any{}}
	}
	return body
}

func nonNil(v []any) []any {
	if v == nil {
		return []any{}
	}
	return v
}

func recordPayload(id, ktID, name string, data map[string]any) map[string]any {
	if name == "" {
		name = "Record " + id
	}
	if data == nil {
		data = map[string]any{}
	}
	return map[string]any{
		"_id":      id,
		"name":     name,
		"form":     map[string]any{},
		"version":  "1",
		"data":     data,
		"metadata": map[string]any{"tenant_id": "t"},
		"context":  map[string]any{"knowledge_unit_topic_id": ktID, "knowledge_unit_id": "ku-rev-1", "linked_product": "prod-hist-1"},
		"audit_info": map[string]any{
			"user_id_created": "u", "timestamp_created": "2026-11-18T00:00:00Z", "last_action": "created",
		},
	}
}

func tracePayload(source, target, relationType string) map[string]any {
	return map[string]any{
		"id": "edge-1", "trace_id": "trace-1", "source": source, "target": target, "relation_type": relationType,
		"source_node":     map[string]any{"type": "Record", "node_id": source, "tenant_metadata": map[string]any{}, "audit_info": map[string]any{}},
		"target_node":     map[string]any{"type": "Record", "node_id": target, "tenant_metadata": map[string]any{}, "audit_info": map[string]any{}},
		"tenant_metadata": map[string]any{}, "audit_info": map[string]any{},
	}
}

var releaseComponents = []any{
	map[string]any{"label": "Release number", "key": "textfield_a1", "type": "textfield", "properties": map[string]any{"certhub-key": "release-number"}},
	map[string]any{"type": "group", "components": []any{
		map[string]any{"label": "Evidence URL", "key": "textfield_b2", "type": "textfield", "properties": map[string]any{"certhub-key": "evidence-url"}},
	}},
	map[string]any{"label": "Notes", "key": "textarea_c3", "type": "textarea", "properties": map[string]any{}},
	map[string]any{"type": "text", "text": "a heading without a key"},
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
