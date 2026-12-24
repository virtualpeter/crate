# aea

A pure-Go reader for Apple Encrypted Archive (`.aea`) files that use
profile 0 (`hkdf_sha256_hmac__none__ecdsa_p256`). Those archives are
signed, not encrypted. The reader checks the prologue signature, the
HMAC chain and each segment checksum, then exposes the inner Apple
Archive (`AA01`) as a filesystem.

Xcode 27.3 ships this way: 16 MiB LZMA/xz segments whose payload is an
Apple Archive rooted at `Xcode.app`.

```go
a, err := aea.Open("Xcode_27.3.aea")
if err != nil { /* ... */ }
defer a.Close()
entries, err := a.ReadDir("/")
```

The module depends only on the standard library and the sibling
[pbzx](../pbzx) decoder for xz/LZMA2 segments. It has no cgo.

`Open` verifies the archive and indexes every Apple Archive entry
without writing the payload. Later `ReadFile` calls decode only the
16 MiB segments that cover that file, with a small LRU cache.
`OpenSpill` writes the decoded payload to a temp file during that same
pass so later reads can seek. `Spill` does the same after an index-only
`Open`. `Close` removes the temp file.

Only profile 0 is supported. Encrypted profiles are refused.
