# Package backends

Crate chooses the outer archive and bill of materials independently:

- `CRATE_XAR_BACKEND=libxar` runs the macOS `xar` command. `xardoz` writes XAR in Go.
- `CRATE_BOM_BACKEND=mkbom` uses macOS `mkbom`, then sets owner IDs to zero
  in the binary BOM without losing hard links. `gobom` writes the BOM in Go.

Unset selectors use `xardoz` and `gobom` on every platform, so macOS and
Linux builds run the same code. Apple's tools are used only when selected by
name, and an explicit selection fails rather than falling back if the tool is
unavailable, or on Linux. Unknown values are errors. Both paths use the same
Go `PackageInfo` and gzip/CPIO writers. The selectors are independent:
`CRATE_XAR_BACKEND=libxar` alone still writes the BOM with `gobom`.

The backends differ in cost for large packages:

- `xardoz` streams `Payload` directly into the package; `libxar` needs it
  written to a temporary file first, then copies it into the archive.
- `gobom` reuses the checksums computed while writing `Payload`; `mkbom`
  needs a real directory, so Crate first copies the whole tree to `$TMPDIR`.

The default, `xardoz` with `gobom`, therefore reads each file once and
writes the payload once. Apple's tools give the same result but cost
an extra copy of the tree and of `Payload`.

When the payload contains AppleDouble sidecars, Crate writes the BOM with
`gobom` even if `CRATE_BOM_BACKEND=mkbom`. `mkbom` on the source tree does
not emit those sidecar records.

The Go XAR writer is always compiled in. On macOS the default build and
`-tags=libxar` also allow `CRATE_XAR_BACKEND=libxar` at runtime.
`-tags=xardoz` removes the native XAR command, but does not affect BOM
selection.
No XAR backend requires cgo.

```sh
go build -o crate .
./crate build --inputdir ./app --output pure.pkg --id com.example.app
CRATE_XAR_BACKEND=libxar CRATE_BOM_BACKEND=mkbom \
  ./crate build --inputdir ./app --output native.pkg --id com.example.app
```

Use `make test-compat` to compare all four combinations with Apple's
`pkgbuild` on macOS, or `make test-compat-linux` to include packages
generated inside Linux. See the [package format reference](../../docs/PKG_FORMAT.md)
for the exact checks, expected results and troubleshooting steps.

