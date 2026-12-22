# gobom

A pure Go library and CLI tools for creating and reading macOS BOM (Bill of Materials) files.

## Overview

`gobom` reads and writes macOS Installer BOMs using the Go standard library.
It does not invoke `mkbom` or `lsbom` to generate a BOM.

`Generate` preserves source ownership. `WritePackageBOM` matches a payload's
root:wheel ownership. `WriteEntries` writes a BOM from an in-memory list of
`Entry` values instead of a directory, with checksums computed by `Cksum`
(POSIX `cksum`). Crate uses it to compute every checksum while it writes the
payload, so each file is read only once. Siblings may be listed in any order;
`WriteEntries` sorts them and produces the same bytes as scanning the
equivalent directory. For a fresh native `mkbom` file,
`NormalizePackageOwners` updates just the UID/GID fields in place.
`SetOwners` writes the UID and GID of named paths after that.
`ClearRootMode` sets the root entry's mode to zero, as `pkgbuild --component`
does, so Installer leaves the install location's permissions unchanged.
`ClearModes` does the same for any named paths.
See the [package format reference](../docs/PKG_FORMAT.md#bom-paths-ownership-and-checksums)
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

- **Pure Go**: Tested on macOS and Linux without cgo.
- **Paths**: Regular files, directories and symbolic links, including multi-page trees.
  Hard-linked regular files share one metadata block and a group in `HLIndex`.
- **Large files**: Files of 4 GiB or more use the `Size64` index. `ReadBOM` returns
  the full byte count in `BOMEntry.Size` (`uint64`).
  Crate's `odc` payload has a separate limit of 8 GiB minus one byte per file.
- **File checksums**: Uses POSIX `cksum`, including the file length.

## CLI Tools

### mkbom

Creates a BOM from a directory, preserving source ownership.

**Options:**
- `-u uid`, `-g gid`: Accepted for compatibility but do not override ownership.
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

On macOS, run `go test -count=1 -run '^TestWriter' -v .` to compare
`gobom` output with Apple's `mkbom` using both `lsbom` and `ReadBOM`.
The `Size64` tests use synthetic file listings by default. Set
`GOBOM_TEST_LARGE=1` to also checksum a sparse file of 4 GiB plus 123 bytes.

## Acknowledgements

`gobom` draws inspiration from Apple's `mkbom` and `lsbom` tools and the work
of Fabian Renn and contributors on [bomutils](https://github.com/hogliux/bomutils).
The reader and writer were written and tested against the output of Apple's
`mkbom` and `lsbom`.

## License

[MIT](LICENSE)

