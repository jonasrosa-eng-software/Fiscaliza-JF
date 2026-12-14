.PHONY: build test test-integracao lint
build:
	go build -o bin/ ./cmd/...
test:
	go test -race ./...
# Exige um Postgres com pgvector descartável (APAGA o schema public).
test-integracao:
	@test -n "$$TEST_DATABASE_URL" || (echo "defina TEST_DATABASE_URL"; exit 1)
	go test -race -count=1 -p 1 ./...
lint:
	golangci-lint run
