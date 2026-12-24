# xardoz

`xardoz` reads and writes XAR containers. The writer produces the outer
archive of an unsigned macOS Installer component package. The reader opens
a XAR, including Apple `.xip` files, and decodes stored, zlib and bzip2
members. It uses only the Go standard library and runs on Linux and macOS
without cgo or native XAR tools.

## Write a package

`Create(inputDir, outputPath string) error` reads three nonempty regular
files from the input directory:

- `Bom`: the bill of materials, stored compressed (`application/x-gzip`).
- `PackageInfo`: the component's XML metadata, stored compressed (`application/x-gzip`).
- `Payload`: a gzip stream containing portable ASCII (`odc`) CPIO, stored verbatim (`application/octet-stream`).
- `Scripts`: optional gzip odc CPIO of install scripts, stored verbatim like `Payload`.

```go
import "github.com/virtualpeter/xardoz"

func packageStagedFiles() error {
    return xardoz.Create("./staged", "./example.pkg")
}
```

Other directory entries are ignored. `Create` rejects symlinks and special
files as members, and fails if a member's size changes while it is copied.
It checks the files and the bytes it writes, not the internal BOM, XML or
CPIO formats. Use [Crate](../README.md) to generate those members from an
app, directory or binary.

## Stream the payload

`NewWriter(outputPath)` returns a `Writer`. Everything written to it is
`Payload`, which goes straight into the package and is hashed on the way, so
a payload of any size is never staged, copied or held in memory. `Finish`
then stores an optional `Scripts` reader and compresses `Bom` and
`PackageInfo`, which can be produced after the payload, and publishes the
package. `Abort` discards it.

```go
w, err := xardoz.NewWriter("./example.pkg")
if err != nil {
    return err
}
if err := writeGzipPayload(w); err != nil {
    return errors.Join(err, w.Abort())
}
return w.Finish(bom, packageInfo)
```

To make this possible, the table of contents has a fixed size, so `Payload`
always starts at the same offset. The heap order is `Payload`, `Bom`,
`PackageInfo`. Apple's readers use the offsets, not the order.

The output directory must exist. The destination must be absent or a regular
file. On macOS and Linux, `Finish` syncs and closes the new package before
atomically replacing the destination. If the build fails or is aborted, an
existing package is left intact.

## Testing and format references

Run `go test ./...` here for wire-format, input and write-failure tests.
From Crate's root, `make test-compat` checks against the macOS tools and
`make test-compat-linux` adds packages built on Linux. The
[package format reference](../docs/PKG_FORMAT.md#xar-header-toc-and-heap)
describes the 28-byte header, the fixed-size stored TOC, heap-relative
offsets and SHA-1 digests, including how to test a stored member larger
than 4 GiB. The digests are format checksums, not signatures.

Thanks to Rob Braun and the original XAR contributors. Apple's `xar(1)`
and the macOS SDK's `xar/xar.h` are the format references for this writer.

## License

[MIT](LICENSE)
