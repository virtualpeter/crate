# crate

Crate builds unsigned macOS component packages (`.pkg`) on Linux and macOS.
The Linux path is pure Go. On macOS, Crate can also use the system `xar` and
`mkbom` commands. Apple's `pkgbuild` is only used as a reference in tests.

## Installation

### From Source

```bash
git clone <repository-url>
cd crate
go build -o crate
```

### Using Go Install from the checkout

```bash
go install .
```

### Build for Different Platforms

```bash
# Build for Linux
GOOS=linux GOARCH=amd64 go build -o crate-linux-amd64

# Build for macOS (on any platform)
GOOS=darwin GOARCH=amd64 go build -o crate-darwin-amd64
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

1. **Payload**: gzip-compressed portable ASCII (`odc`) CPIO with root:wheel ownership.
2. **Bom**: file paths, modes, ownership, sizes and POSIX `cksum` checksums.
3. **PackageInfo**: package identity, install location, entry count (including directories and `.`) and uncompressed archive size in whole KiB.
4. **XAR**: packages these members without compressing `Payload` a second time.

See the [macOS package format reference](reference/PKG_FORMAT.md) for the
byte layouts, a worked example and how to diagnose Installer read errors.

## Dependencies

The three Go dependencies are local modules (`c1p0`, `gobom`, `xardoz`).
Keep all three directories beside the root `go.mod`. On macOS, set **both**
selectors to exercise the Linux code path:

```bash
CRATE_XAR_BACKEND=xardoz CRATE_BOM_BACKEND=gobom \
  ./crate build --inputdir ./app --output app.pkg --id com.example.app
```

See [backend selection](internal/pkg/BACKENDS.md).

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
│   │   ├── packageinfo.go    # PackageInfo XML generation
│   │   └── BACKENDS.md       # Backend selection documentation
│   └── cmd/
│       └── build.go          # Build command handler
├── c1p0/                      # CPIO writers (odc for packages, newc standalone)
├── gobom/                     # Go BOM reader and writer
├── compat_darwin_test.go      # Apple vs Crate integration tests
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

- Go 1.27.0 or later

### Build

```bash
go build -o crate
```

### Run Tests

```bash
make test               # all four modules; go test ./... alone skips nested modules
make test-compat        # on macOS: Apple reference + four backend combinations
make test-compat-linux  # also generate packages in an offline Linux container
```

The Linux comparison requires a running Podman machine with the checkout
shared. Cache the image first with `podman pull docker.io/library/golang:1.27`.
The target builds with `CGO_ENABLED=0` and
runs the Linux binary inside Podman. The host checks the resulting packages
directly, without repacking them.

### Run Locally

```bash
go run . build --inputdir ./testdata --output test.pkg --id com.example.test
```

## Limitations

- **Signing**: Packages are unsigned. Distribution signing (`productsign`) and notarization are separate steps.
- **Install Scripts**: Pre-install and post-install scripts are not currently supported (can be added in future versions).
- **Distribution Packages**: Currently creates component packages. Distribution packages (`.pkg` with multiple components) are not supported yet.

## Testing Generated Packages

To check a package on macOS without installing it:

```bash
xar -tf yourpackage.pkg
pkgutil --payload-files yourpackage.pkg
installer -pkginfo -pkg yourpackage.pkg
installer -showChoicesXML -pkg yourpackage.pkg
```

Check the actual path list: `pkgutil` can print a CPIO error and exit zero.
The automated tests also extract and compare files, BOM entries and metadata
for a single executable and a nested directory. These checks verify parsing
and extraction, not installation, Gatekeeper approval or signing.

## License

MIT

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.
