# koly

A pure Go reader for Apple disk images. It opens a UDIF `.dmg` from the
`koly` trailer, decodes the virtual disk, and reads HFS+, HFSX or APFS
volumes without mounting. It runs on Linux and macOS without cgo or
external Go modules.

UDIF runs may be stored raw or compressed with zlib, ADC, LZFSE or LZMA/xz.

```go
img, err := koly.Open("App.dmg")
if err != nil { /* ... */ }
defer img.Close()
vol, err := img.Volume()
entries, err := vol.ReadDir("/")
apps, err := vol.Apps()
pkgs, err := vol.Pkgs()
```

`Volume` is the HFS+ or APFS volume that holds `.app` bundles, or `.pkg`
installers when the image has no app. `Apps` lists `.app` bundles.
`Pkgs` lists flat `.pkg` files and does not descend into app bundles.
`ReadDir`, `Lstat`, `Open`, `Readlink` and `Xattrs` present the live tree,
including hard links, resource forks and `decmpfs` file contents.
`Extract` writes a path to a host directory. With an empty name it writes
the sole `.app`, or the sole `.pkg` when the volume has no app.
`Verify` decodes every mapped run and reads every volume entry.

Encrypted images, FileVault volumes, sparse bundles and segmented
`.dmgpart` sets are refused.
