DATABASE_URL ?= postgres://twixt:twixt_dev@localhost:54329/twixt?sslmode=disable
TEST_DATABASE_URL ?= postgres://twixt:twixt_dev@localhost:54329/twixt_test?sslmode=disable
export DATABASE_URL

.PHONY: up down migrate seed run worker gen test vet lint check e2e image site

up: ## start local Postgres
	docker compose up -d --wait

down:
	docker compose down

migrate: ## apply database migrations
	go run ./cmd/twixt migrate

seed: ## create a development project and print a test API key
	go run ./cmd/twixt seed

run: ## run the API on :8080
	go run ./cmd/twixt api

worker: ## deliver webhooks and expire verifications
	go run ./cmd/twixt worker

gen: ## regenerate typed queries from db/queries
	docker run --rm -v "$(CURDIR)":/src -w /src sqlc/sqlc:1.30.0 generate

vet:
	go vet ./...

lint: ## needs golangci-lint v2 (see CONTRIBUTING.md)
	golangci-lint run

test: ## run all tests, including database tests
	docker compose exec -T postgres psql -U twixt -d twixt -qc "SELECT 1 FROM pg_database WHERE datname='twixt_test'" | grep -q 1 || \
		docker compose exec -T postgres createdb -U twixt twixt_test
	TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test -race -count=1 ./...

check: vet lint test

# Browser tests for the dashboard, against the real API and database.
# Uses the API and dev server already running, or starts them.
e2e:
	cd web && pnpm e2e && pnpm e2e:built

# Build the public site and check its error pages and links.
site:
	cd site && pnpm build && pnpm check

image: ## build the production image as twixt:local
	docker build --build-arg VERSION="$$(git describe --tags --always --dirty)" -t twixt:local .
