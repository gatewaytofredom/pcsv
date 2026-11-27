# pcsv — Agent & Engineering Guidelines

## Project Goal
Zero-dependency, pure-Go (zero CGO), Go 1.18+ **RFC 4180 & `encoding/csv`-compliant zero-allocation SIMD CSV parser**.
Targets 15–30x faster throughput than stdlib `encoding/csv` at **0 B/op, 0 allocs/op** on the streaming `Scan()` / `ForEach()` hot paths.

## Hard Constraints
- **Zero external dependencies** (`go.mod` must stay stdlib-only).
- **Zero CGO** (`CGO_ENABLED=0` always works).
- **Go 1.18+ compatibility** in all core files; Go 1.23 `iter.Seq2` must be gated behind `//go:build go1.23`.
- **`-tags purego` support:**
  - `amd64` asm: `//go:build amd64 && !purego`
  - `arm64` asm: `//go:build arm64 && !purego`
  - generic fallback: `//go:build (!amd64 && !arm64) || purego`
- **No goroutines** spawned by the library.
- **Exact RFC 4180 + `encoding/csv` compliance** (verified differentially against stdlib `encoding/csv`).

## SIMD Scanner ABI Contract (Shared by Scalar, amd64, arm64)
All SIMD backends implement these two package-private functions:

1. `indexStructuralFast(b []byte, delim byte, dst []uint32) (n int, consumed int)`
   - Scans `b` from offset 0 for any byte in `{delim, '"', '\n', '\r'}`.
   - Appends matching byte offsets (relative to `b[0]`, as `uint32`) into `dst[:cap]` — specifically writes up to `len(dst)` indices into `dst[0:n]`.
   - Returns `(n, consumed)` where `dst[:n]` contains ALL matching indices in `b[:consumed]` in strictly increasing order, and either `consumed == len(b)` or `n == len(dst)` (or `n + 32 > len(dst)` when stopping before a full 32B vector would overflow `dst`).
   - Caller guarantees `len(dst) >= 32` when invoking the SIMD path (if `len(dst) < 32`, fall back to scalar).
   - Must handle `len(b) == 0` cleanly (`return 0, 0`).

2. `scanQuoteCRFast(b []byte) int`
   - Returns the index of the first byte in `b` equal to `'"'` or `'\r'`, or `len(b)` if neither is present.

## Go Toolchain Note
Go 1.23.6 is installed at `/home/gateway/.local/go/bin/go`. Always prepend:
```bash
export PATH="$HOME/.local/go/bin:$PATH"
```

## Git & Commit Standard
- Short, plain, imperative commit subjects (<=72 chars), e.g.:
  - `feat: implement RFC 4180 zero-alloc CSV core and SWAR scanner`
  - `perf(amd64): add AVX2 and SSE2 structural CSV scanners`
  - `perf(arm64): add NEON structural CSV scanners`
- Never commit temporary files or binaries.
- Verify `go vet ./...`, `go vet -tags purego ./...`, `go test -race ./...`, and `go test -tags purego ./...` before committing.
