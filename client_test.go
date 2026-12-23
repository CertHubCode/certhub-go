package certhub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

var ctx = context.Background()

func apiKey(t *testing.T, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return "ch_live_" + enc(map[string]any{"alg": "RS256"}) + "." + enc(claims) + ".sig"
}

func TestAPIKeyComesFromTheEnvironment(t *testing.T) {
	t.Setenv(EnvAPIKey, "from-env")
	c, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.t.apiKey != "from-env" {
		t.Fatalf("api key %q", c.t.apiKey)
	}
}

func TestMissingAPIKeyExplainsWhereToGetOne(t *testing.T) {
	t.Setenv(EnvAPIKey, "")
	_, err := New(Options{})
	if !errors.Is(err, ErrConfiguration) || !strings.Contains(err.Error(), "Settings -> API Keys") {
		t.Fatalf("got %v", err)
	}
}

func TestProdIsTheDefaultEnvironment(t *testing.T) {
	t.Setenv(EnvEnvironment, "")
	c, err := New(Options{APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	for service, label := range map[string]string{"techdoc": "techdoc", "records": "records", "tracer": "tracer", "asset_management": "assetmanagement"} {
		want := "https://" + label + ".prod.certhub-containers.containers.certhub.tech"
		if got := c.BaseURLs()[service]; got != want {
			t.Errorf("%s: %s, want %s", service, got, want)
		}
	}
}

func TestEnvironmentAndSingleServiceOverride(t *testing.T) {
	t.Setenv(EnvEnvironment, "dev")
	c, err := New(Options{APIKey: "k", BaseURLs: map[string]string{"records": "http://localhost:8000/"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.BaseURLs()["tracer"]; got != "https://tracer.dev.certhub-containers.containers.certhub.tech" {
		t.Errorf("tracer %s", got)
	}
	if got := c.BaseURLs()["records"]; got != "http://localhost:8000" {
		t.Errorf("records %s", got)
	}
}

func TestUnknownEnvironmentIsRefused(t *testing.T) {
	_, err := New(Options{APIKey: "k", Environment: "production"})
	if !errors.Is(err, ErrConfiguration) || !strings.Contains(err.Error(), "unknown environment") {
		t.Fatalf("got %v", err)
	}
}

func TestEveryRequestCarriesTheKeyAndAUserAgent(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/", map[string]any{"products": []any{}})
	if _, err := f.client(t).Products.List(ctx, false); err != nil {
		t.Fatal(err)
	}
	h := f.calls("")[0].Header
	if h.Get("X-API-Key") != "test-key" || !strings.HasPrefix(h.Get("User-Agent"), "certhub-sdk-go/") || h.Get("Authorization") != "" {
		t.Fatalf("headers %v", h)
	}
}

func TestErrorsAreTypedAndReadable(t *testing.T) {
	cases := []struct {
		status int
		body   any
		is     error
		text   string
	}{
		{401, map[string]any{"detail": "Invalid API key"}, ErrUnauthorized, "Settings -> API Keys"},
		{403, map[string]any{"detail": map[string]any{"message": "Not allowed", "code": "forbidden"}}, ErrForbidden, "Not allowed"},
		{404, map[string]any{"detail": "Not Found"}, ErrNotFound, "history ID"},
		{422, map[string]any{"detail": []any{map[string]any{"loc": []any{"body", "context", "knowledge_unit_id"}, "msg": "Field required", "type": "missing"}}}, ErrValidation, "context.knowledge_unit_id: Field required"},
		{418, nil, nil, "I'm a teapot"},
	}
	for _, tc := range cases {
		f := newFake(t)
		f.on("techdoc", "GET", "/products/", reply{Status: tc.status, Body: tc.body})
		_, err := f.client(t).Products.List(ctx, false)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status {
			t.Fatalf("%d: got %v", tc.status, err)
		}
		if tc.is != nil && !errors.Is(err, tc.is) {
			t.Errorf("%d: not %v", tc.status, tc.is)
		}
		if !strings.Contains(err.Error(), tc.text) || !strings.Contains(err.Error(), "GET "+f.server.URL+"/techdoc/products/") {
			t.Errorf("%d: message %q", tc.status, err.Error())
		}
	}
}

func TestErrorsCarryTheServicesCodeParamsAndRequestID(t *testing.T) {
	f := newFake(t)
	f.on("records", "GET", "/records/", reply{Status: 400, Body: map[string]any{
		"detail": "Too many ids", "code": "too_many_ids", "params": map[string]any{"limit": 500}, "request_id": "abc-123",
	}})
	_, err := f.client(t).Records.List(ctx, RecordFilter{ProductHistoryID: "p1"})
	var e *APIError
	if !errors.As(err, &e) {
		t.Fatalf("got %v", err)
	}
	if e.Code != "too_many_ids" || e.Params["limit"] != float64(500) || e.RequestID != "abc-123" {
		t.Fatalf("%+v", e)
	}
	if !strings.Contains(e.Error(), "Too many ids [too_many_ids]") || !strings.HasSuffix(e.Error(), "[request_id abc-123]") {
		t.Fatalf("message %q", e.Error())
	}
}

func TestA500WithoutDetailNamesItsCodeAndRequestID(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/", reply{Status: 500, Body: map[string]any{"code": "internal_error"}, Header: map[string]string{"X-Request-ID": "trace-span"}})
	c := f.client(t)
	c.t.maxRetries = 0
	_, err := c.Products.List(ctx, false)
	var e *APIError
	if !errors.As(err, &e) || !errors.Is(err, ErrServer) {
		t.Fatalf("got %v", err)
	}
	if e.Code != "internal_error" || e.RequestID != "trace-span" || !strings.Contains(e.Error(), ": internal_error [request_id trace-span]") {
		t.Fatalf("%q", e.Error())
	}
}

func TestErrorsWithoutCodeOrRequestIDLeaveThemEmpty(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/", reply{Status: 404, Body: map[string]any{"detail": "Not Found"}})
	_, err := f.client(t).Products.List(ctx, false)
	var e *APIError
	if !errors.As(err, &e) || e.Code != "" || e.Params != nil || e.RequestID != "" || strings.Contains(e.Error(), "request_id") {
		t.Fatalf("got %+v", e)
	}
}

func TestPlainTextErrorsKeepTheServerMessage(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/", reply{Status: 401, Text: "401: Invalid API key"})
	_, err := f.client(t).Products.List(ctx, false)
	if !errors.Is(err, ErrUnauthorized) || !strings.Contains(err.Error(), "401: Invalid API key (Check the API key") {
		t.Fatalf("got %v", err)
	}
}

func TestHTMLErrorPagesAreNotDumpedIntoTheMessage(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/", reply{Status: 502, Text: "<html><body>Bad gateway</body></html>"})
	c := f.client(t)
	c.t.maxRetries = 0
	_, err := c.Products.List(ctx, false)
	if !errors.Is(err, ErrServer) || strings.Contains(err.Error(), "<html>") {
		t.Fatalf("got %v", err)
	}
}

func TestSafeRequestsAreRetriedOn503(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/", reply{Status: 503}, map[string]any{"products": []any{}})
	if _, err := f.client(t).Products.List(ctx, false); err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("techdoc")); n != 2 {
		t.Fatalf("%d calls", n)
	}
}

func TestRetriesGiveUpWithAServerError(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/", reply{Status: 503})
	_, err := f.client(t).Products.List(ctx, false)
	if !errors.Is(err, ErrServer) {
		t.Fatalf("got %v", err)
	}
	if n := len(f.calls("techdoc")); n != 3 {
		t.Fatalf("%d calls, want 1 + 2 retries", n)
	}
}

func TestCreatingRequestsAreNeverRetried(t *testing.T) {
	f := newFake(t)
	f.on("tracer", "POST", "/trace", reply{Status: 503})
	_, err := f.client(t).Traces.Create(ctx, TraceInput{Source: "a", Target: "b"})
	if !errors.Is(err, ErrServer) {
		t.Fatalf("got %v", err)
	}
	if n := len(f.calls("tracer")); n != 1 {
		t.Fatalf("%d calls", n)
	}
}

func TestRetryAfterIsHonoured(t *testing.T) {
	resp := &http.Response{Header: http.Header{"Retry-After": []string{"3"}}}
	if got := backoff(0, resp); got.Seconds() != 3 {
		t.Fatalf("backoff %v", got)
	}
	resp.Header.Set("Retry-After", "90")
	if got := backoff(0, resp); got.Seconds() != 30 {
		t.Fatalf("capped backoff %v", got)
	}
}

func TestTheGeneratedClientsShareTheTransport(t *testing.T) {
	f := newFake(t)
	f.on("records", "GET", "/records/r1", recordPayload("r1", "kt-1", "", nil))
	c := f.client(t)
	res, err := c.API.Records.ReadRecordWithResponse(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if res.JSON200 == nil || res.JSON200.Name != "Record r1" {
		t.Fatalf("result %+v", res)
	}
	if f.calls("records")[0].Header.Get("X-API-Key") != "test-key" {
		t.Fatal("no API key on a generated call")
	}
	// A failed generated call is an *APIError, like every other SDK method.
	_, err = c.API.Records.ReadRecordWithResponse(ctx, "missing")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestQMSIsCalledUnderTheTenantPath(t *testing.T) {
	c, err := New(Options{APIKey: "k", Tenant: "t-42", Environment: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	want := "https://qms.dev.certhub-containers.containers.certhub.tech/client/t-42"
	if got := c.BaseURLs()["qms"]; got != want {
		t.Fatalf("qms %s, want %s", got, want)
	}
	// An explicit base URL is used as given.
	c, _ = New(Options{APIKey: "k", Tenant: "t-42", BaseURLs: map[string]string{"qms": "http://localhost:9000"}})
	if got := c.BaseURLs()["qms"]; got != "http://localhost:9000" {
		t.Fatalf("override %s", got)
	}
}

func TestTheTenantIsReadFromTheAPIKey(t *testing.T) {
	t.Setenv(EnvTenant, "")
	key := apiKey(t, map[string]any{"https://certhub.de/tenant_id": "t-42", "org_id": "org-1"})
	c, err := New(Options{APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	if c.Tenant != "t-42" || !strings.HasSuffix(c.BaseURLs()["qms"], "/client/t-42") {
		t.Fatalf("tenant %q, url %s", c.Tenant, c.BaseURLs()["qms"])
	}
}

func TestOrgIDIsTheFallbackAndTenantOverrides(t *testing.T) {
	t.Setenv(EnvTenant, "")
	key := apiKey(t, map[string]any{"org_id": "org-1"})
	if got := TenantFromAPIKey(key); got != "org-1" {
		t.Fatalf("fallback %q", got)
	}
	c, _ := New(Options{APIKey: key, Tenant: "t-9"})
	if c.Tenant != "t-9" {
		t.Fatalf("override %q", c.Tenant)
	}
	for _, bad := range []string{"not-a-jwt", "ch_live_a.b", "ch_live_a.!!!.c"} {
		if got := TenantFromAPIKey(bad); got != "" {
			t.Errorf("%q gave %q", bad, got)
		}
	}
}

func TestQMSWithoutATenantSaysHowToSetIt(t *testing.T) {
	t.Setenv(EnvTenant, "")
	c, err := New(Options{APIKey: "plain-key"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.BaseURLs()["qms"]; ok {
		t.Fatal("qms has a URL without a tenant")
	}
	_, err = c.API.QMS.ListSopsWithResponse(ctx, nil)
	if !errors.Is(err, ErrConfiguration) || !strings.Contains(err.Error(), "names no tenant") || !strings.Contains(err.Error(), EnvTenant) {
		t.Fatalf("got %v", err)
	}
}

func TestTheTenantComesFromTheEnvironment(t *testing.T) {
	t.Setenv(EnvTenant, "t-env")
	c, _ := New(Options{APIKey: "plain-key"})
	if c.Tenant != "t-env" {
		t.Fatalf("tenant %q", c.Tenant)
	}
}

func TestQMSSopsWithoutCategorySectionOrDraftParse(t *testing.T) {
	f := newFake(t)
	// Real dev data: many SOPs have no category, section or open draft (all nullable in QMS).
	sop := map[string]any{
		"id": 7, "name": "Document control", "category": nil, "section": nil, "draft": nil, "archived": nil,
		"version": "1.0", "versions": []any{}, "created_by": "u", "created_at": "2026-11-01T10:00:00Z",
		"last_updated_at": "2026-11-01T10:00:00Z", "last_updated_by": "u",
	}
	f.on("qms", "GET", "/api/sop/", reply{Status: 200, Body: []any{sop}})
	res, err := f.client(t).API.QMS.ListSopsWithResponse(ctx, nil)
	if err != nil {
		t.Fatalf("dev-shaped SOP did not parse: %v", err)
	}
	if res.JSON200 == nil || len(*res.JSON200) != 1 {
		t.Fatalf("result %+v", res)
	}
	got := (*res.JSON200)[0]
	if got.Name != "Document control" || got.Category != nil || got.Section != nil || got.Draft != nil {
		t.Fatalf("parsed %+v", got)
	}
}
