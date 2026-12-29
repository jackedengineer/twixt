# Twixt: conventions for contributors and agents

Twixt is a Go API for phone verification and transactional email. This
repository is public: product plans, pricing and supplier details are kept
out of it. If planning documents exist locally under `docs/`, they are
untracked on purpose; never add them to git.

## Commands

- `make up` starts Postgres; `make check` runs vet, lint and all tests.
- `make gen` regenerates `internal/store` from `db/queries`. Never edit
  `internal/store` by hand.

## Rules

- **Contract first.** Add or change an endpoint in `api/openapi.yaml`, with
  an example, before writing the handler.
- **Two surfaces.** `/v1` is the public API and takes only API keys.
  `/dashboard` serves the web app, takes only a session cookie, and is
  specified in `api/dashboard.yaml`. It reuses the `/v1` handlers behind a
  membership check and never sends messages.
- **One error shape.** Every non-2xx body is `httpx.Error` via
  `httpx.WriteError`. Every error has a stable `code` and a `suggestion`
  that says what to do next. Codes are public: add, never rename.
- **JSON is snake_case.** Every resource has an `object` field.
- **Tenant isolation.** Every query a handler runs is scoped by
  `auth.Principal.ProjectID`. Write a test that a second tenant cannot see
  the first tenant's data. The one exception is `internal/operator`, behind
  `requireOperator`: the admin screens reach every project, and each change
  records who made it in the same transaction.
- **Secrets.** API keys are stored only as SHA-256. Never log a key, an OTP
  code, a request body, a full phone number or an email address.
- **Money** is integer sub-paise in an append-only double-entry ledger,
  written in the same transaction as the state change it pays for.
- **Writes are atomic.** A handler commits all its effects in one database
  transaction. Idempotency relies on this: a 5xx releases the key for retry,
  which is only safe if a 5xx means nothing was applied.
- **Events.** Every state change a customer could care about records an
  event with `event.Record`, in the same transaction, carrying the object as
  the API returns it. Event types are public: add, never rename.
- **Outbound requests** to customer-supplied URLs go through the guarded
  client in `internal/webhook`, which refuses private addresses.
- **Schema changes** are new files in `db/migrations`; never edit an applied
  migration.
- **Tests** that touch SQL run against real Postgres, not mocks.
- **Dependencies** stay few. Justify each new one in the commit message.

## Git

Short-lived branches off `main`, small atomic commits, `type: summary`
messages (`feat`, `fix`, `refactor`, `test`, `docs`, `chore`).
