# crate

Crate builds unsigned macOS component packages (`.pkg`) on Linux and macOS.
The Linux path is pure Go. On macOS, Crate can also use the system `xar` and
`mkbom` commands. Apple's `pkgbuild` is only used as a reference in tests.
A vendor `.dmg`, Apple `.xip` or signed `.aea` can be listed, extracted, or packaged without mounting. When a disk image already contains a finished `.pkg`, Crate copies that installer through unchanged.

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

### Disk images, XIP and AEA archives

`crate ls`, `crate extract`, `crate version` and `crate verify` read a UDIF image, Apple `.xip` or signed `.aea` in process.
`--app`, `--binary`, `--file` and JSON `src` values accept the same paths.
An `http://` or `https://` URL is downloaded once to a temp file, then opened like a local archive. The download is deleted when the command finishes unless `--save` keeps a copy.
`--save` uses the `Content-Disposition` filename, the URL basename, or `{id}-{version}` plus the sniffed extension. `--save=PATH` writes that file. `--save` on a local filespec is an error.
`-trace` or `--trace` prints fetches, archive opens and build steps to stderr.

```bash
crate -trace build --app https://example.com/App.dmg
crate build --app https://example.com/App.dmg --save
crate ls https://example.com/App.dmg
crate extract "https://example.com/App.dmg:App.app" ./out
crate build --app https://github.com/northpolesec/santa/releases/download/2026.11/santa-2026.11.dmg --save
```

```bash
crate ls GoogleChrome.dmg
crate version GoogleChrome.dmg
crate verify GoogleChrome.dmg
crate extract GoogleChrome.dmg ./out
crate extract "GoogleChrome.dmg:Google Chrome.app" "./Google Chrome.app"
crate build --app GoogleChrome.dmg
crate ls santa-2026.11.dmg
crate version santa-2026.11.dmg
crate extract santa-2026.11.dmg
crate build --app santa-2026.11.dmg
crate build --app "/Applications==GoogleChrome.dmg:Google Chrome.app"
crate ls Xcode_27.xip
crate version Xcode_27.xip
crate extract Xcode_27.xip ./out
crate build --app Xcode_27.xip
crate ls Xcode_27.3.aea
crate version Xcode_27.3.aea
crate extract Xcode_27.3.aea ./out
crate build --app Xcode_27.3.aea
```

`crate verify` decodes every mapped DMG run, every `.xip` pbzx chunk, or every
`.aea` segment, then walks the tree and reads directories, files, symlinks and xattrs.

`crate ls` indexes a `.xip` or `.aea` in process without writing the payload. On a disk
image it marks `.app` bundles and flat `.pkg` installers, and prints the identifier and
version when those can be read. `crate extract`, `crate verify` and `crate build` may
spill the decoded `.xip` or `.aea` payload to a temp file and delete it on close.

`crate extract` restores extended attributes that belong to the files, such as
Finder info, resource forks and `com.apple.cs.*` code signatures. Host-only
metadata such as quarantine, provenance, MACL and download source is omitted.

`crate version` prints `CFBundleShortVersionString` from the app's
`Info.plist`, or the vendor package version when the source is a `.pkg`.
A bare image is accepted when the volume has exactly one `.app`. When the
volume has no app and exactly one flat `.pkg`, the same commands use that
installer: `crate version` prints its version, `crate extract` writes the
`.pkg`, and `crate build --app` copies it through unchanged. Otherwise name
the payload as `Image.dmg:App.app`, `Image.dmg:Name.pkg`, `Archive.xip:App.app`
or `Archive.aea:App.app`. If a volume holds both an app and a `.pkg`, the app
is used unless the `.pkg` is named.

A copied vendor package keeps its original filename unless `--output` is set,
and keeps the vendor signature, scripts and distribution layout. `--id` and
`--version` still come from the app `Info.plist` or the package metadata, and
may name a `--save` file; they are not written back into a copied installer.
Rebuild flags such as `--scripts`, `--compression` and `--location`, extra
sources, and `dest==src` are refused for that copy. Several apps or, when
there is no app, several `.pkg` files are an error that lists the candidates.
Relative image paths in a JSON manifest resolve from the manifest directory.
Encrypted images are refused.

