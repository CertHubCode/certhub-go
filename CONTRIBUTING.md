# Contributing

The CertHub Go SDK is developed by CertHub GmbH. Issues and pull requests are welcome.

## Development

```bash
make test        # unit tests against a fake CertHub (no network) + generator tests
make lint        # gofmt, go vet
make check       # generated code matches specs/
make test-live   # against a real environment, see live_test.go
```

The generator (`tools/`, its own Go module, so customers never download it) needs the
Go version `tools/go.mod` names; the SDK itself supports Go 1.22, which CI tests.

## Where the code comes from

| What | Where |
|---|---|
| The public OpenAPI documents (x-public operations only), and `apis.toml` | `specs/`, copied from certhub-python (`specs/SOURCE` is its commit) |
| The generated clients, never edited by hand | `api/<service>/client.gen.go`, `apis_gen.go` |
| The generator: OpenAPI 3.1 -> 3.0, operation names, oapi-codegen | `tools/gen` |
| The hand-written layer and workflows | `*.go` in the root |

**certhub-python is the one place the public spec lives.** Its schema sync fetches the
documents from prod; certhub-go follows it:

```bash
make update PYTHON=../certhub-python   # copy specs/ from a checkout and regenerate
make generate                          # regenerate from the committed specs/ (no network)
```

`.github/workflows/spec-sync.yml` does this on weekdays (and on demand) and opens one PR
`chore: regenerate from certhub-python specs` as the maintenance app, with a signed
commit (`scripts/signed_commit.py`). Nothing changes without review; a removed field
the hand-written layer uses turns the build or the tests red.

Method names follow the Python SDK: the FastAPI operationId minus its path and method
suffix (`read_record_records__id__get` -> `ReadRecord`); colliding names fall back to
the long ones; `[<api>.names]` in `apis.toml` renames. The generator refuses a rename
the spec does not have, and a spec or package `apis.toml` no longer names.

## Live tests

```bash
export CERTHUB_API_KEY=...            # a test user's key, never a person's
export CERTHUB_ENVIRONMENT=dev
export CERTHUB_LIVE_PRODUCT_ID=...     # history ID of a test product
make test-live                         # read only
CERTHUB_LIVE_WRITE=1 make test-live    # + create, upsert, connect (cleaned up)
```

The write tests only touch records they create (`sdk-it-<run>-go ...`), delete them even
when a test fails and sweep leftovers older than an hour. Never write on prod.
`.github/workflows/live-api.yml` runs them nightly on dev with the repository secrets
`SDK_CONFORMANCE_API_KEY_DEV` and `SDK_CONFORMANCE_PRODUCT_ID_DEV`.

## Releasing

Go modules are published by a tag; there is no registry account or token.

1. Raise `Version` in `client.go` and add a `## <version>` entry to `CHANGELOG.md`.
2. Merge to `main`, then create the tag `vX.Y.Z` (a GitHub release creates it).
3. `.github/workflows/release.yml` checks the tag equals `Version`, runs the tests and
   the live tests, and asks proxy.golang.org for the version, so
   `go get github.com/CertHubCode/certhub-go@vX.Y.Z` works at once and pkg.go.dev lists it.

Never move or delete a published tag: the Go checksum database has recorded it.
