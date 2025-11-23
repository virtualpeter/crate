# crate

A cross-platform Go CLI tool for building macOS `.pkg` installer files without requiring macOS or macOS-specific tools. Built entirely in pure Go, crate can run on Linux, macOS, and other platforms.

## Features

- ✅ **Cross-platform**: Builds macOS `.pkg` files on Linux, macOS, or any Go-supported platform
- ✅ **Pure Go**: No external dependencies on macOS tools like `pkgbuild` or `productbuild`
- ✅ **No macOS required**: Create `.pkg` files without needing access to a Mac
- ✅ **Standard format**: Generates standard macOS installer packages compatible with macOS Installer

## Installation

### From Source

```bash
git clone <repository-url>
cd crate
go build -o crate
```

### Using Go Install

```bash
go install github.com/yourusername/crate@latest
```

### Build for Different Platforms

```bash
# Build for Linux
GOOS=linux GOARCH=amd64 go build -o crate-linux-amd64

# Build for macOS (on any platform)
GOOS=darwin GOARCH=amd64 go build -o crate-darwin-amd64

# Build for Windows
GOOS=windows GOARCH=amd64 go build -o crate-windows-amd64.exe
```

## Usage

### Build Command

Create a macOS `.pkg` installer from a directory or single binary:

```bash
# Package a directory
crate build --inputdir <directory> --output <output.pkg> --id <package-id> [options]

# Package a single binary
crate build --binary <binary-file> --output <output.pkg> --id <package-id> [options]
```

### Options

- `--inputdir`: Input directory containing files to package (mutually exclusive with `--binary`)
- `--binary`: Single binary file to package (mutually exclusive with `--inputdir`)
- `--binary-path`: Install path for binary (relative to `--location`). Default: binary filename
- `--output` (required): Output path for the `.pkg` file
- `--id` (required): Package identifier (e.g., `com.example.app`)
- `--version`: Package version (default: `1.0.0`)
- `--location`: Installation location on target system (default: `/usr/local/bin` for binaries, `/usr/local` for directories)

**Note**: You must provide either `--inputdir` or `--binary`, but not both.

### Examples

#### Packaging a Directory

```bash
# Create a package from a directory
crate build \
  --inputdir ./myapp \
  --output myapp.pkg \
  --id com.example.myapp \
  --version 1.0.0

# Install to a specific location
crate build \
  --inputdir ./app \
  --output app.pkg \
  --id com.example.app \
  --location /opt/myapp \
  --version 2.1.0
```

#### Packaging a macOS App Bundle

```bash
# Package an app bundle (auto-detects version and id from Info.plist, installs to /Applications by default)
crate build \
  --app ./MyApp.app \
  --output MyApp.pkg

# Override auto-detected values if needed
crate build \
  --app ./MyApp.app \
  --output MyApp.pkg \
  --version 2.0.0 \
  --location /Applications
```

#### Packaging a Single Binary

```bash
# Package a binary (installs to /usr/local/bin by default)
crate build \
  --binary ./myapp \
  --output myapp.pkg \
  --id com.example.myapp \
  --version 1.0.0

# Package a binary to a custom location
crate build \
  --binary ./myapp \
  --output myapp.pkg \
  --id com.example.myapp \
  --location /usr/local/bin \
  --version 1.0.0

# Package a binary with a custom install path
crate build \
  --binary ./myapp \
  --binary-path myapp-v2 \
  --output myapp.pkg \
  --id com.example.myapp \
  --location /usr/local/bin \
  --version 2.0.0
```

### Other Commands

```bash
# Show version
crate --version

# Show help
crate --help

# Show build command help
crate build --help
```

## How It Works

crate builds macOS `.pkg` files by creating the standard package structure:

1. **Payload**: Creates a gzip-compressed CPIO archive containing all files
2. **BOM (Bill of Materials)**: Generates binary metadata with file paths, permissions, and checksums
3. **PackageInfo**: Creates XML metadata describing the package (identifier, version, install location)
4. **XAR Archive**: Packages everything into a XAR archive (the `.pkg` format)

All components are implemented in pure Go, making it fully cross-platform.

## Dependencies

crate uses either the [xardoz](https://github.com/virtualpeter/xardoz) module (pure Go) or macOS libxar (system library) for XAR archive creation. The backend is automatically selected, but can be explicitly chosen via the `CRATE_XAR_BACKEND` environment variable.

### XAR Backend Selection

By default, crate automatically selects the best available backend:
- **On macOS**: Uses `libxar` (system library) if available, falls back to `xardoz` otherwise
- **On other platforms**: Uses `xardoz` (pure Go)

You can explicitly choose a backend:

```bash
# Use xardoz (pure Go, works on all platforms)
CRATE_XAR_BACKEND=xardoz crate build --input ./app --output app.pkg --id com.example.app

# Use libxar (macOS only, more reliable)
CRATE_XAR_BACKEND=libxar crate build --input ./app --output app.pkg --id com.example.app
```

See `internal/pkg/BACKENDS.md` for detailed documentation on backend selection.

## Project Structure

```
crate/
├── main.go                    # CLI entry point
├── internal/
│   ├── pkg/                   # Package building logic
│   │   ├── builder.go        # Main package builder
│   │   ├── xar_backend.go    # XAR backend abstraction
│   │   ├── xardoz_backend.go # xardoz backend (pure Go)
│   │   ├── libxar_backend.go # libxar backend (macOS)
│   │   ├── bom.go            # BOM file generation
│   │   ├── payload.go        # Payload (cpio+gzip) creation
│   │   ├── cpio.go           # CPIO archive writer
│   │   ├── packageinfo.go    # PackageInfo XML generation
│   │   └── BACKENDS.md       # Backend selection documentation
│   └── cmd/
│       └── build.go          # Build command handler
├── xardoz/                    # XAR library module (separate module)
│   ├── xar.go                # XAR archive creation
│   ├── cmd/
│   │   └── xardoz/
│   │       └── main.go       # xardoz CLI tool
│   └── go.mod
├── go.mod
└── README.md
```

## Development

### Prerequisites

- Go 1.25.4 or later

### Build

```bash
go build -o crate
```

### Run Tests

```bash
# Run all tests
go test ./...

# Run tests with verbose output
go test -v ./...

# Run tests with coverage
go test -cover ./...
```

### Run Locally

```bash
go run main.go build --input ./testdata --output test.pkg --id com.example.test
```

## Limitations

- **Code Signing**: The generated packages are not code-signed. For distribution, you may need to sign them separately using `codesign` and `notarize` tools (requires macOS and Apple Developer account).
- **Install Scripts**: Pre-install and post-install scripts are not currently supported (can be added in future versions).
- **Distribution Packages**: Currently creates component packages. Distribution packages (`.pkg` with multiple components) are not supported yet.

## Testing Generated Packages

To test a generated `.pkg` file on macOS:

1. Transfer the `.pkg` file to a macOS system
2. Double-click to open with Installer, or run:
   ```bash
   sudo installer -pkg yourpackage.pkg -target /
   ```
3. Verify files are installed to the specified location

## License

MIT

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.
