# xardoz

A pure Go library and CLI tool for creating XAR archives, compatible with macOS `.pkg` installer files.

## Overview

XAR (eXtensible ARchiver) is the archive format used by macOS `.pkg` installer packages. `xardoz` provides a pure Go implementation that can create XAR archives without requiring macOS-specific tools, making it suitable for cross-platform development and CI/CD pipelines.

## Features

- Pure Go implementation (no CGO dependencies)
- Creates XAR archives compatible with macOS `.pkg` files
- Cross-platform support (runs on Linux, macOS, Windows, etc.)
- CLI tool for creating XAR archives
- Library API for programmatic use

## Installation

### As a Library

```bash
go get github.com/virtualpeter/xardoz
```

### As a CLI Tool

```bash
git clone <repository>
cd xardoz
go build -o xardoz ./cmd/xardoz
```

## Usage

### CLI

Create a XAR archive from a directory containing package files:

```bash
xardoz --input ./package-contents --output package.pkg
```

The input directory should contain:
- `Bom` - Bill of Materials file
- `PackageInfo` - Package metadata XML
- `Payload` - Compressed CPIO archive of files

**Options:**
- `--input DIR` - Input directory containing files to package (required)
- `--output FILE` - Output XAR archive file path (required)
- `--help` - Show help message
- `--version` - Show version information

### Library API

```go
import "github.com/virtualpeter/xardoz"

// Create a XAR archive
err := xardoz.Create("/path/to/input/dir", "/path/to/output.pkg")
if err != nil {
    log.Fatal(err)
}
```

## XAR Format

XAR archives have the following structure:

1. **Header** (28 bytes):
   - Magic number: `xar!`
   - Header size
   - Version
   - Compressed and uncompressed TOC lengths (64 bits each)
   - Checksum algorithm (32 bits, SHA-1 for this writer)

2. **TOC** (zlib-compressed XML):
   - File metadata
   - File offsets and sizes
   - Checksums

3. **Heap**:
   - SHA-1 digest of the compressed TOC at heap offset zero
   - Unmodified file contents starting at heap offset 20. The `Payload`
     member is already gzip-compressed and must not be compressed again.

See the [package format reference](../reference/PKG_FORMAT.md#xar-header-toc-and-heap)
for byte offsets, digest inputs and how to check an archive on macOS.

## Project Structure

```
xardoz/
├── go.mod              # Go module definition
├── xar.go              # Core XAR implementation
├── cmd/
│   └── xardoz/
│       └── main.go     # CLI tool
└── README.md           # This file
```

## Development

Build the CLI tool:

```bash
go build -o xardoz ./cmd/xardoz
```

Run tests:

```bash
go test ./...
```

## Related Projects

- **crate** - macOS `.pkg` builder that uses xardoz for XAR archive creation

## License

[License information]

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

