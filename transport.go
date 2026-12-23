package certhub

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const hostTemplate = "https://%s.%s.certhub-containers.containers.certhub.tech"

// Environments are the values Options.Environment accepts. Customers only ever use "prod".
var Environments = []string{"prod", "staging", "dev", "sandbox"}

// tenantScoped are the services reached under a tenant path, as the dashboard calls them:
// QMS (like AccessControl) serves every route under /client/<tenant id>.
var tenantScoped = map[string]bool{"qms": true}

// An API key is a prefix plus a JWT AccessControl signed (certhub-auth KEY_PREFIXES).
var keyPrefixes = []string{"ch_live_", "ch_test_"}

// TenantFromAPIKey is the tenant id baked into an API key, read the way the dashboard
// reads its token: the payload claim ending in "/tenant_id" ("org_id" for native
// tenants). It is only read, never verified: the services verify the key, this only
// picks the URL prefix of tenant-scoped services. "" when the key names no tenant.
func TenantFromAPIKey(apiKey string) string {
	token := apiKey
	for _, p := range keyPrefixes {
		if strings.HasPrefix(apiKey, p) {
			token = apiKey[len(p):]
			break
		}
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	for k, v := range payload {
		if strings.HasSuffix(k, "/tenant_id") {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	if s, ok := payload["org_id"].(string); ok {
		return s
	}
	return ""
}

// Only methods that are safe to send twice are retried: a POST that reached the service
// but lost its answer would create a duplicate, so it fails fast and the caller decides.
var idempotent = map[string]bool{"GET": true, "HEAD": true, "OPTIONS": true, "PUT": true, "DELETE": true}

var retryStatus = map[int]bool{429: true, 502: true, 503: true, 504: true}

type transport struct {
	apiKey      string
	userAgent   string
	baseURLs    map[string]string
	unavailable map[string]string // service -> why it has no base URL
	maxRetries  int
	client      *http.Client
	sleep       func(context.Context, time.Duration) error
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// unavailableHost is the server a generated client gets for a service without a base
// URL; the doer refuses every request to it before anything is sent.
const unavailableHost = "https://unavailable.invalid"

// baseURL is the service's base URL with a trailing slash: the generated builders resolve
// their paths relative to it, so without the slash a base path such as QMS's
// /client/<tenant> would be dropped.
func (t *transport) baseURL(service string) string {
	if u, ok := t.baseURLs[service]; ok {
		return u + "/"
	}
	return unavailableHost + "/"
}

// doer is what a generated client sends its requests through.
func (t *transport) doer(service string) serviceDoer { return serviceDoer{t, service} }

type serviceDoer struct {
	t       *transport
	service string
}

// Do sends a request of a generated client. A non-2xx answer becomes an *APIError, so
// callers of ch.API.* get err != nil for a failed call, like every other SDK method.
func (d serviceDoer) Do(req *http.Request) (*http.Response, error) {
	if _, ok := d.t.baseURLs[d.service]; !ok {
		return nil, d.t.unavailableErr(d.service)
	}
	resp, body, err := d.t.send(req)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

func (t *transport) unavailableErr(service string) error {
	if reason, ok := t.unavailable[service]; ok {
		return fmt.Errorf("%w: %s", ErrConfiguration, reason)
	}
	return fmt.Errorf("%w: no base URL for service %q", ErrConfiguration, service)
}

// send sends one request with the SDK's headers and retries and returns the response with
// its body already read. Non-2xx answers are returned as *APIError.
func (t *transport) send(req *http.Request) (*http.Response, []byte, error) {
	ctx := req.Context()
	req.Header.Set("X-API-Key", t.apiKey)
	req.Header.Set("User-Agent", t.userAgent)
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	retries := 0
	if idempotent[req.Method] && (req.Body == nil || req.GetBody != nil) {
		retries = t.maxRetries
	}
	for attempt := 0; ; attempt++ {
		if attempt > 0 && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, nil, err
			}
			req.Body = body
		}
		resp, err := t.client.Do(req)
		if err != nil {
			if attempt >= retries || ctx.Err() != nil {
				return nil, nil, err
			}
			if err := t.sleep(ctx, backoff(attempt, nil)); err != nil {
				return nil, nil, err
			}
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		if retryStatus[resp.StatusCode] && attempt < retries {
			if err := t.sleep(ctx, backoff(attempt, resp)); err != nil {
				return nil, nil, err
			}
			continue
		}
		if resp.StatusCode >= 400 {
			return nil, nil, newAPIError(resp, body)
		}
		return resp, body, nil
	}
}

func backoff(attempt int, resp *http.Response) time.Duration {
	if resp != nil {
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s >= 0 {
			return min(time.Duration(s)*time.Second, 30*time.Second)
		}
	}
	base := min(500*time.Millisecond*time.Duration(1<<attempt), 8*time.Second)
	return base + time.Duration(rand.Int63n(int64(250*time.Millisecond)))
}

// call sends a request built by a generated New*Request function and decodes the JSON
// answer into out (skipped when out is nil or the body is empty).
func (t *transport) call(ctx context.Context, service string, build func(server string) (*http.Request, error), out any) error {
	if _, ok := t.baseURLs[service]; !ok {
		return t.unavailableErr(service)
	}
	req, err := build(t.baseURL(service))
	if err != nil {
		return err
	}
	_, body, err := t.send(req.WithContext(ctx))
	if err != nil {
		return err
	}
	if out == nil || len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("certhub: decode %s %s: %w", req.Method, req.URL.Path, err)
	}
	return nil
}

// jsonBody encodes v for a generated New*RequestWithBody function.
func jsonBody(v any) (io.Reader, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(b), nil
}

var errNoID = errors.New("certhub: the object has no id")
