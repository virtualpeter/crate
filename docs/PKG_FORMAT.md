# Making a Crate package readable by macOS Installer

This is the format Crate writes for an **unsigned, flat component package**
containing files. It describes the configuration verified against Apple's
`pkgbuild --compression legacy` and `--compression latest`, not every format
that Installer supports. The gzip payload is the default; [pbzx](#payload-pbzx-with---compression-latest) is optional.

**A readable XAR is not enough.** Apple's `xar` could unpack an old Crate
package and `installer -pkginfo` could display its title. Yet the command
`pkgutil --payload-files` printed `cpio read error: bad file format`
and returned exit status **0**. Always check the actual paths, the extracted
contents and the bill of materials (BOM) as well as the Installer metadata.

- [Build and check a known example](#build-and-check-a-known-example)
- [XAR header, TOC and heap](#xar-header-toc-and-heap)
- [Payload: one gzip stream containing odc CPIO](#payload-one-gzip-stream-containing-odc-cpio)
- [Payload: pbzx, with `--compression latest`](#payload-pbzx-with---compression-latest)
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
go run . build --binary "$work/hello" --output "$pkg" \
  --id org.example.hello --version 1.0.0 --location /usr/local/bin
```

This uses the Go writers, `xardoz` and `gobom`, which are the default on
macOS and Linux. To test Apple's writers, set `CRATE_XAR_BACKEND=libxar` and
`CRATE_BOM_BACKEND=mkbom`; each selector is independent, so setting only one
mixes the two. For a Linux build, transfer the **original `.pkg`** to the Mac,
create a fresh `work` directory and set `pkg` to its absolute path. Do not
expand and flatten it in transit: that would replace the XAR being tested.

On macOS, inspect the package without installing it:

```sh
/usr/bin/xar --dump-header -f "$pkg"
/usr/bin/xar --dump-toc="$work/toc.xml" -f "$pkg"
/usr/bin/xar -tf "$pkg"
/usr/sbin/pkgutil --expand "$pkg" "$work/expanded"
/usr/sbin/pkgutil --expand-full "$pkg" "$work/full"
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
   staged content at the XAR level. `--scripts` also writes a `Scripts`
   member. Crate does not emit a distribution installer.
2. `pkgutil --expand` produces the three members. `--payload-files` lists
   `.` and `./hello`, plus `./._hello` when the source file has extended
   attributes. The install location belongs in
   `PackageInfo`, so the payload must not also contain `./usr/local/bin/hello`.
3. `lsbom` lists the same two paths. The executable is mode `100755`,
   owner `0/0`, size `21`, checksum `1294090613`. `tar` identifies gzip
   and POSIX octet-oriented CPIO and shows the same file size and ownership.
   `wc -c` reports `512` for the full archive; `cksum` reports
   `1294090613 21` for the extracted file.
4. Installer returns package information and a choices plist with at least
   one choice. Neither query installs files or verifies distribution trust.

The [builder](../internal/pkg/builder.go) walks the input once into an
in-memory [manifest](../internal/pkg/manifest.go) holding only metadata:
names in archive order, modes, times, sizes, symlink targets and hard-link
groups. `Payload`, `Bom`, the `PackageInfo` counters and bundle inference all
come from that one snapshot, so they cannot disagree. Nothing is copied:

1. `PackageInfo` is written from the manifest before any contents are read.
2. Writing `Payload` reads each regular file once, straight from the source,
   and computes its BOM checksum from the same read. Each name of a
   hard-linked file is archived in full, as `pkgbuild` does; only the first
   read is checksummed. Symlinks are recorded without being followed.
3. The CPIO stream is gzip-compressed in parallel (below). With `xardoz`,
   it goes directly into the package; with `libxar` it goes to one temporary
   `Payload` file, because `xar` needs a file.
4. `Bom` is written from the manifest and the recorded checksums.

Memory use depends on the number of entries, not the file sizes. For
Chrome's 1,945 entries and 2.3 GB, a build used 54 MiB at peak. The only
temporary space is `Bom` and `PackageInfo`, plus `Payload` for `libxar`.

`mkbom` needs a real directory, so the optional `mkbom` backend materialises
the manifest under `$TMPDIR` and runs `mkbom` on that copy. The copy keeps
modes, times, symlinks and hard links. `Payload` still streams from the
source. The default `gobom` backend needs no copy.

Each file is opened with `O_NOFOLLOW` and checked against the manifest
before and after reading it. A changed device and inode, type, size or
modification time stops the build: the result would no longer match the
snapshot used for the BOM and counters. Only package trees that are not
being modified. File and symlink times are preserved; extended attributes,
ACLs and resource forks are not. Devices, FIFOs and sockets are rejected
during the walk.

**Check the source modes before packaging.** Crate preserves permissions,
including setuid, setgid and sticky bits, even for single binaries, unless
JSON metadata overrides the mode. The default UID and GID are zero in the
payload and BOM. A setuid executable can therefore be installed as
setuid-root. Only package trusted trees.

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

Crate's Go writer streams `Payload` into the package before the BOM exists,
so it reserves a **fixed-size TOC**. The XML is padded with spaces before
`</xar>` to `U = 4096` bytes and stored in one uncompressed (stored) deflate
block, which is still valid zlib: `C = 2 + 5 + 4096 + 4 = 4107`. The heap
therefore always starts at `H = 4135`. Its layout is:

```text
Heap offset                        Contents
0                                  SHA1(stored TOC), 20 bytes
20                                 Payload, written as it is compressed
20 + Payload.length                Bom, zlib-compressed
20 + Payload.length + Bom.length   PackageInfo, zlib-compressed
```

After the last member, the writer fills in the header, TOC and digest at the
start of the file. Readers use only the offsets, so the member order is
free; Apple's `xar`, `pkgutil` and `installer` accept this layout. The
uncompressed TOC costs about 3 KiB. An older writer rewrote a longer TOC in
place after writing the heap and overwrote the first member; a reserved,
fixed-size TOC cannot grow.

**XAR encoding and payload compression are different layers.** Like
`pkgbuild` and the [macOS backend](../internal/pkg/libxar_backend.go),
`xardoz` compresses `Bom` and `PackageInfo` with `<encoding style="application/x-gzip"/>`
— which in XAR v1 is a **zlib** (RFC 1950) stream, not a `1f 8b` gzip file.
The XML `archived-checksum` and `extracted-checksum` are hex SHA-1 hashes of
the stored and XAR-decoded bytes respectively. Both backends leave `Payload`
uncompressed at the XAR layer (`application/octet-stream`, `libxar`'s
`--no-compress='^Payload$'`), so `size` equals `length` and both checksums
hash the **gzip file**, not the CPIO inside it. The bytes at
`H + Payload.offset` must start with the gzip magic `1f 8b` for this package
format; a second compression layer let `xar` extract a good gzip file while
`pkgutil` failed to read it directly. The TOC digest and member hashes are
not code signatures.

`xardoz.NewWriter` hashes `Payload` as it is written, so the TOC always
describes the bytes in the heap. `Finish` compresses `Bom` and `PackageInfo`
after it. `xardoz.Create` wraps the writer for three finished files. It
accepts only nonempty regular files, ignores other entries, rejects an
output that aliases an input, and fails if a member's size changes while it
is copied. The writer syncs and closes a temporary package on the
destination filesystem, then renames it over the output. A failed write
cannot publish a partial XAR or alter an existing one.

## Payload: one gzip stream containing odc CPIO

The manifest passes its entries to
[WritePackageArchive](../c1p0/odc.go), which reads each file through a
callback. The CPIO stream is compressed by Crate's
[parallel gzip writer](../internal/pkg/pgzip.go) (Unix OS byte `3`). This
works like `pigz`: the stream is cut into 1 MiB chunks and compressed on
every CPU. Each chunk is primed with the previous chunk's last 32 KiB as a
preset dictionary, which is deflate's whole window, and ends with a sync
flush. The chunks concatenate into **one** gzip member with one deflate
stream, a CRC-32 and a length: not a multi-member file. Compression is about
the same as serial gzip, and the output is byte-identical whatever the
number of CPUs. Chrome took 7.7 seconds on 10 cores and 27 seconds on
one. Finish the CPIO trailer and padding and close gzip to write its footer
before archiving.

After decompression, the first six bytes are ASCII `070707` (portable
ASCII, also called `odc`). Generic `cpio` and `tar` can also read `070701`
(`newc`). In a controlled swap with Apple's `Bom` and `PackageInfo`,
`pkgutil` rejected `newc` even when the native `/usr/bin/cpio` produced it
and XAR stored `Payload` uncompressed. That command is a test control only.
The standalone CLI, `Writer`, `NewWriter` and `CreateArchive` have been
removed. Use [c1p0.CreatePackageArchive](../c1p0/README.md) for Installer.

## Payload: pbzx, with `--compression latest`

`crate build --compression pbzx` (or `latest`) and
`pkgbuild --compression latest --min-os-version 10.10` or later replace the
gzip stream with a **pbzx** container around the same odc CPIO. XAR still
stores `Payload` unencoded (`application/octet-stream`), so the heap bytes
start with `pbzx` instead of `1f 8b`. PackageInfo differs from a gzip
package only by `minimumSystemVersion`, which Crate sets to `--min-os-version`
(default `12.0` for pbzx). `Scripts` stays gzip.

```
0   4   "pbzx"
4   8   chunk size, big-endian (16 MiB = 0x1000000)
then, for each chunk:
    8   uncompressed size
    8   stored size
    n   stored bytes
```

All integers are big-endian. A chunk holds 16 MiB of CPIO, except the last.
If the stored size equals the uncompressed size the bytes are raw, which is
how both pkgbuild and Crate store a chunk that would not shrink, such as a
final chunk of a few bytes. Otherwise the bytes are a complete **.xz file**:

- Stream header `FD 37 7A 58 5A 00`, flags `00 00` (check `None`), CRC-32.
- One block, whose header is `02 00 21 01 16 00 00 00` plus CRC-32: LZMA2
  filter, 8 MiB dictionary, no stored sizes.
- LZMA2 chunks with `lc=3 lp=0 pb=2`, the first resetting the dictionary
  and setting the properties, then the end byte `00` and padding to 4 bytes.
- An index of one record, and the footer ending `YZ`.

Chunks are independent, so each one is compressed on its own CPU and the
result is the same whatever the number of CPUs.

Crate writes this with its own encoder, [pbzx](../pbzx/README.md), which
has no dependencies and no cgo, so Linux builds and static binaries work.
It uses a binary-tree match finder and optimal parsing at about the effort of
`xz -6`. On 32 MiB of Chrome's framework binary it produced 41.2% against
`xz -6`'s 40.3%.

Measured on Chrome (2.3 GB, 10 cores, `--app`, macOS 26):

| Writer | Payload | Time | Peak memory |
| --- | --- | --- | --- |
| `crate --compression legacy` | 1177 MB | 7.4 s | 54 MiB |
| `pkgbuild --compression latest` | 835 MB | 108 s | 1.25 GB |
| `crate --compression pbzx` | 832 MB | 127 s | 1.0 GB |

pbzx costs about 17 times the build time of gzip for 29% less data. Apple's
`pkgutil --payload-files` decoded the whole Chrome payload in about 3 s.

Each `odc` record has a **76-byte ASCII header**. Numeric fields are
zero-padded octal, not the hexadecimal fields of `newc`:

```text
Field     magic dev ino mode uid gid nlink rdev mtime namesize filesize
Bytes         6   6   6    6   6   6     6    6    11        6       11
```

- Emit `.` first, then paths relative to it with a `./` prefix and `/`
  separators. Directories precede their children. Include empty files.
- `mode` includes the Unix file type and **all** permission bits, e.g.
  `041777` for a sticky directory and `106750` for a setuid/setgid
  executable. UID/GID default to `0/0` (root:wheel) and `rdev` is zero.
  `--owner` and JSON metadata can set other numeric owners.
- Assign synthetic `(dev, ino)` pairs in traversal order. Crate puts the
  low 18 bits of the first path's ordinal in `ino` and the next 18 in
  `dev`. Do not truncate host inode numbers; unrelated files could collide.
  Names of one regular file share the same pair and `nlink` counts only
  those names inside the tree. As in `pkgbuild`, repeat the **full data**
  for every name. Symlinks have `nlink` one; directory counts are two plus
  the number of immediate children, matching the macOS reference.
- `namesize` counts the path **in bytes including its terminating NUL**.
  Immediately after the name, write `filesize` bytes of content. A directory
  has size zero. A symlink contains the literal target bytes **without** a
  terminating NUL, even for a missing target. There is **no per-name or
  per-file alignment padding**.
- `filesize` has 11 octal digits (33 bits). Both BOM backends therefore
  have the same Crate payload limit of **8 GiB minus one byte per file**
  (`8,589,934,591` bytes). This is not a limit on the sum of the files.
  Apple's separate `pkgbuild --large-payload` format is not implemented.
  `mtime` is an unsigned Unix timestamp in seconds with the same 33-bit
  range. Six-digit fields (including `nlink` and `namesize`) are limited
  to 262,143. Overflow is an error, not a reason to shift or truncate fields.
- End with `TRAILER!!!` plus NUL, zero mode and zero data length. Pad the
  complete uncompressed stream with zeros to a multiple of 512 bytes.
  An aligned stream needs no extra block. Discard the output if any write,
  including the trailer, padding or gzip footer, or the final close fails.
- Extended attributes become `._name` AppleDouble entries. A file or
  symlink sidecar follows its owner; a directory sidecar follows the
  directory's subtree; the payload root has none. Sidecar CPIO mode is
  `100644` and `nlink` is copied from the owner. Directory `nlink` counts
  only real children, not sidecars. `--no-xattrs` omits these entries.
  Host-only attributes are omitted even when present on the source:
  quarantine, `com.apple.provenance`, `com.apple.macl`, download source
  and date, last-used dates, `com.apple.TextEncoding`, Spotlight label
  IDs, `com.apple.decmpfs` and `com.apple.fs.symlink`. Finder info,
  resource forks, `com.apple.cs.*` signatures and other app-specific
  names are kept.

## Scripts

`--scripts` archives the whole directory as a gzip odc CPIO named
`Scripts`, stored uncompressed in the XAR. Modes are preserved. PackageInfo
records `preinstall` and `postinstall` with `timeout="600"` when those
files exist. Helper files stay in the archive for the scripts to use.
The same AppleDouble rules apply inside `Scripts`.

## Bom: paths, ownership and checksums

Use the same paths, types, modes, sizes and intended ownership as the
payload. The default owner is `0/0` without changing the input files.
`--owner` and JSON metadata can set other owners. A component package's
payload root stays mode `0` and owner `0/0`, matching `pkgbuild --component`.
Assembled ancestor directories use `40755` by default, matching
`pkgbuild --root`. This is Crate's policy for these packages,
not a rule that every macOS package must have the same owner.

- With the Go backend, Crate passes the manifest and the checksums recorded
  while writing `Payload` to [gobom.WriteEntries](../gobom/catalog.go).
  `gobom.WritePackageBOM` scans a directory through the same encoder; a test
  checks that both give identical bytes for the same tree.
- With the macOS backend, [mkbom](../internal/pkg/bom.go) runs on the
  materialised copy. [NormalizePackageOwners](../gobom/bom_reader.go)
  clears only the UID and GID at offsets 6–13 of each `Paths` metadata block.
  [SetOwners](../gobom/bom_reader.go) then writes the manifest owners.
  Round-tripping through `lsbom` text and `mkbom -i` loses the hard-link
  index, shared metadata and timestamps. Use `/usr/bin/lsbom` for comparison.
- Standalone `gobom.Generate` retains source owners. Comparing it with
  Crate's BOMs without accounting for this can give false diffs.

The [Go encoder](../gobom/bom_writer.go) writes a 32-byte header: `BOMStore`
followed by six big-endian 32-bit values: version `1`, non-null block count,
index offset and length, then variables offset and length. It reserves the
first 512 bytes, writes the blocks, then the variable directory and index.
Use the offsets: Apple's `mkbom` can put the directory elsewhere.

The index starts with a slot count, including null slot zero, followed by
absolute byte offsets paired with lengths. The variable directory contains
a count, then a block ID, one-byte name length and name bytes per variable.
`BomInfo` records the number of paths plus one and, at byte 20, the low
32 bits of the sum of file and symlink sizes, counting a hard-linked file
once. The Go encoder writes `Paths`, `HLIndex`, `Size64` and an empty
`VIndex`.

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
3. Each leaf pairs a block ID for the entry ID and metadata reference with
   a block ID for the parent ID and NUL-terminated basename. Metadata includes
   type, Unix mode, UID/GID, modification time, size and checksum.
   For a symlink, size and checksum cover the target bytes without the NUL;
   the stored target length includes it.
4. A 4096-byte page starts with a 16-bit leaf flag, a 16-bit key count,
   and 32-bit next and previous page IDs. Up to 510 eight-byte pairs fit
   after this 12-byte header. A branch with `n` separator keys has `n + 1`
   children: each pair contains a child ID and its last key's block ID,
   followed by a final child ID without a key. To list all entries, descend
   to the leftmost leaf and follow next-page links. Also visiting every
   child would count later leaves repeatedly.

For **hard links**, give each name a distinct `Paths` entry ID but reuse
the same metadata block. In `HLIndex`, the key is that metadata block ID;
the value is the block ID of a separate tree for the group. Both IDs are
four-byte big-endian values. The group tree uses 64-byte pages, sorted
NUL-terminated `./path` keys and zero-length values. Only groups with at
least two packaged names get a row. The [hard-link tests](../gobom/links_test.go)
compare this structure with `mkbom` before and after owner normalization.

For each file of **4 GiB or more**, keep the low 32 bits of the size at
byte 18 of its metadata block and add one `Size64` record. The key is the
four-byte **metadata block ID**, not the path ID. The value is the full
eight-byte size, not just the high word. Both are big-endian, in separate
blocks. Sort by metadata block ID and use the same page layout as `Paths`.
For example, `4,294,967,419` bytes gives `123` in `Paths` and
`0x000000010000007b` in `Size64`. A reader uses the `Paths` size alone if
there is no matching record or the index is absent.

The [writer tests](../gobom/bom_writer_test.go) check the 510/511-entry
boundary. The [large-file tests](../gobom/size64_test.go) use `mkbom -i`
to test both sides of 4 GiB and multiple pages of `Size64` records.

For a regular file, `lsbom` prints tab-separated path, octal mode, UID/GID,
decimal byte count and decimal **POSIX `cksum`**. A directory needs only the
first three columns. The checksum covers the actual file contents. Use
MSB-first polynomial `0x04c11db7`, initial value zero, then fold in the
full file length least-significant byte first until the remaining length
is zero, and complement the result. The empty-file checksum is `4294967295`.
Go's `crc32.ChecksumIEEE` and the gzip footer CRC are not substitutes.
For the example, `cksum "$work/hello"` starts with `1294090613 21`.
For 4 GiB plus 123 zero bytes, `cksum` reports `3887939876 4294967419`.

## PackageInfo: identity and payload accounting

[PackageInfo](../internal/pkg/packageinfo.go) is serialized with
`encoding/xml`, so `&`, `<` and quotes in identifiers, versions and install
locations are escaped. The example above produces:

```xml
<?xml version="1.0" encoding="utf-8"?>
<pkg-info overwrite-permissions="true" relocatable="false" identifier="org.example.hello" postinstall-action="none" version="1.0.0" format-version="2" install-location="/usr/local/bin" auth="root">
    <payload numberOfFiles="2" installKBytes="1"></payload>
    <bundle-version></bundle-version>
    <upgrade-bundle></upgrade-bundle>
    <update-bundle></update-bundle>
    <atomic-update-bundle></atomic-update-bundle>
    <strict-identifier></strict-identifier>
    <relocate></relocate>
</pkg-info>
```

These are `pkgbuild`'s defaults: payload permissions replace existing ones
and nothing is relocated. Apple also writes `generator-version`; Installer
does not need it. Compare parsed values, not whitespace, attribute order or
empty-element syntax. Apple's bundle order is not stable either.

### Bundles

Crate infers bundles in the payload the way `pkgbuild` does, for
`--inputdir`, `--app` and `--binary` alike. A directory below the root is a
bundle if `Contents/Info.plist`, `Resources/Info.plist` or `Info.plist`
contains `CFBundleIdentifier`. The extension does not matter. A plist reached
through a symlink, such as a framework's `Resources`, belongs to the first
directory that finds it. XML and binary plists are both read.

- Each bundle gets `<bundle path id CFBundleShortVersionString CFBundleVersion/>`;
  missing versions are omitted.
- Bundles not inside another bundle are listed in `bundle-version` and
  `upgrade-bundle`.
- Every bundle whose name ends in `.app`, nested or not, is listed in
  `strict-identifier`.

`--app Sample.app` matches `pkgbuild --component`. The payload contains
`./Sample.app/...` and is installed inside `--location`. The identifier
defaults to `CFBundleIdentifier`. The version defaults to the leading digits
and dots of `CFBundleShortVersionString` as three components: `2.5b1`
becomes `2.5.0`. A missing value gives `0`. Explicit `--id` and `--version`
take precedence.

The payload root `.` takes the mode and time of the bundle's parent
directory. In the BOM, Crate sets the root's mode to `0` as Apple does,
so Installer leaves the install location's own permissions alone.

A package with more than one source, any `dest==src` value, or any `--file`
sets `install-location` to `/` and writes absolute payload paths such as
`./Applications/Sample.app` and `./private/etc/paths.d/sample`. Generated
ancestors (`./Applications`, `./usr`, `./usr/local`, `./private/etc`, and
the directory an `--inputdir` installs into) are recorded as `40755`,
matching `pkgbuild --root`. `--overwrite-permissions=false` leaves an
existing directory's permissions alone. Directories and files from the
source keep their modes. Bundle rules then follow `--inputdir`: every
top-level bundle is recorded.

### Counters

- `numberOfFiles` counts CPIO entries including `.` and directories, excluding
  `TRAILER!!!`. For `--app`, the synthetic root is not counted. The count
  includes AppleDouble `._` sidecars, as `pkgbuild` does.
- `installKBytes` is an estimate of the installed size from `lstat`, counting
  each inode once. For `--inputdir` and `--binary`, round every object,
  including the root, directories and symlinks, up to 512-byte blocks and halve
  the total. For `--app`, divide the total bytes below the root by 1024. The
  example's 160-byte root directory and 21-byte file give one block each,
  so `installKBytes="1"`.

Directory sizes depend on the file system. A Linux build can therefore
report a few KiB more or less than `pkgbuild` on APFS for the same tree.

### Default exclusions

For `--inputdir`, Crate omits `.svn` and `CVS` directories and `.DS_Store`
files, as `pkgbuild --root` does by default. Crate also omits `.git`
(a directory, or the file in a worktree or submodule) and `.hg`, which
`pkgbuild` would package. `.gitignore` and similar files are kept. `--app` copies the bundle
unfiltered, matching `--component`. In the CPIO, Crate counts a directory's
links from the archived children. `pkgbuild` takes them from the source,
including excluded entries. Installer does not rely on either.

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

To check a real file of 4 GiB plus 123 bytes, run the following separately.
The first test checksums a sparse file. The second stages a copy on macOS,
checks the size and checksum with `lsbom`, verifies `pkgutil` can find the
following file, and queries Installer without installing the package.
Allow at least 16 GiB of free temporary space for the second test.

```sh
(cd gobom && GOBOM_TEST_LARGE=1 go test -count=1 -run '^TestWriterSize64Sparse$' .)
CRATE_TEST_LARGE=1 go test -count=1 -tags=compat -run '^TestLargeFileCompatibility$' .
```

The sparse file compresses to a small `Payload`, so it does not by itself
test XAR's 64-bit lengths. The `stored-XAR-member` subtest wraps the same
CPIO in gzip with compression disabled. It verifies that the **stored
`Payload` exceeds 4 GiB**, extracts it with Apple's `xar`, compares every
byte with `cmp`, and repeats the `pkgutil` and Installer checks. The
[fast XAR tests](../xardoz/writer_test.go) also exercise member offsets
across the 32-bit boundary without allocating a multi-gigabyte heap.

The [compatibility suite](../compat_darwin_test.go) builds a single executable;
a nested tree with a space in a filename, an empty file, compressible content,
default-excluded entries and an install location containing `&`; and a tree
with hard links, symlinks, a dangling target and special mode bits. An app
bundle whose `Info.plist` has arrays and booleans before its identity keys is
compared with `pkgbuild --component`, and its parent with `--root`. Parsed
`PackageInfo` must equal Apple's, apart from `generator-version` and
the order of bundles. It pairs `libxar` or `xardoz` with `mkbom` or `gobom` in separate
processes. It also repacks identical Apple members through both XAR writers,
swaps just the payload and checks that a corrupt control fails validation.
The Linux target compiles with `CGO_ENABLED=0` and **runs** Crate inside the
container. The Mac validates the resulting files without rebuilding them.

Compare `xar` extraction with `pkgutil --expand`, then check the file list,
raw CPIO modes, numeric owners, link counts and BOM checksums. Inspect
privileged bits in the archive; unprivileged extraction can clear them.
Use `pkgutil --expand-full` to compare file bytes, symlink targets and
shared inodes under `Payload/`. Check the relationships, not the numeric
inode values. The suite also extracts Crate payloads with `tar`.

Apple may add `._` sidecars for extended attributes. Check them against
Apple's own listing, not Linux's. A sidecar can share a hard-linked file's
CPIO identity, so generic `tar` can pair the file with the sidecar instead
of its other name. Prefer `pkgutil --expand-full` for that comparison.
The pbzx test builds a 21 MiB payload that spans two chunks, with compressible
and incompressible files, and compares it with `pkgbuild --compression latest
--min-os-version 26.0`: payload listing, `lsbom`, PackageInfo, the chunk table,
`pkgutil --expand-full` contents and the Installer queries.
Timestamps, physical archive order and compression ratios can differ;
internal BOM key ordering still matters.

Use a fresh Apple `pkgbuild` control for regression tests. Other packages
may contain `Scripts`, signatures or `Distribution` XML. Crate's unsigned
component packages do not require them.

These checks passed for all five fixtures generated on Linux/arm64 and read
on macOS/arm64. They verify parsing, extraction and metadata, **not** a
privileged first installation, an upgrade over an existing app, signing,
notarization or Gatekeeper. Test installation and upgrades on a disposable
Mac or virtual machine.

### Further references

- The macOS SDK's `usr/include/xar/xar.h` (`struct xar_header`), the portable
  ASCII format in `man 5 cpio`, and the `xar`, `pkgbuild`, `pkgutil`,
  `installer`, `mkbom`, `lsbom` and `cksum` manuals.
- [XAR wire-format test](../xardoz/xar_test.go), [odc record test](../c1p0/odc_test.go)
  and [native BOM comparisons](../gobom/bom_comparison_test.go).
- Stéphane Sudre's [Flat Package Format](http://s.sudre.free.fr/Stuff/Ivanhoe/FLAT.html)
  for historical context. Use the actual Apple readers to resolve ambiguities.
