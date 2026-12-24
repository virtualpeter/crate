.PHONY: build clean test test-compat test-compat-linux install package sign signed-package notarize staple release crate-linux-amd64 require-clean require-release-tag help deps deps-test deps-build deps-tidy

# Binary name
BINARY_NAME=crate

# Tag when HEAD is tagged, otherwise the short commit id.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null)
LDFLAGS := $(if $(VERSION),-X main.version=$(VERSION),)
PKG_NAME := virtualpete.crate.cli-$(VERSION).pkg
LINUX_TARGET := crate-linux-amd64

# Identity defaults to the first valid Developer ID from the keychain.
# Set CRATE_CODESIGN_IDENTITY or CRATE_PKG_SIGN_IDENTITY to override.
ifeq ($(CRATE_CODESIGN_IDENTITY),)
CRATE_CODESIGN_IDENTITY := $(shell security find-identity -v -p codesigning 2>/dev/null | awk -F '"' '/Developer ID Application/ { print $$2; exit }')
endif
ifeq ($(CRATE_PKG_SIGN_IDENTITY),)
CRATE_PKG_SIGN_IDENTITY := $(shell security find-identity -v 2>/dev/null | awk -F '"' '/Developer ID Installer/ { print $$2; exit }')
endif
CRATE_CODESIGN_IDENTIFIER ?= virtualpete.crate.cli
# Notary profile: CRATE_NOTARY_PROFILE, else BUDDY_NOTARY_PROFILE.
ifeq ($(CRATE_NOTARY_PROFILE),)
CRATE_NOTARY_PROFILE := $(BUDDY_NOTARY_PROFILE)
endif
CRATE_NOTARY_WAIT ?= 30m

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

# Package the built binary with crate itself
package: build
	@echo "Packaging $(BINARY_NAME)..."
	@./$(BINARY_NAME) build --config crate.json $(if $(VERSION),--version "$(VERSION)",)
	@echo "Package complete"

# Sign the built binary with a Developer ID Application identity.
sign: build
	@test "$$(uname -s)" = Darwin || { echo "make sign is macOS-only"; exit 1; }
	@test -n "$(CRATE_CODESIGN_IDENTITY)" || { echo "no Developer ID Application identity found; set CRATE_CODESIGN_IDENTITY or install a Developer ID"; exit 1; }
	@echo "Signing $(BINARY_NAME) with $(CRATE_CODESIGN_IDENTITY)..."
	codesign --force --sign "$(CRATE_CODESIGN_IDENTITY)" --options runtime --timestamp --identifier "$(CRATE_CODESIGN_IDENTIFIER)" $(BINARY_NAME)
	@info=$$(codesign -dv --verbose=2 $(BINARY_NAME) 2>&1); \
	printf '%s\n' "$$info"; \
	case "$$info" in *Signature=adhoc*) echo "$(BINARY_NAME): ad-hoc signature rejected; use a Developer ID"; exit 1;; esac; \
	case "$$info" in *TeamIdentifier=not\ set*) echo "$(BINARY_NAME): TeamIdentifier not set"; exit 1;; esac; \
	echo "$$info" | grep -E 'TeamIdentifier=[A-Z0-9]+' >/dev/null || { echo "$(BINARY_NAME): missing TeamIdentifier"; exit 1; }
	@echo "Sign complete: $(BINARY_NAME)"

# Sign the binary, package it with crate, then sign the package.
signed-package: sign
	@test "$$(uname -s)" = Darwin || { echo "make signed-package is macOS-only"; exit 1; }
	@test -n "$(CRATE_PKG_SIGN_IDENTITY)" || { echo "no Developer ID Installer identity found; set CRATE_PKG_SIGN_IDENTITY or install a Developer ID Installer certificate"; exit 1; }
	@echo "Packaging signed $(BINARY_NAME)..."
	@./$(BINARY_NAME) build --config crate.json $(if $(VERSION),--version "$(VERSION)",) --output $(PKG_NAME:.pkg=-unsigned.pkg)
	@echo "Signing $(PKG_NAME) with $(CRATE_PKG_SIGN_IDENTITY)..."
	productsign --sign "$(CRATE_PKG_SIGN_IDENTITY)" $(PKG_NAME:.pkg=-unsigned.pkg) $(PKG_NAME)
	@rm -f $(PKG_NAME:.pkg=-unsigned.pkg)
	@pkgutil --check-signature $(PKG_NAME)
	@echo "Signed package complete: $(PKG_NAME)"

# Abort if the working tree has uncommitted or untracked files (so artefacts
# are not stamped -dirty). Used by make notarize and make release.
require-clean:
	@if [ -n "$$(git status --porcelain)" ]; then \
		echo "make: working tree is dirty; commit or stash first"; \
		git status --porcelain >&2; \
		exit 1; \
	fi

