# c1p0

A pure Go library for reading and writing the portable ASCII (`odc`, magic
`070707`) CPIO stream inside a macOS Installer `Payload` or Apple `.xip`
archive. It runs on Linux and macOS without cgo, external Go modules or a
system `cpio` command.

**Only package trusted inputs.** `CreatePackageArchive` records every entry
as `root:wheel` (UID/GID `0/0`). `WritePackageArchive` writes each entry's
`UID` and `GID`; the zero value is `root:wheel`. Modes keep setuid, setgid
and sticky bits. A setuid executable can become setuid-root when installed.

## Write a payload

```bash
go get github.com/virtualpeter/c1p0
```

Pass a stable directory tree and an `io.Writer` to `CreatePackageArchive`.
The caller handles compression and must check both gzip and destination
close errors. Keep the output outside the input tree and discard it on error.

```go
import (
    "compress/gzip"
    "errors"
    "os"

    "github.com/virtualpeter/c1p0"
)

func writePayload(root, path string) (int, int64, error) {
    out, err := os.Create(path)
    if err != nil {
        return 0, 0, err
    }
    gz := gzip.NewWriter(out)
    gz.Header.OS = 3 // Unix
    count, size, err := c1p0.CreatePackageArchive(root, gz)
    return count, size, errors.Join(err, gz.Close(), out.Close())
}
```

`count` includes `.` and every path, but not `TRAILER!!!`. `size` is the
uncompressed byte count including the trailer and final 512-byte block
padding. There is no padding between records.

### Write from a list of entries

`WritePackageArchive(out, entries, open)` archives a tree you have already
described, without a directory walk. List `.` first, then `./`-prefixed
paths with each directory before its contents. Give every name of a
hard-linked file the same nonzero `Inode`. For each regular file, `open(i)`
returns a reader for exactly `entries[i].Size` bytes. A size mismatch or an
error from `Close` stops the archive, so the reader can check that the source
hasn't changed, or hash the contents as they pass. Crate uses this to stream
files from the source and compute BOM checksums in a single read.
`CreatePackageArchive` is a directory scan followed by this call.

## Supported inputs and limits

- Directories, regular files, regular-file hard links and symlinks (including
  dangling ones). Symlinks store the target text, not the target's contents.
  FIFOs, sockets and devices are rejected.
- Maximum file size: **8 GiB minus one byte** (8,589,934,591 bytes). The same
  11-octal-digit limit applies to non-negative Unix modification times.
- Link counts and pathname lengths including the terminating NUL must fit
  six octal digits (262,143). Overflow and short writes return errors.

The format follows the portable ASCII section of macOS `cpio(5)` and the
output of `pkgbuild --compression legacy`. See Crate's
[format reference](../docs/PKG_FORMAT.md#payload-one-gzip-stream-containing-odc-cpio)
for the wire layout and native compatibility checks.

## License

[MIT](LICENSE)