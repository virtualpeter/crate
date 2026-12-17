.PHONY: build clean test install help

# Binary name
BINARY_NAME=c1p0

# Build the binary
build:
	@echo "Building $(BINARY_NAME)..."
	@go build -o $(BINARY_NAME) ./cmd/c1p0
	@echo "Build complete: $(BINARY_NAME)"

# Install the binary to GOBIN or ~/go/bin
install: build
	@echo "Installing $(BINARY_NAME)..."
	@go install ./cmd/c1p0
	@echo "Installation complete"

# Run tests
test:
	@echo "Running tests..."
	@go test ./...

# Run tests with verbose output
test-verbose:
	@echo "Running tests with verbose output..."
	@go test -v ./...

# Run tests with coverage
test-coverage:
	@echo "Running tests with coverage..."
	@go test -v -coverprofile=coverage.out ./...
	@go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"

# Clean build artifacts
clean:
	@echo "Cleaning build artifacts..."
	@rm -f $(BINARY_NAME)
	@rm -f $(BINARY_NAME).exe
	@rm -f *.test
	@rm -f *.out
	@rm -f coverage.html
	@echo "Clean complete"

# Format code
fmt:
	@echo "Formatting code..."
	@go fmt ./...
	@echo "Formatting complete"

# Run linter
lint:
	@echo "Running linter..."
	@golangci-lint run || echo "Note: Install golangci-lint for linting (brew install golangci-lint)"

# Build for different platforms
build-linux:
	@echo "Building for Linux..."
	@GOOS=linux GOARCH=amd64 go build -o $(BINARY_NAME)-linux-amd64 ./cmd/c1p0
	@echo "Linux build complete: $(BINARY_NAME)-linux-amd64"

build-darwin:
	@echo "Building for macOS..."
	@GOOS=darwin GOARCH=amd64 go build -o $(BINARY_NAME)-darwin-amd64 ./cmd/c1p0
	@echo "macOS build complete: $(BINARY_NAME)-darwin-amd64"

build-windows:
	@echo "Building for Windows..."
	@GOOS=windows GOARCH=amd64 go build -o $(BINARY_NAME)-windows-amd64.exe ./cmd/c1p0
	@echo "Windows build complete: $(BINARY_NAME)-windows-amd64.exe"

# Build for all platforms
build-all: build-linux build-darwin build-windows
	@echo "All platform builds complete"

# Test in Linux container (requires Docker/Podman)
test-linux:
	@echo "Testing c1p0 in Linux ARM64 container..."
	@docker build --platform linux/arm64 -f Dockerfile.test -t c1p0-test:latest . && \
	 docker run --platform linux/arm64 --rm -v "$(PWD):/workspace" c1p0-test:latest || \
	 podman build --platform linux/arm64 -f Dockerfile.test -t c1p0-test:latest . && \
	 podman run --platform linux/arm64 --rm -v "$(PWD):/workspace" c1p0-test:latest

# Help target
help:
	@echo "Available targets:"
	@echo "  build          - Build the binary"
	@echo "  install        - Build and install the binary"
	@echo "  test           - Run tests"
	@echo "  test-verbose   - Run tests with verbose output"
	@echo "  test-coverage  - Run tests with coverage report"
	@echo "  test-linux     - Test in Linux ARM64 container"
	@echo "  clean          - Remove build artifacts"
	@echo "  fmt            - Format code"
	@echo "  lint           - Run linter (requires golangci-lint)"
	@echo "  build-linux    - Build for Linux"
	@echo "  build-darwin   - Build for macOS"
	@echo "  build-windows  - Build for Windows"
	@echo "  build-all      - Build for all platforms"
	@echo "  help           - Show this help message"