# Abort unless HEAD is tagged vX.X.X. Used by make release.
require-release-tag:
	@tag="$$(git describe --tags --exact-match 2>/dev/null || true)"; \
	if [ -z "$$tag" ]; then \
		echo "make release: HEAD is not an exact git tag (want vX.X.X)"; \
		exit 1; \
	fi; \
	printf '%s\n' "$$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$$' || { \
		echo "make release: HEAD tag \"$$tag\" is not vX.X.X"; \
		exit 1; \
	}

# Sign, package, submit to Apple's notary service, and staple the ticket.
# Needs a notarytool keychain profile:
#   xcrun notarytool store-credentials <profile> --apple-id … --team-id …
# Requires a clean git tree so the package is not stamped -dirty.
export CRATE_NOTARY_PROFILE
notarize: require-clean
	@test "$$(uname -s)" = Darwin || { echo "make notarize is macOS-only"; exit 1; }
	@test -n "$(CRATE_NOTARY_PROFILE)" || { echo "set CRATE_NOTARY_PROFILE=<notarytool keychain profile>"; exit 1; }
	$(MAKE) signed-package
	CRATE_NOTARY_WAIT="$(CRATE_NOTARY_WAIT)" ./scripts/notarize.sh "$(PKG_NAME)" "$(CRATE_NOTARY_PROFILE)"

# Finish a notarize run that was interrupted while waiting on Apple's queue.
# stapler fetches the ticket by cdhash, so this needs no submission id and does
# not resubmit. Rebuilding first invalidates the ticket.
staple:
	@test "$$(uname -s)" = Darwin || { echo "make staple is macOS-only"; exit 1; }
	@test -e "$(PKG_NAME)" || { echo "make staple: missing $(PKG_NAME); build and notarize first"; exit 1; }
	@echo "Stapling $(PKG_NAME)..."
	@if xcrun stapler staple "$(PKG_NAME)"; then \
		xcrun stapler validate "$(PKG_NAME)"; \
	else \
		echo "make staple: no ticket for $(PKG_NAME) yet"; \
		echo "make staple: if it was rebuilt since submission its cdhash changed — notarize it again"; \
		exit 1; \
	fi

# Cross-compile a static Linux amd64 binary for GitHub releases.
crate-linux-amd64:
	@echo "Building $(LINUX_TARGET) (version $(VERSION), CGO_ENABLED=0)..."
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(LINUX_TARGET) .
	@echo "Linux build complete: $(LINUX_TARGET)"

# Clean tree, vX.X.X tag on HEAD, notarize, then publish the pkg and Linux binary with gh.
# Optional: REPO=owner/name DRAFT=1 DRY_RUN=1
release: require-clean require-release-tag
	@test "$$(uname -s)" = Darwin || { echo "make release is macOS-only"; exit 1; }
	$(MAKE) crate-linux-amd64
	$(MAKE) notarize
	./scripts/release.sh "$$(git describe --tags --exact-match)" "$(PKG_NAME)" "$(LINUX_TARGET)"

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
	@rm -f $(LINUX_TARGET)
	@rm -f *.test
	@rm -f *.out
	@rm -f coverage.html
	@rm -f coverage.out
	@rm -f test-*.pkg
	@rm -f com.virtualpeter.crate-*.pkg
	@rm -f virtualpete.crate.cli-*.pkg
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
build-linux: crate-linux-amd64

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
	@echo "  package        - Build crate and package it to /usr/local/bin/crate"
	@echo "  sign           - Build and Developer ID sign the crate binary"
	@echo "  signed-package - Sign crate, package it, and Developer ID sign the pkg"
	@echo "  notarize      - Require a clean git tree, then sign, package, notarize and staple"
	@echo "  staple        - Staple the pkg after an interrupted notarize wait"
	@echo "  release       - Clean tree + vX.X.X tag, notarize, then gh release the pkg and Linux binary"
	@echo "  crate-linux-amd64 - Cross-compile Linux amd64 binary"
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
	@echo "  build-linux    - Build for Linux (crate-linux-amd64)"
	@echo "  build-darwin   - Build for macOS"
	@echo "  build-windows  - Build for Windows"
	@echo "  build-all      - Build for all platforms"
	@echo "  help           - Show this help message"
	@echo "sign: CRATE_CODESIGN_IDENTITY defaults to the first Developer ID Application identity"
	@echo "signed-package: CRATE_PKG_SIGN_IDENTITY defaults to the first Developer ID Installer identity"
	@echo "notarize: CRATE_NOTARY_PROFILE=<notarytool keychain profile> (falls back to BUDDY_NOTARY_PROFILE)"
	@echo "notarize: CRATE_NOTARY_WAIT=$(CRATE_NOTARY_WAIT) bounds the wait on Apple's queue; on timeout resume with 'make staple'"
	@echo "release: HEAD must be tagged vX.X.X; optional REPO=owner/name DRAFT=1 DRY_RUN=1"