### Build Command

Create a macOS `.pkg` installer from directories, app bundles, binaries and files:

```bash
# Package a directory
crate build --inputdir <directory> --id <package-id> [options]

# Package a single binary
crate build --binary <binary-file> --id <package-id> [options]

# Package an app with files that install elsewhere
crate build --app /Applications==./MyApp.app --inputdir /Library==./Library --file /private/etc/paths.d/myapp==./myapp.paths --id com.example.myapp
```

### Options

- `--inputdir`: Directory whose contents are installed. Repeatable. `dest==src` installs those contents at `dest`.
- `--app`: macOS bundle, installed by name. Repeatable. `dest==src` uses `dest` as the parent directory, or as the full bundle path when `dest` ends in `.app`. A lone `--app` defaults the identifier and version to `CFBundleIdentifier` and `CFBundleShortVersionString`. XML and binary plists are both supported. The source may be a `.dmg`, `.xip` or `.aea`, or `Image.dmg:App.app` / `Archive.xip:App.app` / `Archive.aea:App.app` when the archive holds more than one app. A `.dmg` that contains no app and one `.pkg`, or `Image.dmg:Name.pkg`, is copied through as that vendor installer.
- `--binary`: Single regular file. Repeatable. `dest==src` installs the file at `dest`; a trailing slash on `dest` keeps the source filename. Set executable permissions before packaging.
- `--file`: Regular file or symlink as `dest==src`. Repeatable. A trailing slash on `dest` keeps the source filename.
- `--binary-path`: Install path for a single bare `--binary` (relative to `--location`). Default: binary filename
- `--output`: Output path for the `.pkg` file. Default: `{id}-{version}.pkg`, or the vendor filename when copying a `.pkg` from a disk image.
- `--id`: Package identifier (e.g., `com.example.app`). This is also the receipt name that `pkgutil --pkgs` lists after installation. With `--config`, `--id` selects that package from the manifest.
- `--version`: Package version (default: `1.0.0`)
- `--location`: Installation location for a single bare `--app`, `--inputdir` or `--binary` (default: `/Applications`, `/usr/local` or `/usr/local/bin`)
- `--scripts`: Directory of install scripts. `preinstall` and `postinstall` are recorded in PackageInfo. Every other file in the directory is archived with them so the scripts can use it after Installer unpacks `Scripts`.
- `--no-xattrs`: Omit AppleDouble `._` sidecars. By default Crate stores extended attributes such as Finder info, resource forks and `com.apple.cs.*` signatures. Host-only metadata such as quarantine, provenance, MACL and download source is always omitted.
- `--compression`: Payload compression. `legacy` or `gzip` (default) is gzip, which every macOS version reads. `pbzx` and `latest` write the LZMA2-based format that `pkgbuild --compression latest` uses: about 30% smaller than gzip, and several times slower to build. It needs macOS 10.10 or later. `latest` falls back to gzip when `--min-os-version` is older than 10.10; `pbzx` fails instead. `--scripts` stays gzip.
- `--min-os-version`: Records `minimumSystemVersion` in PackageInfo, as `pkgbuild --min-os-version` does. With `pbzx` it defaults to `12.0`.
- `--config`: Read packages from a JSON manifest (see below).
- `--write`: Write the nested JSON manifest to stdout and do not build. `--write=crate.json` writes that file instead.
- `--save`: Keep a URL download. `--save=PATH` writes that file. Also accepted by `ls`, `extract`, `version` and `verify`.
- `--trace`: Print fetches, archive opens and build steps to stderr. The global `-trace` flag does the same.

Install behaviour, recorded in PackageInfo. The defaults match `pkgbuild`:

