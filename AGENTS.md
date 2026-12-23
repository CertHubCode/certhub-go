# Agent Instructions

The CertHub Go SDK (`github.com/CertHubCode/certhub-go`, package `certhub`). Read CONTRIBUTING.md first.

- **Customer-facing and public: only `x-public` operations, never a secret.** `specs/` comes from certhub-python (`make update`, `spec-sync.yml`), never from a backend directly; certhub-python is the one place the public spec is kept.
- **Never edit `api/`, `apis_gen.go` or `specs/` by hand:** `make check` (CI) fails on drift. Fix the generator (`tools/gen`) or the spec in certhub-python.
- **Keep the workflows at parity with the Python SDK** (`snapshot`, `connect`, `upsert`, errors, retries): port a change in certhub-python here in the same release, with the same test case (`*_test.go` mirror `tests/test_*.py`).
- **The root module supports Go 1.22:** no newer language features or dependencies that need a newer Go (`oapi-codegen/runtime` stays at v1.2.x, the last on Go 1.20). The generator in `tools/` may use a newer Go.
- **Base URLs reach the generated builders with a trailing slash** (`transport.baseURL`): without it QMS's `/client/<tenant>` path is dropped; `TestQMSCallsKeepTheTenantBasePath` checks it.
- **`POST` is never retried** (no idempotency key in the API); `Records.Upsert` is the client-side answer.
- **Live write tests only touch records they create** (`sdk-it-<run>-go`), clean up in `t.Cleanup` and sweep leftovers; keep it that way.
- **Releases only from a `vX.Y.Z` tag** equal to `Version` in `client.go` (`release.yml` checks it); never move or delete a published tag.
