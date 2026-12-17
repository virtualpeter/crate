# gobom

A pure Go library and CLI tools for creating and reading macOS BOM (Bill of Materials) files.

## Overview

`gobom` provides functionality to generate and read BOM files used in macOS package installation. It includes a full implementation of the BOM format based on the bomutils project, making it cross-platform compatible.

`Generate` preserves source ownership. Crate uses `WritePackageBOM` to match
the payload's root:wheel ownership. See the [package format reference](../reference/PKG_FORMAT.md#bom-paths-ownership-and-checksums)
for path ordering, checksum examples and validation with Apple's `lsbom`.

## Installation

### Library

```bash
go get github.com/virtualpeter/gobom
```

### CLI Tools

```bash
# Build CLI tools
cd gobom
make build-cli

# Or install to GOBIN
make install
```

## Usage

### Library

```go
import "github.com/virtualpeter/gobom"

// Generate a BOM file from a directory
err := gobom.Generate("/path/to/directory", "/path/to/output.bom")
if err != nil {
    log.Fatal(err)
}

// Read a BOM file
entries, err := gobom.ReadBOM("/path/to/bom.bom")
if err != nil {
    log.Fatal(err)
}

for _, entry := range entries {
    fmt.Printf("%s\t%o\t%d/%d\n", entry.Path, entry.Mode, entry.UID, entry.GID)
}
```

### CLI Tools

#### mkbom

Create a BOM file from a directory:

```bash
mkbom /path/to/directory output.bom
```

With options:

```bash
mkbom -u 0 -g 80 /path/to/directory output.bom
```

#### lsbom

List contents of a BOM file:

```bash
lsbom bom-file
```

List only paths:

```bash
lsbom -s bom-file
```

Custom format:

```bash
lsbom -p "fm/scl" bom-file
```

## Features

- **Pure Go implementation**: Full BOM format implementation, no external dependencies
- **Cross-platform**: Works on Linux, macOS, Windows, and other platforms
- **CLI tools**: `mkbom` and `lsbom` command-line tools compatible with macOS versions
- **Full format support**: Implements complete BOM format with tables, indices, and tree structures
- **File checksums**: Uses POSIX `cksum`, including the file length.

## CLI Tools

### mkbom

Creates BOM files from directory structures. Compatible with macOS `mkbom` tool.

**Options:**
- `-u uid`: Force user ID (default: 0)
- `-g gid`: Force group ID (default: 0)
- `-i`: Treat source as file list (not yet implemented)
- `-h`: Show help

### lsbom

Lists contents of BOM files. Compatible with macOS `lsbom` tool.

**Options:**
- `-s`: Print pathnames only
- `-f`: List files
- `-d`: List directories
- `-l`: List symbolic links
- `-p params`: Print specific parameters (f=filename, m=mode, u=uid, g=gid, s=size, c=checksum, etc.)
- `-h`: Show help

## Building

```bash
# Build library
make build

# Build CLI tools
make build-cli

# Run tests
make test

# Install CLI tools
make install
```

## License

MIT