- `--postinstall-action`: `none` (default), `logout`, `restart` or `shutdown`. Installer asks for it after installing.
- `--auth`: `root` (default) or `none`, for packages that install without an administrator password.
- `--overwrite-permissions`: Replace the permissions of files and directories already on disk with the payload's (default `true`).
- `--owner`: Default payload owner as `user:group`. The default is `root:wheel`. Names `root`, `wheel`, `admin` and `staff` are built in; numbers are also accepted.

Bundle rules for the top-level bundles in the payload, the settings `pkgbuild --component-plist` takes:

- `--relocatable`: Find and update a bundle the user has moved (`BundleIsRelocatable`, default `false`).
- `--version-checked`: Don't replace a newer installed bundle (`BundleIsVersionChecked`, default `true`). Turn off with `--version-checked=false`.
- `--bundle-overwrite`: `upgrade` replaces the installed bundle, removing files the new one lacks (default); `update` overwrites it and keeps extra files; `none` sets neither (`BundleOverwriteAction`).
- `--strict-identifier`: Only replace an app at the install path that has the same bundle identifier (`BundleHasStrictIdentifier`, default `true`).

Component packages have no icon or Installer branding: Finder and Installer
show the generic package icon. Those belong to product archives
(`productbuild`), which Crate does not build.

### Build statistics

After a successful build Crate prints the package and payload sizes, the
compression ratio against the files' data, the entry count, the elapsed time,
CPU time and the process's peak memory:

```
Build statistics:
  Package      259.8 MB
  Payload      259.1 MB (gzip, 37.0% of 699.5 MB of file data)
  Entries      6337
  Time         3.2s
  CPU time     8.3s (2.6 cores on average)
  Peak memory  58.2 MiB
```

Sizes use decimal units (kB, MB) and memory uses binary ones (MiB, GiB).
Peak memory and CPU time come from `getrusage`; where that is unavailable
the memory line shows the Go runtime's total instead.

JSON `src` values use the same image syntax:

```json
"app": { "src": "GoogleChrome.dmg:Google Chrome.app", "dest": "/Applications" }
```

A lone `"app": "santa-2026.11.dmg"` copies the vendor `.pkg` when that image
has no app.

### JSON manifest

`--config` reads packages nested under their ids. `crate build --config crate.json`
builds every package. `--id` builds only that package, and other flags then
override its settings. Source keys take a string, an object, or an array of
those. Relative source, `scripts` and `output` paths are resolved from the
manifest's directory. An `http://` or `https://` `src` is left unchanged.
A `dest==src` value resolves only the host `src` side.
An omitted `output` becomes `{id}-{version}.pkg` beside the manifest. Keys
beginning with `$` are ignored, so `$comment` can hold notes. The package id
is the object key; a nested `"id"` is rejected.

`"owner"` sets the package default owner, the same as `--owner`. A source
object can set `src`, optional `dest`, and metadata for every entry that
source contributes: `owner`, `mode`, `file-mode`, `dir-mode` and `xattrs`.
`mode` is for a single file. A tree uses `file-mode` and `dir-mode`. `xattrs`
replaces the host attributes; `{}` strips them. Host-only names in `xattrs`
are ignored.

`"metadata"` is a list of path rules. `path` is an absolute install path. A
path ending in `/` matches that directory and everything under it. Any other
path is an exact match. The most specific rule wins for each field: an exact
path, then the longest directory prefix, then the source object, then the
package owner, then `root:wheel`. Generated ancestor directories stay mode
`0` and owner `0/0`, and a rule that names one of them is an error.

```json
{
  "$comment": "crate build --config crate.json",
  "com.example.myapp": {
    "owner": "root:wheel",
    "app": {
      "src": "build/MyApp.app",
      "dest": "/Applications",
      "file-mode": "644",
      "dir-mode": "755"
    },
    "inputdir": ["/Library==packaging/Library"],
    "file": ["/private/etc/paths.d/myapp==packaging/myapp.paths"],
    "metadata": [
      {"path": "/Applications/MyApp.app/Contents/MacOS/MyApp", "mode": "755"}
    ],
    "scripts": "packaging/scripts",
    "compression": "pbzx",
    "min-os-version": "14.0",
    "postinstall-action": "restart",
    "version-checked": false
  }
}
```

