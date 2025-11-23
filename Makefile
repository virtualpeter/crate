.PHONY: build clean test install help

# Binary name
BINARY_NAME=crate

# Build the binary
build:
	@echo "Building $(BINARY_NAME)..."
	@go build -o $(BINARY_NAME) .
	@echo "Build complete: $(BINARY_NAME)"

# Install the binary to GOBIN or ~/go/bin
install: build
	@echo "Installing $(BINARY_NAME)..."
	@go install .
	@echo "Installation complete"

# Run tests
test:
	@echo "Running tests..."
	@go test -v ./...

# Run tests with coverage
test-coverage:
	@echo "Running tests with coverage..."
	@go test -v -coverprofile=coverage.out ./...
	@go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"

# Clean build artifacts and test files
clean:
	@echo "Cleaning build artifacts and test files..."
	@rm -f $(BINARY_NAME)
	@rm -f $(BINARY_NAME).exe
	@rm -f *.test
	@rm -f *.out
	@rm -f coverage.html
	@rm -f coverage.out
	@rm -f test-*.pkg
	@rm -f test-*.xml
	@rm -f *-reference-*.xml
	@rm -rf test-expanded-*
	@rm -rf test-pkg/
	@rm -rf santa-extracted/
	@echo "Clean complete"

# Clean everything including reference packages
clean-all: clean
	@echo "Cleaning reference packages and analysis files..."
	@rm -f *-reference-*.xml
	@rm -f unsigned.pkg
	@rm -f python-*.pkg
	@rm -f santa.pkg
	@echo "Deep clean complete"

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
	@GOOS=linux GOARCH=amd64 go build -o $(BINARY_NAME)-linux-amd64 .
	@echo "Linux build complete: $(BINARY_NAME)-linux-amd64"

build-darwin:
	@echo "Building for macOS..."
	@GOOS=darwin GOARCH=amd64 go build -o $(BINARY_NAME)-darwin-amd64 .
	@echo "macOS build complete: $(BINARY_NAME)-darwin-amd64"

build-windows:
	@echo "Building for Windows..."
	@GOOS=windows GOARCH=amd64 go build -o $(BINARY_NAME)-windows-amd64.exe .
	@echo "Windows build complete: $(BINARY_NAME)-windows-amd64.exe"

# Build for all platforms
build-all: build-linux build-darwin build-windows
	@echo "All platform builds complete"

# Help target
help:
	@echo "Available targets:"
	@echo "  build          - Build the binary"
	@echo "  install        - Build and install the binary"
	@echo "  test           - Run tests"
	@echo "  test-coverage  - Run tests with coverage report"
	@echo "  clean          - Remove build artifacts and test files"
	@echo "  clean-all      - Remove everything including reference packages"
	@echo "  fmt            - Format code"
	@echo "  lint           - Run linter (requires golangci-lint)"
	@echo "  build-linux    - Build for Linux"
	@echo "  build-darwin   - Build for macOS"
	@echo "  build-windows  - Build for Windows"
	@echo "  build-all      - Build for all platforms"
	@echo "  help           - Show this help message"

