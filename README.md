# CertHub Go SDK

[![Go Reference](https://pkg.go.dev/badge/github.com/CertHubCode/certhub-go.svg)](https://pkg.go.dev/github.com/CertHubCode/certhub-go)

The official Go SDK for the public [CertHub](https://certhub.de) API: read and write
your Technical Documentation, records and traces from your own tools and pipelines.

```bash
go get github.com/CertHubCode/certhub-go
```

Go 1.22 or newer. One dependency (`github.com/oapi-codegen/runtime`, Apache-2.0).

## Quick start

Create an API key in CertHub under **Settings -> API Keys**, then:

```go
package main

import (
	"context"
	"fmt"
	"log"

	certhub "github.com/CertHubCode/certhub-go"
)

func main() {
	ch, err := certhub.New(certhub.Options{}) // reads CERTHUB_API_KEY
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	products, err := ch.Products.List(ctx, true) // slim: names and IDs only
	if err != nil {
		log.Fatal(err)
	}
	for _, p := range products {
		fmt.Println(p.Name, p.ProductHistoryID)
	}
}
```

## Workflows

The SDK does the multi-service joins an integration otherwise writes by hand.

### Snapshot: a product's topics, records and traces in one view

```go
snap, err := ch.Snapshot(ctx, productHistoryID, &certhub.SnapshotOptions{
	Topics:  []string{"System Requirements", "Verification"}, // names or history IDs
	Version: "1.2",                                            // optional: pin a product version
})
reqs, _ := snap.Topic("System Requirements")
req, _ := reqs.Get("SR-001", "req-id")       // by a field's certhub-key
tests := req.Linked("Verified By", "")        // named by the use case
cov, _ := snap.Coverage("System Requirements", "Verification", "")
fmt.Println(cov)                              // System Requirements -> Verification: 41/42 covered
out, _ := json.Marshal(snap)                  // the same JSON as the Python SDK's to_json()
```

### Records by certhub-key, and Upsert

Form fields have opaque keys (`textfield_xd6x5`). Give a field a **certhub-key** in the
form builder and write it by that name:

```go
topic, _ := ch.KnowledgeTopics.Resolve(ctx, productHistoryID, "Release Records", nil)
res, err := ch.Records.Upsert(ctx, topic,
	map[string]any{"release-number": "1.4.0"}, // the record to find
	certhub.RecordInput{Name: "Release 1.4.0", Values: map[string]any{"evidence-url": url}})
fmt.Println(res.Action) // created, updated or unchanged: safe to re-run
```

`Records.Create`, `Update` (merges into the current data), `Get`, `List`, `All`/`Each`
(paged), `Delete` and `Prepare` (the request body, for dry runs) are there too.

### Connect: a use-case trace, like the dashboard

```go
conn, err := ch.Connect(ctx, requirementID, testID, "") // relation picked from the use case
```

It creates the same `connected_within_use_case` trace as the use-case columns, both ways
when the relation is bidirectional, and refuses (`ErrConnectionNotAllowed`) topics the
use case does not connect.

## Every public operation: `ch.API`

Each public API also has a generated, strictly typed client (`api/<service>`), sharing
the key, retries and errors:

```go
res, err := ch.API.QMS.ListSopsWithResponse(ctx, nil)
for _, sop := range *res.JSON200 {
	fmt.Println(sop.Name)
}
```

`AssetManagement`, `Documents`, `QMS`, `Records`, `TechDoc` and `Tracer`. QMS is
tenant-scoped; the tenant is read from the API key (or `Options.Tenant` /
`CERTHUB_TENANT`).

## Errors

Every failed call is an `*certhub.APIError` with the status, the service's `Code`,
`Params` and `RequestID` (quote it to support), and a hint on what to do. Test the kind
with `errors.Is`:

| Sentinel | Status |
|---|---|
| `ErrUnauthorized` / `ErrForbidden` | 401 / 403 |
| `ErrNotFound` | 404 (often a history ID where a revision ID belongs) |
| `ErrValidation` | 422 |
| `ErrReadOnly` | 423: an approved or locked version; write to a draft |
| `ErrRateLimited` / `ErrServer` | 429 / 5xx, after retries |

Workflow errors: `ErrTopicNotFound`, `ErrFieldNotFound`, `ErrConnectionNotAllowed`,
`ErrAmbiguousRelation`, `*DuplicateRecordsError` (`ErrDuplicateRecords`),
`ErrConfiguration`.

GET, PUT and DELETE are retried on 429/502/503/504 and network errors (honouring
`Retry-After`); POST never is, because the API has no idempotency key: use `Upsert`.

## Configuration

| Option | Environment | Default |
|---|---|---|
| `APIKey` | `CERTHUB_API_KEY` | required |
| `Environment` | `CERTHUB_ENVIRONMENT` | `prod` |
| `Tenant` (QMS) | `CERTHUB_TENANT` | from the key |
| `BaseURLs` | | per service, e.g. a local backend |
| `Timeout`, `MaxRetries`, `HTTPClient` | | 30s, 2, a new client |

## Versions

Releases are `vX.Y.Z` tags; see [CHANGELOG.md](CHANGELOG.md). While the version is
0.x, a minor version can change the API (the changelog says so).

The SDK is generated from the same public OpenAPI documents as the
[Python SDK](https://pypi.org/project/certhub-sdk/), and its workflows behave the same.

## Licence

Apache-2.0, see [LICENSE](LICENSE) and [NOTICE](NOTICE). Using it against the CertHub
API requires a CertHub subscription.
