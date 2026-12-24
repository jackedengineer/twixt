# Contributing to Twixt

Thanks for your interest. Twixt is early and built in the open; issues,
questions and pull requests are welcome.

## Before you start

- **Bugs and small fixes:** open a pull request directly.
- **New features or API changes:** open an issue first so we can agree on the
  design before you spend time on code. The public API is a contract, and
  changes to it are reviewed carefully.
- **Security problems:** do not open an issue. See [SECURITY.md](SECURITY.md).

## Set up

You need Go 1.27+, Docker and
[golangci-lint v2](https://golangci-lint.run/docs/welcome/install/).

```bash
cp .env.example .env
make up        # Postgres in Docker
make migrate
make check     # vet, lint and the full test suite
make e2e       # browser tests for the dashboard, against the real API
```

## How we work

- **Contract first.** An endpoint is added or changed in
  [`api/openapi.yaml`](api/openapi.yaml), with an example, before the handler
  is written.
- **Tests come with the change.** Anything that touches SQL is tested against
  a real Postgres, not a mock. Every new endpoint has a test proving one
  project cannot read another project's data.
- **One error shape.** Every failure goes through `httpx.WriteError`, with a
  stable `code` and a `suggestion` telling the caller what to do next. Error
  codes are public: add new ones, never rename.
- **Nothing sensitive in logs.** No API keys, verification codes, request
  bodies, full phone numbers or email addresses.
- **Schema changes** are new files in `db/migrations`. Never edit a migration
  that has been merged.
- **Few dependencies.** Explain each new one in the commit message.

## Commits and pull requests

- Branch from `main`; keep branches short-lived.
- One logical change per commit, with a
  [Conventional Commits](https://www.conventionalcommits.org) subject
  (`feat:`, `fix:`, `refactor:`, `test:`, `docs:`, `chore:`) and a body that
  explains *why*.
- Update `CHANGELOG.md` under **Unreleased** when a change is visible to API
  users.
- Pull requests are merged by rebase, so history on `main` stays linear and
  every commit should build and pass tests on its own.
- CI must be green: generated code current, `go vet`, lint, tests, and the
  vulnerability scan.

## Releases

Versions follow [Semantic Versioning](https://semver.org). Releases are
annotated tags on `main` (`v0.1.0`), and the changelog entry for a release is
written with the changes, not reconstructed afterwards. Before 1.0.0 the API
may change between minor versions; every such change is listed in the
changelog.

## Conduct

Be kind and assume good faith. See [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
