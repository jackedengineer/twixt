# Changelog

Notable changes to Twixt, written for people who use the API. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions
follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Until
1.0.0 the API may change between minor versions.

## [Unreleased]

### Added

- Secret API keys in test and live modes (`sk_test_…`, `sk_live_…`).
- `GET /v1/whoami` to confirm a key works and see its project and mode.
- One error format for every failure, with a stable `code`, a `suggestion`
  for what to do next, a `doc_url` and a `request_id`.
- `Twixt-Request-Id` header on every response.
- `GET /healthz` and `GET /readyz` for liveness and readiness checks.
- `Idempotency-Key` header on every `POST`. A retry with the same key and
  body returns the original response with `Idempotent-Replayed: true`; a
  duplicate that arrives mid-flight gets `409`, and a key reused with a
  different body gets `422`. Keys are remembered for 24 hours.
