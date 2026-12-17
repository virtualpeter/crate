# Package backends

Crate chooses the outer archive and bill of materials independently:

- `CRATE_XAR_BACKEND=libxar` runs the macOS `xar` command. `xardoz` writes XAR in Go.
- `CRATE_BOM_BACKEND=mkbom` uses macOS `mkbom` and `lsbom`. `gobom` writes the BOM in Go.

Unset selectors prefer available system tools on macOS. Linux uses `xardoz`
and `gobom`. Explicit selections fail if unavailable or unknown. Both paths
use the same Go `PackageInfo` and gzip/CPIO writers. Selecting only `xardoz`
on a Mac does **not** test the Linux BOM writer.

```sh
go build -o crate .
CRATE_XAR_BACKEND=libxar CRATE_BOM_BACKEND=mkbom \
  ./crate build --inputdir ./app --output native.pkg --id com.example.app
CRATE_XAR_BACKEND=xardoz CRATE_BOM_BACKEND=gobom \
  ./crate build --inputdir ./app --output pure.pkg --id com.example.app
```

Use `make test-compat` to compare all four combinations with Apple's
`pkgbuild` on macOS, or `make test-compat-linux` to include packages
generated inside Linux. See the [package format reference](../../reference/PKG_FORMAT.md)
for the exact checks, expected results and troubleshooting steps.

