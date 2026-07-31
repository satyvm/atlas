.PHONY: build lint test test-int

build:
	CGO_ENABLED=0 go build -o server ./cmd/server

lint:
	golangci-lint run ./...

test:
	go test -race ./...
	go test -race -coverpkg=./internal/service,./internal/handler -coverprofile=coverage.out -covermode=atomic ./tests
	go tool cover -func=coverage.out | awk '/^total:/ {gsub("%", "", $$3); if ($$3 < 80) {print "core coverage " $$3 "% is below 80%"; exit 1}}'

test-int:
	go test -race -tags=integration ./tests/...