```bash
crate build --config crate.json --id com.example.myapp --version 2.0.1
crate build --app ./MyApp.app --write=crate.json
```

A single bare `--inputdir`, `--app` or `--binary` keeps the old payload layout
and default `--location`. Any other combination, including `dest==src` or
`--file`, installs at `/` and writes absolute payload paths such as
`./Applications/MyApp.app`. Generated ancestor directories, and the directory
an `--inputdir` installs into, are recorded as `40755` `root:wheel` by
default, matching `pkgbuild --root`. `--overwrite-permissions=false` leaves
an existing directory's permissions alone. Install scripts then see `$2` as
`/`. Directory trees
preserve symlink targets (including dangling links), regular-file hard links
and modification times. Like `pkgbuild --root`, `--inputdir` leaves out
`.svn` and `CVS` directories and `.DS_Store` files. It also leaves out `.git`
(directory or file) and `.hg`. Bundles anywhere in the
payload are recorded with `pkgbuild`'s upgrade and identifier rules.

**Check permissions before building.** Crate preserves source permissions,
including setuid, setgid and sticky bits, unless a JSON mode override
replaces them. The default package owner is `root:wheel`. A setuid
executable can become setuid-root when installed.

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
# Installs /Applications/MyApp.app; id and version come from Info.plist
crate build \
  --app ./MyApp.app

# Override auto-detected values if needed
crate build \
  --app ./MyApp.app \
  --output MyApp.pkg \
  --version 2.0.0 \
  --location /Applications

# App plus Library files and a paths.d helper; installs at /
crate build \
  --app /Applications==./MyApp.app \
  --inputdir /Library==./packaging/Library \
  --file /private/etc/paths.d/myapp==./packaging/myapp.paths \
  --id com.example.myapp
```

#### Copying a vendor package from a DMG

```bash
# santa-2026.11.dmg contains santa-2026.11.pkg and no app
crate version santa-2026.11.dmg
crate extract santa-2026.11.dmg
crate build --app santa-2026.11.dmg
crate build --app "santa-2026.11.dmg:santa-2026.11.pkg" --output santa.pkg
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
# Show version: git tag when HEAD is tagged, otherwise the short commit id
crate --version

# Show help
crate --help

# Show build command help
crate build --help
```

## How It Works

crate builds macOS `.pkg` files by creating the standard package structure:

1. **Payload**: portable ASCII (`odc`) CPIO with `root:wheel` ownership by default, compressed with gzip or, with `--compression pbzx`, pbzx. Extended attributes travel as `._` AppleDouble sidecars.
2. **Bom**: file paths, modes, ownership, sizes and POSIX `cksum` checksums, including sidecar records.
3. **PackageInfo**: package identity, install location, bundle rules, entry count and estimated installed size, as `pkgbuild` writes them. `--scripts` adds `preinstall` and `postinstall` entries.
4. **Scripts**: optional gzip odc CPIO of the `--scripts` directory, stored uncompressed in the XAR like `Payload`.
5. **XAR**: packages these members without compressing `Payload` or `Scripts` a second time.

Crate walks the source once and keeps only its metadata in memory. Each
file is read once, straight from the source, to write the payload and its
BOM checksum together. The payload is gzip-compressed on all CPUs and, with
the Go XAR writer, written directly into the `.pkg`. Nothing is copied to a
staging directory unless the `mkbom` backend is selected. Chrome (2.3 GB,
1,945 entries) builds in under 8 seconds on 10 cores, using about 54 MiB of
memory. Don't modify the source during a build: a file that changes is
rejected.

When `--app` resolves to a vendor `.pkg`, Crate writes that file as-is and
does not rebuild Payload, Bom, PackageInfo or the XAR.

See the [macOS package format reference](docs/PKG_FORMAT.md) for the
byte layouts, a worked example and how to diagnose Installer read errors.

## Dependencies

Crate uses six local Go modules: [aea](aea/README.md) for signed Apple
Encrypted Archives, [c1p0](c1p0/README.md) for CPIO payloads,
[gobom](gobom/README.md) for bills of materials, [koly](koly/README.md) for
UDIF, HFS+ and APFS disk images, [pbzx](pbzx/README.md) for pbzx payload
compression and [xardoz](xardoz/README.md) for XAR containers, including `.xip` and `.pkg`.
Keep all six directories beside the root `go.mod`. These Go writers are
the default on every platform, so a Mac build uses the same code as Linux.
To use Apple's `xar` and `mkbom` instead, select them explicitly:

```bash
CRATE_XAR_BACKEND=libxar CRATE_BOM_BACKEND=mkbom \
  ./crate build --inputdir ./app --output app.pkg --id com.example.app
