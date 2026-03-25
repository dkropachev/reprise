.PHONY: build lint lint-fix test clean

# Build the example
build:
	go build -o bin/example ./example/...

# Run linter
lint:
	golangci-lint run ./...

# Run linter with auto-fix
lint-fix:
	golangci-lint run --fix ./...

# Run tests
test:
	go test -v ./...

# Run tests with coverage
test-cover:
	go test -cover -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

# Clean build artifacts
clean:
	rm -rf bin/ coverage.out coverage.html .reprise.json
