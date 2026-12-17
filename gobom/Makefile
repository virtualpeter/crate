.PHONY: build clean test test-verbose test-coverage test-comparison fmt lint help deps tidy install install-mkbom install-lsbom

# Binary names
MKBOM_BINARY=mkbom
LSBOM_BINARY=lsbom

# Run tests
test:
	@echo "Running gobom tests..."
	@go test ./...

# Run tests with verbose output
test-verbose:
	@echo "Running gobom tests with verbose output..."
	@go test -v ./...

# Run tests with coverage
test-coverage:
	@echo "Running tests with coverage..."
	@go test -v -coverprofile=coverage.out ./...
	@go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"

# Run comparison tests (requires macOS and mkbom)
test-comparison:
	@echo "Running mkbom comparison tests..."
	@go test -v -run TestMkBOMComparisonSuite ./...

# Run lsbom compatibility tests (requires macOS and lsbom)
test-compatibility:
	@echo "Running lsbom compatibility tests..."
	@go test -v -run TestLsbomCompatibility ./...

# Run all tests including comparison (if on macOS)
test-all: test
	@if [ "$$(uname)" = "Darwin" ]; then \
		echo "Running macOS-specific tests..."; \
		$(MAKE) test-comparison && $(MAKE) test-compatibility; \
	fi

# Verify the package compiles
build:
	@echo "Verifying gobom compiles..."
	@go build ./...
	@echo "Build verification complete"

# Build CLI tools
build-cli: build-mkbom build-lsbom

# Build mkbom tool
build-mkbom:
	@echo "Building $(MKBOM_BINARY)..."
	@go build -o $(MKBOM_BINARY) ./cmd/mkbom
	@echo "Build complete: $(MKBOM_BINARY)"

# Build lsbom tool
build-lsbom:
	@echo "Building $(LSBOM_BINARY)..."
	@go build -o $(LSBOM_BINARY) ./cmd/lsbom
	@echo "Build complete: $(LSBOM_BINARY)"

# Install CLI tools to GOBIN or ~/go/bin
install: install-mkbom install-lsbom

# Install mkbom tool
install-mkbom:
	@echo "Installing $(MKBOM_BINARY)..."
	@go install ./cmd/mkbom
	@echo "Installation complete: $(MKBOM_BINARY)"

# Install lsbom tool
install-lsbom:
	@echo "Installing $(LSBOM_BINARY)..."
	@go install ./cmd/lsbom
	@echo "Installation complete: $(LSBOM_BINARY)"

# Install dependencies
deps:
	@echo "Installing dependencies..."
	@go mod download
	@echo "Dependencies installed"

# Tidy dependencies
tidy:
	@echo "Tidying dependencies..."
	@go mod tidy
	@echo "Dependencies tidied"

# Clean build artifacts and test files
clean:
	@echo "Cleaning build artifacts and test files..."
	@rm -f *.test
	@rm -f *.out
	@rm -f coverage.html
	@rm -f coverage.out
	@rm -f *.bom
	@rm -f $(MKBOM_BINARY)
	@rm -f $(LSBOM_BINARY)
	@rm -f $(MKBOM_BINARY).exe
	@rm -f $(LSBOM_BINARY).exe
	@rm -rf test-*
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

# Run vet
vet:
	@echo "Running go vet..."
	@go vet ./...

# Run all checks (fmt, vet, lint, test)
check: fmt vet lint test
	@echo "All checks passed"

# Help target
help:
	@echo "gobom Makefile - Available targets:"
	@echo "  build            - Verify the package compiles"
	@echo "  build-cli        - Build CLI tools (mkbom and lsbom)"
	@echo "  build-mkbom      - Build mkbom tool"
	@echo "  build-lsbom      - Build lsbom tool"
	@echo "  install          - Install CLI tools to GOBIN"
	@echo "  install-mkbom    - Install mkbom tool"
	@echo "  install-lsbom    - Install lsbom tool"
	@echo "  test             - Run tests"
	@echo "  test-verbose     - Run tests with verbose output"
	@echo "  test-coverage    - Run tests with coverage report"
	@echo "  test-comparison  - Run mkbom comparison tests (macOS only)"
	@echo "  test-compatibility - Run lsbom compatibility tests (macOS only)"
	@echo "  test-all         - Run all tests including macOS-specific ones"
	@echo "  deps             - Install dependencies"
	@echo "  tidy             - Tidy dependencies (go mod tidy)"
	@echo "  clean            - Remove build artifacts and test files"
	@echo "  fmt              - Format code"
	@echo "  lint             - Run linter (requires golangci-lint)"
	@echo "  vet              - Run go vet"
	@echo "  check            - Run all checks (fmt, vet, lint, test)"
	@echo "  help             - Show this help message"
