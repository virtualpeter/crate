# c1p0

A Go library for creating portable ASCII (`odc`) and `newc` CPIO archives.

## Overview

For Crate's macOS installer payloads, use `CreatePackageArchive` with a gzip
writer. It emits `odc` (`070707`) and returns the entry count, padded
uncompressed size in bytes and an error. See the [package format reference](../reference/PKG_FORMAT.md#payload-one-gzip-stream-containing-odc-cpio).

The standalone CLI and `CreateArchive` write `newc` (`070701`). A successful
`cpio` listing of this format does not establish Installer compatibility.

## Installation

```bash
go get github.com/virtualpeter/c1p0
```

## Usage

```go
import "github.com/virtualpeter/c1p0"
import "os"

// Create a standalone newc archive from a directory
file, _ := os.Create("archive.cpio")
defer file.Close()

err := c1p0.CreateArchive("/path/to/directory", file)
if err != nil {
    log.Fatal(err)
}
```

`newc` aligns names and file data to four bytes. `odc` does not pad
individual records. Both writers include the root directory `.`.

## License

MIT

## Miscellaneous

C1P0 is the much crappier earlier model of protocol droid type 3P0 that is fluent in a lot  less than 6 million forms of communication.