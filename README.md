# Twixt

One API for phone verification (SMS, WhatsApp, email) and transactional
email, priced in rupees. Twixt sits between your app and your users.

Status: early development. See [CHANGELOG.md](CHANGELOG.md) for what exists
so far and [api/openapi.yaml](api/openapi.yaml) for the API contract.

## Run it locally

Needs Go 1.27+ and Docker.

```bash
cp .env.example .env
make up        # start Postgres
make migrate   # create tables
make seed      # prints a test API key, once
make run       # API on :8080
```

```bash
curl localhost:8080/v1/whoami -H "Authorization: Bearer sk_test_..."
```

## Develop

```bash
make test   # unit tests plus tests against a real Postgres
make gen    # regenerate internal/store after editing db/queries
make check  # vet + test
```

## Layout

| Path | What lives there |
|---|---|
| `api/openapi.yaml` | The API contract. Change this first. |
| `cmd/twixt` | The single binary: `api`, `migrate`, `seed` |
| `db/migrations` | Schema, applied in order by `twixt migrate` |
| `db/queries` | SQL that `sqlc` turns into typed Go |
| `internal/api` | Routes and handlers |
| `internal/auth` | API-key authentication |
| `internal/apikey` | Key format, generation and hashing |
| `internal/httpx` | Error shape, request IDs, shared middleware |
| `internal/store` | Generated database code. Do not edit by hand. |
