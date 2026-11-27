/*
Package pcsv implements a zero-dependency, pure-Go, RFC 4180 and encoding/csv
compliant streaming CSV parser with zero-allocation hot paths.

# Architecture

Instead of allocating a fresh string slice and copying every field per row,
pcsv maintains reusable internal buffers and returns a lightweight borrowed
Record view during streaming:

  - On amd64 and arm64 (unless built with -tags purego), structural byte
    scanning ({Comma, '"', '\n', '\r'}) and quoted-field scanning ({'"', '\r'})
    are accelerated with Plan 9 SIMD assembly: AVX2 (32B/iter, gated at init by
    CPUID + XGETBV) or SSE2 (16B/iter) on amd64, and NEON (32B/iter) on arm64,
    falling back to an 8-byte SWAR scanner on short tails, non-ASCII Comma
    values, and other architectures.
  - Scan() and ForEach() achieve 0 B/op and 0 allocs/op after warmup on both
    NewBytesReader and NewReader.
  - Read() and ReadAll() provide drop-in compatibility with stdlib
    encoding/csv.Reader, including ParseError line/column reporting,
    FieldPos, InputOffset, LazyQuotes, TrimLeadingSpace, Comment, and
    FieldsPerRecord semantics.
  - Supports Go 1.18+ (Records iterator requires Go 1.23+; all Reader and
    Record APIs work on Go 1.18+).

# Lifetimes & Concurrency

  - A Reader is not safe for concurrent use; use one Reader per stream and
    call Reset or ResetBytes to reuse internal buffers across inputs.
  - Byte slices returned by Record.Field and Record.Fields borrow internal
    reader or caller-provided byte buffers and remain valid only until the next
    call to Scan, Read, Reset, or ResetBytes. Copy them if you need to retain
    values across rows.
*/
package pcsv
