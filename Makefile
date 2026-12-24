.PHONY: build clean test test-compat test-compat-linux install help deps deps-test deps-build deps-tidy

# Binary name
BINARY_NAME=crate

# Tag when HEAD is tagged, otherwise the short commit id.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null)
LDFLAGS := $(if $(VERSION),-X main.version=$(VERSION),)

# Build the binary (with dependency check)
build: deps
	@echo "Building $(BINARY_NAME)..."
	@go build -ldflags "$(LDFLAGS)" -o $(BINARY_NAME) .
	@echo "Build complete: $(BINARY_NAME)"

# Build without dependency check (faster for development)
build-fast:
	@echo "Building $(BINARY_NAME) (skipping dependency checks)..."
	@go build -ldflags "$(LDFLAGS)" -o $(BINARY_NAME) .
	@echo "Build complete: $(BINARY_NAME)"

# Dependent modules (using replace directives)
DEPS := c1p0 gobom koly pbzx xardoz

# Ensure all dependent modules are up to date
deps-tidy:
	@echo "Tidying dependencies..."
	@for dep in $(DEPS); do \
		if [ -f "$$dep/go.mod" ]; then \
			echo "Tidying $$dep..."; \
			(cd $$dep && go mod tidy) || exit 1; \
		fi; \
	done
	@go mod tidy
	@echo "Dependencies tidied"

# Build dependent modules (if they have build targets)
deps-build:
	@echo "Building dependent modules..."
	@for dep in $(DEPS); do \
		if [ -f "$$dep/Makefile" ]; then \
			echo "Building $$dep..."; \
			$(MAKE) -C $$dep build || exit 1; \
		else \
			echo "Verifying $$dep compiles..."; \
			(cd $$dep && go build ./...) || exit 1; \
		fi; \
	done
	@echo "Dependent modules built"

# Test dependent modules
deps-test:
	@echo "Testing dependent modules..."
	@for dep in $(DEPS); do \
		echo "Testing $$dep..."; \
		(cd $$dep && go test ./...) || exit 1; \
	done
	@echo "Dependent modules tested"

# Ensure dependencies are in sync and valid
deps: deps-tidy
	@echo "Verifying dependencies compile..."
	@for dep in $(DEPS); do \
		if [ -d "$$dep" ]; then \
			echo "Verifying $$dep..."; \
			(cd $$dep && go build ./...) || exit 1; \
		else \
			echo "Warning: $$dep directory not found"; \
		fi; \
	done
	@echo "Dependencies verified"

#
# Install the binary to GOBIN or ~/go/bin
install: build
	@echo "Installing $(BINARY_NAME)..."
	@go install -ldflags "$(LDFLAGS)" .
	@echo "Installation complete"

# Run tests (with dependency tests)
test: deps-test
	@echo "Running crate tests..."
	@go test -v ./...

# Explicitly require a Mac: a skipped suite is not evidence of compatibility.
test-compat:
	@test "$$(uname -s)" = Darwin || { echo "test-compat requires macOS"; exit 1; }
	go test -count=1 -tags=compat -run '^(TestPackageCompatibility|TestScriptsCompatibility|TestPbzxCompatibility|TestRulesCompatibility)$$' -v .

test-compat-linux: export CRATE_TEST_LINUX=1
test-compat-linux: test-compat

# Run tests without dependency tests (faster)
test-fast:
	@echo "Running crate tests..."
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
	@echo "Cleaning dependent modules..."
	@for dep in $(DEPS); do \
		if [ -f "$$dep/Makefile" ]; then \
			$(MAKE) -C $$dep clean || true; \
		fi; \
	done
	@echo "Clean complete"

# Clean everything including dependencies
clean-deps: clean
	@echo "Cleaning dependent modules..."
	@for dep in $(DEPS); do \
		if [ -f "$$dep/Makefile" ]; then \
			$(MAKE) -C $$dep clean || true; \
		fi; \
	done

# Clean everything including reference packages
clean-all: clean
	@echo "Cleaning reference packages and analysis files..."
	@rm -f *-reference-*.xml
	@rm -f unsigned.pkg
	@rm -f python-*.pkg
	@rm -f santa.pkg
	@echo "Deep clean complete"

# Format code (including dependencies)
fmt:
	@echo "Formatting code in dependent modules..."
	@for dep in $(DEPS); do \
		if [ -d "$$dep" ]; then \
			(cd $$dep && go fmt ./...) || true; \
		fi; \
	done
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
	@GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BINARY_NAME)-linux-amd64 .
	@echo "Linux build complete: $(BINARY_NAME)-linux-amd64"

build-darwin:
	@echo "Building for macOS..."
	@GOOS=darwin GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BINARY_NAME)-darwin-amd64 .
	@echo "macOS build complete: $(BINARY_NAME)-darwin-amd64"

build-windows:
	@echo "Building for Windows..."
	@GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BINARY_NAME)-windows-amd64.exe .
	@echo "Windows build complete: $(BINARY_NAME)-windows-amd64.exe"

# Build for all platforms
build-all: build-linux build-darwin build-windows
	@echo "All platform builds complete"

# Help target
help:
	@echo "Available targets:"
	@echo "  build          - Build the binary (with dependency checks)"
	@echo "  build-fast     - Build the binary (skip dependency checks)"
	@echo "  install        - Build and install the binary"
	@echo "  test           - Run tests (including dependency tests)"
	@echo "  test-compat    - Compare Apple and Crate packages on macOS"
	@echo "  test-compat-linux - Also build packages in Podman and verify them on macOS"
	@echo "  test-fast      - Run tests (skip dependency tests)"
	@echo "  test-coverage  - Run tests with coverage report"
	@echo "  deps           - Verify dependencies are up to date and compile"
	@echo "  deps-build     - Build all dependent modules"
	@echo "  deps-test      - Test all dependent modules"
	@echo "  deps-tidy      - Run 'go mod tidy' on all dependencies"
	@echo "  clean          - Remove build artifacts and test files"
	@echo "  clean-deps     - Clean including dependent modules"
	@echo "  clean-all      - Remove everything including reference packages"
	@echo "  fmt            - Format code (including dependencies)"
	@echo "  lint           - Run linter (requires golangci-lint)"
	@echo "  build-linux    - Build for Linux"
	@echo "  build-darwin   - Build for macOS"
	@echo "  build-windows  - Build for Windows"
	@echo "  build-all      - Build for all platforms"
	@echo "  help           - Show this help message"

