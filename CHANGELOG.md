# Changelog

## 0.1.0

First release, at parity with the Python SDK (certhub-sdk) 0.4.0.

- Generated clients for every public API (`ch.API`): Asset Management, Documents, QMS,
  Records, Tech Doc, Tracer, from the public OpenAPI documents of certhub-python 8bf660d.
- Workflows: `Snapshot` (topics, records and named traces of a product, with
  `Coverage` and `Matrix`), `Connect` (use-case traces like the dashboard),
  `Records.Upsert`, records by certhub-key.
- One transport: API key, environments, QMS tenant from the key, retries for idempotent
  requests, typed errors with code, params and request id.