```

See [backend selection](internal/pkg/BACKENDS.md) for defaults and options.

## Project Structure

```
crate/
├── main.go                    # CLI entry point
├── crate.json                 # make package: install crate at /usr/local/bin/crate
├── scripts/notarize.sh        # notarytool submit and staple
├── scripts/release.sh         # gh release of the notarized pkg
├── docs/PKG_FORMAT.md         # Package format and compatibility checks
├── internal/
│   ├── pkg/                   # Package building logic
│   │   ├── builder.go        # Main package builder
│   │   ├── manifest.go       # One-pass source snapshot and streaming payload
│   │   ├── source.go         # dest==src parsing and assembled install paths
│   │   ├── pgzip.go          # Parallel single-member gzip writer
│   │   ├── xar_backend.go    # XAR backend abstraction
│   │   ├── xardoz_backend.go # xardoz backend (pure Go)
│   │   ├── libxar_backend.go # libxar backend (macOS)
│   │   ├── bom.go            # BOM file generation
│   │   ├── payload.go        # Payload (cpio+gzip) creation
│   │   ├── packageinfo.go    # PackageInfo XML generation
│   │   ├── bundles.go        # Bundle inference
│   │   ├── infoplist.go      # XML and binary Info.plist reader
│   │   ├── pkgmeta.go        # Vendor .pkg identifier and version
│   │   ├── passthrough.go    # Copy a vendor .pkg unchanged
│   │   ├── fetch.go          # HTTP(S) archive download
│   │   ├── url.go            # Remote archive path syntax
│   │   ├── trace.go          # -trace fetch, open and build steps
│   │   └── BACKENDS.md       # Backend selection documentation
│   └── cmd/
│       ├── build.go          # Build command handler
│       ├── dmg.go            # List, extract, version and verify disk images, .xip and .aea archives
│       ├── xip.go            # .xip listing, extract and metadata
│       ├── aea.go            # .aea listing, extract and metadata
│       ├── archiveflags.go   # --save and -trace for archive commands
│       ├── stats.go          # End-of-build statistics
│       └── manifest.go       # JSON build manifest (--config)
├── c1p0/                      # Installer-only odc CPIO writer
├── gobom/                     # Go BOM reader and writer
├── koly/                      # UDIF, HFS+ and APFS reader
├── aea/                       # Signed Apple Encrypted Archive reader
├── pbzx/                      # pbzx container and pure-Go LZMA2 encoder
├── compat_darwin_test.go      # Apple vs Crate integration tests
├── supply_chain_test.go       # Import allowlists and source hygiene policy
├── xardoz/                    # XAR reader and installer writer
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

`make package` builds `crate`, then uses that binary and [`crate.json`](crate.json) to write a `.pkg` that installs `/usr/local/bin/crate`. The package version is the git tag or short commit id.

On macOS, `make sign` rebuilds `crate` and signs it with the first Developer ID Application identity from `security find-identity`. `make signed-package` signs the binary, packages that signed binary, then signs the `.pkg` with the first Developer ID Installer identity. Override the identities with `CRATE_CODESIGN_IDENTITY` and `CRATE_PKG_SIGN_IDENTITY`.

