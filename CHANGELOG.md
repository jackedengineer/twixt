# Changelog

Notable changes to Twixt, written for people who use the API. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions
follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Until
1.0.0 the API may change between minor versions.

## [Unreleased]

### Added

- Verification API, in test mode: `POST /v1/verifications` sends a one-time
  code by SMS, WhatsApp or email with fallback between them, and
  `POST /v1/verifications/{id}/check` checks it. Also retrieve, list, resend
  and cancel.
  - A wrong code is a `200` with `valid: false`, not an error.
  - A finished verification stays readable; it is never deleted.
  - `verified_to` names the one address that was proven.
  - Every send, and every skipped channel, appears in `attempts` with a
    reason.
  - Limits on guesses, sends and messages per recipient are on by default,
    and a project sends only to its allowed countries.
- Email API, in test mode: `POST /v1/emails` sends a transactional email and
  returns the full object. Retrieve, list, and read the body from
  `GET /v1/emails/{id}/content`.
  - Each recipient has its own delivery events; a bounce carries its type,
    reason, SMTP response and a suggestion.
  - Headers that could spoof or break a message are rejected, as are line
    breaks in subjects and header values.
- Test mode: fixed codes and magic recipients for rehearsing failures,
  documented in the API description. Live sending is not available yet.
- Request bodies are strict: an unknown or misspelled parameter is rejected
  with `parameter_unknown` instead of being ignored.
- Error types `permission_error` and `conflict_error`.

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
