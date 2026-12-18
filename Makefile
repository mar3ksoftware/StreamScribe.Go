.PHONY: all fmt vet test race bench lint tidy check clean

all: check

fmt:
	gofmt -w .

vet:
	go vet ./...

test:
	go test ./...

race:
	go test -race ./...

bench:
	go test -bench . -benchmem -run '^$$'

lint:
	golangci-lint run ./...

tidy:
	go mod tidy

check: fmt vet test

clean:
	go clean -testcache