`make notarize` requires a clean git tree, then builds that signed package, submits it with `notarytool`, and staples the ticket. Set `CRATE_NOTARY_PROFILE` to a profile created with `xcrun notarytool store-credentials`; `BUDDY_NOTARY_PROFILE` is used when `CRATE_NOTARY_PROFILE` is unset. `CRATE_NOTARY_WAIT` bounds the wait (default `30m`). If Apple is still processing, finish later with `make staple` and do not rebuild first.

`make crate-linux-amd64` cross-compiles a static Linux amd64 binary. `make release` requires a clean git tree and a `vX.X.X` tag on HEAD, builds that Linux binary, runs `make notarize`, then creates a GitHub release with `gh` that includes the macOS pkg and `crate-linux-amd64`. The tag must already exist on the remote (`--verify-tag`). Optional: `REPO=owner/name`, `DRAFT=1`, `DRY_RUN=1`.

### Run Tests

```bash
make test               # nested modules and go test ./...; go test ./... alone skips nested modules
make test-compat        # on macOS: Apple reference + four backend combinations
make test-compat-linux  # also generate packages in an offline Linux container
```

`go test .` at the root runs the supply-chain policy in
`supply_chain_test.go`. It holds the library modules (aea, c1p0, gobom, koly, pbzx,
xardoz) to a fixed standard-library import allowlist with no dependencies,
cgo, `unsafe`, assembly, `init` functions or `go:generate`/`go:embed`/`go:linkname`
directives. aea may also import pbzx. It limits the main module to the standard library and those six
modules, with `unsafe` only in the xattr and symlink syscall files.
URL fetches use `net/http` and `net/url` in the main module; the archive
libraries stay offline. Tests may use `net/http/httptest`. It also
requires every file in the repository to be UTF-8 text with no binary
fixtures and no hidden bidirectional or zero-width characters. A new import
or exception is a reviewed edit to that file.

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

- **Payload**: Maximum file size is 8 GiB minus one byte. Devices, sockets and FIFOs are unsupported.
- **Signing**: Packages Crate builds are unsigned. Distribution signing (`productsign`) and notarization are separate steps. A vendor `.pkg` copied from a DMG keeps the vendor signature.
- **Install Scripts**: `--scripts` archives the directory and records `preinstall` and `postinstall`. Bundle-specific component-plist scripts are not supported.
- **Distribution Packages**: Crate builds component packages only. A nested `--config` writes one `.pkg` per id; it does not wrap them in a product archive. A vendor distribution package already inside a DMG can be copied through as-is.
- **Options**: No `--filter` or `--nopayload`. Bundle rules are flags rather than a `--component-plist`, and apply to every top-level bundle; per-bundle scripts and `BundlePreviousNames` are not supported. Compression is gzip or pbzx; Crate has no other formats such as LZFSE.
- **Metadata**: The default owner is `root:wheel`. `--owner` and JSON `owner`, source objects and `metadata` rules can change owner, mode and xattrs. ACLs are not packaged. Extended attributes and resource forks are stored as AppleDouble sidecars unless `--no-xattrs` is set. Host-only attributes such as quarantine, provenance, MACL and download source are never packaged or restored. Linux builds can read `user.*` attributes only.
- **Installation**: The tests read and extract packages without installing them. Check first installs and upgrades on a disposable Mac or VM.

## Testing Generated Packages

To check a package on macOS without installing it:

```bash
xar -tf yourpackage.pkg
pkgutil --payload-files yourpackage.pkg
installer -pkginfo -pkg yourpackage.pkg
installer -showChoicesXML -pkg yourpackage.pkg
```

Check the actual path list: `pkgutil` can print a CPIO error and exit zero.
The tests use `pkgutil --expand-full` to compare bytes, link targets and
shared inodes with the source. They check modes and ownership in both the
payload and BOM, including privileged bits, without installing anything.
These checks do not verify Gatekeeper approval or signing.

## License

[MIT](LICENSE). Binary releases must also include the Go notices listed in
[NOTICE](NOTICE).

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.
