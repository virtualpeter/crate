# Making a Crate package readable by macOS Installer

This is the format Crate writes for an **unsigned, flat component package**
containing files. It describes the configuration verified against Apple's
`pkgbuild --compression legacy`, not every format that Installer supports.

**A readable XAR is not enough.** Apple's `xar` could unpack an old Crate
package and `installer -pkginfo` could display its title. Yet the command
`pkgutil --payload-files` printed `cpio read error: bad file format`
and returned exit status **0**. Always check the actual paths, the extracted
contents and the bill of materials (BOM) as well as the Installer metadata.

- [Build and check a known example](#build-and-check-a-known-example)
- [XAR header, TOC and heap](#xar-header-toc-and-heap)
- [Payload: one gzip stream containing odc CPIO](#payload-one-gzip-stream-containing-odc-cpio)
- [Bom: paths, ownership and checksums](#bom-paths-ownership-and-checksums)
- [PackageInfo: identity and payload accounting](#packageinfo-identity-and-payload-accounting)
- [Isolate a failure](#isolate-a-failure)
- [Repeat the compatibility tests](#repeat-the-compatibility-tests)

## Build and check a known example

From the repository root, with Go 1.27 or later:

```sh
work=$(mktemp -d)
printf '#!/bin/sh\necho hello\n' > "$work/hello"
chmod 755 "$work/hello"
pkg="$work/hello.pkg"
CRATE_XAR_BACKEND=xardoz CRATE_BOM_BACKEND=gobom \
  go run . build --binary "$work/hello" --output "$pkg" \
  --id org.example.hello --version 1.0.0 --location /usr/local/bin
```

Both selectors matter on macOS. `xardoz` alone changes the outer archive
but can leave Apple's `mkbom` in use. Linux selects both Go writers by
default. For a Linux build, transfer the **original `.pkg`** to the Mac,
create a fresh `work` directory and set `pkg` to its absolute path. Do not
expand and flatten it in transit: that would replace the XAR being tested.

On macOS, inspect the package without installing it:

```sh
/usr/bin/xar --dump-header -f "$pkg"
/usr/bin/xar --dump-toc="$work/toc.xml" -f "$pkg"
/usr/bin/xar -tf "$pkg"
/usr/sbin/pkgutil --expand "$pkg" "$work/expanded"
/usr/sbin/pkgutil --payload-files "$pkg"
/usr/bin/lsbom "$work/expanded/Bom"
/usr/bin/tar --numeric-owner -tvvf "$work/expanded/Payload"
gzip -dc "$work/expanded/Payload" | wc -c
/usr/bin/tar -xOf "$work/expanded/Payload" ./hello | cksum
/usr/sbin/installer -pkginfo -pkg "$pkg"
/usr/sbin/installer -showChoicesXML -pkg "$pkg"
```

For this example, verify all of the following:

1. `xar` lists `Bom`, `PackageInfo` and `Payload` at the archive root.
   The spelling and case matter. There is no `pkgroot/`, `hello` or other
   staged content at the XAR level. Crate does not emit `Scripts` or a
   distribution installer.
2. `pkgutil --expand` produces the three members. `--payload-files` lists
   **exactly** `.` and `./hello`. The install location belongs in
   `PackageInfo`, so the payload must not also contain `./usr/local/bin/hello`.
3. `lsbom` lists the same two paths. The executable is mode `100755`,
   owner `0/0`, size `21`, checksum `1294090613`. `tar` identifies gzip
   and POSIX octet-oriented CPIO and shows the same file size and ownership.
   `wc -c` reports `512` for the full archive; `cksum` reports
   `1294090613 21` for the extracted file.
4. Installer returns package information and a choices plist with at least
   one choice. Neither query installs files or verifies distribution trust.

The [builder](../internal/pkg/builder.go) stages the input once, derives
`Payload` and `Bom` from that same tree, writes `PackageInfo` from the
payload counters and then wraps the three completed members in XAR.

## XAR header, TOC and heap

The [Go XAR writer](../xardoz/xar.go) writes a 28-byte version 1 header,
a compressed table of contents (TOC) and a heap containing the digest and
members. Header numbers are unsigned and big-endian. Offsets are zero-based.

```text
Bytes    Width   Meaning
 0–3       4     ASCII xar! (78 61 72 21)
 4–5       2     header size = 28
 6–7       2     version = 1
 8–15      8     compressed TOC length C, in bytes
16–23      8     uncompressed XML length U, in bytes
24–27      4     checksum algorithm = 1 (SHA-1)
```

The last 12 bytes are **not** a truncated digest or a special unsigned
package flag. For example, `0000000000000ee300000001` means `U = 3811`
and algorithm `1`. Use the full 64-bit length even for small documents.

1. Starting at byte 28, write exactly `C` bytes of **zlib**-compressed
   UTF-8 XML. Inflating it must yield exactly `U` bytes of one `<xar>`
   document containing `<toc>`. No padding separates the header and TOC.
2. The heap starts at `H = 28 + C`. Put the 20 **binary** bytes of
   `SHA1(compressed TOC)` at `H`. Do not hash the header, uncompressed XML
   or heap. Do not write the 40-character hex representation here.
3. In `<toc>`, declare that digest with
   `<checksum style="sha1"><offset>0</offset><size>20</size></checksum>`.
   Offset zero means the beginning of the **heap**, not the file.
4. Give each `<file>` a unique ID, a top-level name, type `file`, mode,
   owner/group and a `<data>` record. Its `offset` is relative to `H`;
   `length` is the byte count stored in XAR and `size` is the byte count
   after XAR decoding. Check that `H + offset + length <= archive size`
   and that member ranges do not overlap the digest or each other.

For Crate's Go writer, the first member starts at heap offset `20`.
`PackageInfo` starts at `20 + len(Bom)` and `Payload` starts at
`20 + len(Bom) + len(PackageInfo)`. Each length is in bytes. Because these
are heap-relative offsets, there is no need to estimate the TOC length.
Compute sizes, offsets and member hashes **before** compressing the final
XML. Rewriting a longer TOC in place after writing the heap overwrote the
first member in the old writer.

**XAR encoding and payload compression are different layers.** `xardoz`
stores all three members verbatim (`application/octet-stream`), so `size`
equals `length`. The XML `archived-checksum` and `extracted-checksum` are
hex SHA-1 hashes of the stored and XAR-decoded bytes respectively. They
are identical here. For `Payload` both hash the **gzip file**, not the CPIO
inside it. The TOC digest and member hashes are not code signatures.

The [macOS backend](../internal/pkg/libxar_backend.go) may compress `Bom`
and `PackageInfo`, but uses `--no-compress='^Payload$'` when creating the
XAR. The bytes at `H + Payload.offset` must already start with the gzip
magic `1f 8b` for this package format. A second compression layer let
`xar` extract a good gzip file while `pkgutil` failed to read it directly.

## Payload: one gzip stream containing odc CPIO

[CreatePayload](../internal/pkg/payload.go) wraps
[CreatePackageArchive](../c1p0/odc.go) in gzip (Unix OS byte `3`). Finish
the CPIO trailer and padding, close gzip to write its footer, and close the
file before hashing or archiving it.

After decompression, the first six bytes are ASCII `070707` (portable
ASCII, also called `odc`). The standalone `c1p0.CreateArchive` writes
`070701` (`newc`). Generic `cpio` and `tar` can read both. In a controlled
swap with Apple's `Bom` and `PackageInfo`, `pkgutil` rejected `newc` even
after XAR compression was disabled for `Payload`.

Each `odc` record has a **76-byte ASCII header**. Numeric fields are
zero-padded octal, not the hexadecimal fields of `newc`:

```text
Field     magic dev ino mode uid gid nlink rdev mtime namesize filesize
Bytes         6   6   6    6   6   6     6    6    11        6       11
```

- Emit `.` first, then paths relative to it with a `./` prefix and `/`
  separators. Directories precede their children. Include empty files.
- `mode` includes the Unix file type and permissions, e.g. `040755` for
  a directory and `100755` for an executable. Crate writes UID/GID `0/0`
  (root:wheel), `dev` and `rdev` zero, `nlink` one and sequential inode
  numbers. `mtime` is Unix time in seconds. Do not truncate an overflowing
  field or let it shift the following fields.
- `namesize` counts the path **in bytes including its terminating NUL**.
  Immediately after the name, write `filesize` bytes of content. A directory
  has size zero. There is **no per-name or per-file alignment padding**.
- End with `TRAILER!!!` plus NUL, zero mode and zero data length. Pad the
  complete uncompressed stream with zeros to a multiple of 512 bytes.
  Only then is the uncompressed length known.

## Bom: paths, ownership and checksums

Use the same staged paths, types, modes, sizes and intended ownership as
the payload. Crate normalizes package ownership to `0/0` without changing
the input files. This is Crate's policy for these packages, not a rule
that every macOS package must have the same owner.

- With the macOS backend, [GenerateBOM](../internal/pkg/bom.go) runs `mkbom`, reads the
  listing with `lsbom`, replaces the ownership column and rebuilds with
  `mkbom -i`. For a manual comparison use Apple's `/usr/bin/lsbom`, not
  the similarly named Go CLI.
- The [Go writer](../gobom/bom_writer.go) uses `WritePackageBOM` for the
  same ownership policy. Standalone `gobom.Generate` retains source owners.
  Comparing the two APIs without accounting for this can give false diffs.

The [binary structures](../gobom/bom_format.go) use big-endian numbers.
The Go writer's 32-byte header begins with `BOMStore` followed by six
32-bit values: version `1`, non-null block count, index offset and length,
then variables offset and length. The writer pads to byte 512 before the
variables. Block pointers are absolute byte addresses and lengths; block
index zero is null. Named variables include `BomInfo`, `Paths`, `HLIndex`,
`VIndex` and `Size64`. The last three are empty indexes in this writer.
A matching magic string or a particular BOM file size does not prove the
indexes are readable.

The `Paths` tree maps **(parent entry ID, basename)** to file metadata:

1. Give `.` entry ID `1` and parent `0`. Attach each subsequent node to
   its actual parent when walking the tree. Never choose a parent by
   iterating over a map of descendants; that produced cycles and randomly
   missing subtrees.
2. Emit siblings contiguously, sorted by name, in ascending parent-ID
   order. Crate uses a breadth-first queue. For example, `./share/data`
   and `./share/empty` must stay together before `./share/data/test file`.
   A depth-first writer lost `./share/empty` in Apple's `lsbom` even though
   Crate's own reader reconstructed it.
3. Each leaf pairs a pointer to the entry ID and metadata reference with
   a pointer to the parent ID and NUL-terminated basename. Metadata includes
   type, Unix mode, UID/GID, modification time, size and checksum. The Go
   writer groups up to 256 entries per 4096-byte leaf and links neighboring
   leaves. Its file-size field is 32 bits; files over `2^32 - 1` bytes are
   rejected rather than silently truncated.

For a regular file, `lsbom` prints tab-separated path, octal mode, UID/GID,
decimal byte count and decimal **POSIX `cksum`**. A directory needs only the
first three columns. The checksum covers the actual file contents. Use
MSB-first polynomial `0x04c11db7`, initial value zero, then fold in the file
length least-significant byte first until the remaining length is zero,
and complement the result. The empty-file checksum is `4294967295`.
Go's `crc32.ChecksumIEEE` and the gzip footer CRC are not substitutes.
For the example, `cksum "$work/hello"` starts with `1294090613 21`.

## PackageInfo: identity and payload accounting

[PackageInfo](../internal/pkg/packageinfo.go) is well-formed XML. The
example above produces the equivalent of:

```xml
<pkg-info format-version="2" identifier="org.example.hello" version="1.0.0"
          relocatable="true" overwrite-permissions="false" followSymLinks="false"
          install-location="/usr/local/bin" auth="root">
  <payload installKBytes="0" numberOfFiles="2"/>
</pkg-info>
```

The identifier, version and install location must describe the intended
package. Use XML-safe attribute values. Crate sets `relocatable` for
single-binary mode and clears it for directory mode. Compare parsed values,
not whitespace, attribute order, XML declarations or optional elements
added by other builders.

- `numberOfFiles` counts **every CPIO entry including `.` and directories**,
  excluding `TRAILER!!!`. Here that is `.` and `./hello`.
- `installKBytes` is the padded, **uncompressed** CPIO length divided by
  1024 with integer division. It is not the gzip length, the `.pkg` size
  or the sum of installed file sizes. The example has 78 bytes for `.`,
  105 for `./hello` and 87 for the trailer. Those 270 bytes pad to 512,
  so `installKBytes="0"` is expected.

## Isolate a failure

- **`Checksum style mismatch!` or unknown hashing algorithm:** check the
  big-endian header fields, the TOC checksum style and the two TOC lengths.
  The unsigned format has no 12-byte header digest.
- **`Checksums do not match!` or `xar` cannot open the file:** recompute the
  digest over the compressed TOC, check the first 20 heap bytes, then verify
  member ranges and checksums. Repack known-good Apple members through both
  XAR writers to isolate the container.
- **`xar` works but `pkgutil --payload-files` fails:** first check for
  double compression at the raw heap offset. Then check gzip integrity,
  `070707`, name lengths, record boundaries and trailer. A successful
  `tar` listing of the extracted member is not sufficient.
- **Corrupt BOM, missing paths or different checksums:** compare both
  outputs with Apple's `lsbom`. Check parent IDs and sibling order before
  investigating permissions, `0/0` ownership or `cksum` differences.
- **Installer rejects metadata or shows the wrong size:** parse the XML,
  check the install location against the relative paths, and recompute
  both counters from that package's own CPIO stream.

## Repeat the compatibility tests

Run from the repository root. See [test prerequisites](../README.md#run-tests)
and [backend selection](../internal/pkg/BACKENDS.md).

```sh
make test                # all four Go modules, including nested modules
make test-compat         # macOS: pkgbuild plus four Crate combinations
make test-compat-linux   # also write the packages inside Linux using Podman
```

The [compatibility suite](../compat_darwin_test.go) builds a single executable
and a nested tree with a space in a filename, an empty file and compressible
content. It pairs `libxar` or `xardoz` with `mkbom` or `gobom` in separate
processes. It also repacks identical Apple members through both XAR writers,
swaps just the payload and checks that a corrupt control fails validation.
The Linux target compiles with `CGO_ENABLED=0` and **runs** Crate inside the
container. The Mac validates the resulting files without rebuilding them.

Compare `xar` extraction with `pkgutil --expand`, then compare the file list,
extracted bytes, modes, numeric owners and BOM checksums with the fixture and
reference. Apple may add `._` sidecars for extended attributes. Check those
against Apple's own payload and counters; do not require Linux to invent
them. Ignore differences in timestamps, inodes, physical archive order and
compression ratios. This does not relax the internal BOM key ordering.

The older [reference project](Makefile) uses the third-party `packagesbuild`
tool. Its extra `Scripts` member and the signatures or `Distribution` XML in
other vendors' packages are not requirements for Crate's component packages.
Use a fresh Apple `pkgbuild` control for regression tests.

These checks passed for both fixtures generated on Linux/arm64 and read
on macOS/arm64. They verify parsing and extraction, **not** a privileged
installation, app bundle behavior, signing, notarization or Gatekeeper.

### Further references

- The macOS SDK's `usr/include/xar/xar.h` (`struct xar_header`) and the
  `xar`, `pkgbuild`, `pkgutil`, `installer`, `mkbom`, `lsbom` and `cksum` manuals.
- [XAR wire-format test](../xardoz/xar_test.go), [odc record test](../c1p0/odc_test.go)
  and [native BOM comparisons](../gobom/bom_comparison_test.go).
- Stéphane Sudre's [Flat Package Format](http://s.sudre.free.fr/Stuff/Ivanhoe/FLAT.html)
  for historical context. Use the actual Apple readers to resolve ambiguities.
