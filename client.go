// Package certhub is the official Go SDK for the public CertHub API.
//
//	ch, err := certhub.New(certhub.Options{}) // reads CERTHUB_API_KEY
//	products, err := ch.Products.List(ctx, false)
//	snap, err := ch.Snapshot(ctx, productID, &certhub.SnapshotOptions{Topics: []string{"System Requirements"}})
//
// Two layers share one transport (API key, retries, errors):
//
//   - ch.API.<Service>: the generated client of every public API, one method per
//     operation (api/<service>, regenerated from the OpenAPI documents);
//   - the hand-written workflows on top: Products, KnowledgeUnits, KnowledgeTopics,
//     Records (Create/Update by certhub-key, Upsert), Traces, GlobalElements,
//     Snapshot and Connect.
package certhub

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

// Version of this SDK, sent in the User-Agent.
const Version = "0.1.0"

const (
	EnvAPIKey      = "CERTHUB_API_KEY"
	EnvEnvironment = "CERTHUB_ENVIRONMENT"
	EnvTenant      = "CERTHUB_TENANT"
)

// Options configure a Client. The zero value reads everything from the environment.
type Options struct {
	// APIKey from Settings -> API Keys. Defaults to $CERTHUB_API_KEY.
	APIKey string
	// Environment is "prod" (default, or $CERTHUB_ENVIRONMENT); the others are internal.
	Environment string
	// Tenant overrides the tenant id. Not needed: it is read from the API key. Only QMS
	// uses it, whose routes are under /client/<tenant>.
	Tenant string
	// BaseURLs overrides the URL of single services, e.g. {"records": "http://localhost:8000"}.
	// An override is used as given (include /client/<tenant> for QMS yourself).
	BaseURLs map[string]string
	// Timeout per request; 30s when zero. Ignored when HTTPClient is set.
	Timeout time.Duration
	// MaxRetries for safe requests on 429/502/503/504 and network errors; 2 when nil.
	// Requests that create something (POST) are never retried.
	MaxRetries *int
	// HTTPClient brings your own client (proxies, custom TLS, tests).
	HTTPClient *http.Client
}

// Client is the CertHub API client. It is safe for concurrent use.
type Client struct {
	// Environment the client talks to.
	Environment string
	// Tenant the tenant-scoped services (QMS) are called under: read from the API key,
	// Options.Tenant / $CERTHUB_TENANT only override it.
	Tenant string

	// API is the generated client of every public API.
	API *APIs

	Products        *Products
	KnowledgeUnits  *KnowledgeUnits
	KnowledgeTopics *KnowledgeTopics
	Records         *Records
	Traces          *Traces
	GlobalElements  *GlobalElements

	t *transport
}

// New builds a client.
func New(opts Options) (*Client, error) {
	apiKey := opts.APIKey
	if apiKey == "" {
		apiKey = os.Getenv(EnvAPIKey)
	}
	if apiKey == "" {
		return nil, fmt.Errorf("%w: no API key. Set Options.APIKey or %s. Create one in CertHub: Settings -> API Keys", ErrConfiguration, EnvAPIKey)
	}
	env := firstNonEmpty(opts.Environment, os.Getenv(EnvEnvironment), "prod")
	if !slices.Contains(Environments, env) {
		return nil, fmt.Errorf("%w: unknown environment %q; use one of %s", ErrConfiguration, env, strings.Join(Environments, ", "))
	}
	tenant := firstNonEmpty(opts.Tenant, os.Getenv(EnvTenant), TenantFromAPIKey(apiKey))

	urls := map[string]string{}
	for service, label := range services {
		urls[service] = fmt.Sprintf(hostTemplate, label, env)
	}
	unavailable := map[string]string{}
	for service := range tenantScoped {
		if _, known := urls[service]; !known {
			continue
		}
		if tenant != "" {
			urls[service] = urls[service] + "/client/" + tenant
		} else {
			delete(urls, service)
			unavailable[service] = fmt.Sprintf("%s is tenant-scoped (every route is under /client/<tenant id>), and this API key names no tenant. Set Options.Tenant or %s.",
				strings.ToUpper(service), EnvTenant)
		}
	}
	for service, u := range opts.BaseURLs {
		urls[service] = strings.TrimRight(u, "/")
		delete(unavailable, service)
	}

	httpClient := opts.HTTPClient
	if httpClient == nil {
		timeout := opts.Timeout
		if timeout == 0 {
			timeout = 30 * time.Second
		}
		httpClient = &http.Client{Timeout: timeout}
	}
	retries := 2
	if opts.MaxRetries != nil {
		retries = *opts.MaxRetries
	}
	t := &transport{
		apiKey:      apiKey,
		userAgent:   "certhub-sdk-go/" + Version,
		baseURLs:    urls,
		unavailable: unavailable,
		maxRetries:  retries,
		client:      httpClient,
		sleep:       sleepCtx,
	}
	apis, err := newAPIs(t)
	if err != nil {
		return nil, err
	}
	c := &Client{Environment: env, Tenant: tenant, API: apis, t: t}
	c.Products = &Products{t: t}
	c.KnowledgeUnits = &KnowledgeUnits{t: t}
	c.KnowledgeTopics = &KnowledgeTopics{t: t}
	c.Records = &Records{t: t, topics: c.KnowledgeTopics, units: c.KnowledgeUnits}
	c.Traces = &Traces{t: t}
	c.GlobalElements = &GlobalElements{t: t}
	return c, nil
}

// BaseURLs are the URLs the client calls, by service.
func (c *Client) BaseURLs() map[string]string {
	out := make(map[string]string, len(c.t.baseURLs))
	for k, v := range c.t.baseURLs {
		out[k] = v
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
