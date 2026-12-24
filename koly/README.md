# koly

A pure Go reader for Apple disk images. It opens a UDIF `.dmg` from the
`koly` trailer, decodes the virtual disk, and reads HFS+, HFSX or APFS
volumes without mounting. It runs on Linux and macOS without cgo or
external Go modules.

```go
img, err := koly.Open("App.dmg")
if err != nil { /* ... */ }
defer img.Close()
vol, err := img.Volume()
entries, err := vol.ReadDir("/")
```

`Volume` is the HFS+ or APFS volume that holds `.app` bundles, or `.pkg`
installers when the image has no app. `ReadDir`,
`Lstat`, `Open`, `Readlink` and `Xattrs` present the live tree, including
hard links, resource forks and `decmpfs` file contents. `Extract` writes a
path to a host directory. `Verify` decodes every mapped run and reads every
volume entry.

Encrypted images, FileVault volumes, sparse bundles and segmented
`.dmgpart` sets are refused.
