.PHONY: build test run loadtest clean docker

# Build all binaries
build:
	@echo "Building binaries..."
	go build -o bin/server ./cmd/server
	go build -o bin/loadtest ./cmd/loadtest
	@echo "Build complete!"

# Run tests
test:
	@echo "Running tests..."
	go test -v ./...

# Run with race detector
test-race:
	@echo "Running tests with race detector..."
	go test -race -v ./...

# Run server with synthetic feed
run: build
	@echo "Starting server with synthetic feed..."
	FEED_TYPE=synthetic \
	SYNTHETIC_TICK_RATE=1000 \
	SYNTHETIC_NUM_SYMBOLS=100 \
	HTTP_PORT=8080 \
	./bin/server

# Run load test
loadtest: build
	@echo "Running load test..."
	@echo "Starting server in background..."
	@FEED_TYPE=synthetic \
	SYNTHETIC_TICK_RATE=10000 \
	SYNTHETIC_NUM_SYMBOLS=100 \
	HTTP_PORT=8080 \
	./bin/server & \
	SERVER_PID=$$!; \
	sleep 3; \
	echo "Running load test..."; \
	./bin/loadtest -duration=30s -rules=100 -rate=10000 || true; \
	echo "Stopping server..."; \
	kill $$SERVER_PID 2>/dev/null || true; \
	wait $$SERVER_PID 2>/dev/null || true

# Run quick load test
loadtest-quick: build
	@echo "Running quick load test..."
	@FEED_TYPE=synthetic \
	SYNTHETIC_TICK_RATE=5000 \
	SYNTHETIC_NUM_SYMBOLS=50 \
	HTTP_PORT=8080 \
	./bin/server & \
	SERVER_PID=$$!; \
	sleep 3; \
	./bin/loadtest -duration=10s -rules=20 -rate=5000 || true; \
	kill $$SERVER_PID 2>/dev/null || true; \
	wait $$SERVER_PID 2>/dev/null || true

# Build Docker image
docker:
	@echo "Building Docker image..."
	docker build -t alert-engine:latest .

# Run with Docker Compose
docker-run:
	@echo "Starting with Docker Compose..."
	docker-compose up

# Clean build artifacts
clean:
	@echo "Cleaning..."
	rm -rf bin/
	go clean

# Install dependencies
deps:
	@echo "Installing dependencies..."
	go mod download
	go mod tidy

# Format code
fmt:
	@echo "Formatting code..."
	go fmt ./...

# Run linter (requires golangci-lint)
lint:
	@echo "Running linter..."
	golangci-lint run || go vet ./...

# Generate code coverage
coverage:
	@echo "Generating coverage report..."
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: coverage.html"

# Run benchmarks
bench:
	@echo "Running benchmarks..."
	go test -bench=. -benchmem ./...

# Deploy to Fly.io
deploy:
	@echo "Deploying to Fly.io..."
	@./scripts/deploy.sh

# Help
help:
	@echo "Available targets:"
	@echo "  build         - Build all binaries"
	@echo "  test          - Run all tests"
	@echo "  test-race     - Run tests with race detector"
	@echo "  run           - Run server with synthetic feed"
	@echo "  loadtest      - Run full load test (30s, 100 rules)"
	@echo "  loadtest-quick- Run quick load test (10s, 20 rules)"
	@echo "  docker        - Build Docker image"
	@echo "  docker-run    - Run with Docker Compose"
	@echo "  deploy        - Deploy to Fly.io (zero-prompt)"
	@echo "  clean         - Clean build artifacts"
	@echo "  deps          - Install dependencies"
	@echo "  fmt           - Format code"
	@echo "  lint          - Run linter"
	@echo "  coverage      - Generate coverage report"
	@echo "  bench         - Run benchmarks"
	@echo "  help          - Show this help"
