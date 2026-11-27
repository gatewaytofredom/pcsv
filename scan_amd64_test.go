//go:build amd64 && !purego

package pcsv

import (
	"bytes"
	"fmt"
	"testing"
)

type indexStructuralFn func(b []byte, delim byte, dst []uint32) (n int, consumed int)
type scanQuoteCRFn func(b []byte) int

func TestCPUHasAVX2(t *testing.T) {
	t.Logf("cpuHasAVX2() = %v", hasAVX2)
}

func verifyIndexStructural(t *testing.T, label string, fn indexStructuralFn, b []byte, delim byte, dstCap int, exactFull bool) {
	t.Helper()
	const guard = uint32(0xDEADBEEF)
	backing := make([]uint32, dstCap+16)
	for i := range backing {
		backing[i] = guard
	}
	dst := backing[8 : 8+dstCap : 8+dstCap]

	n, consumed := fn(b, delim, dst)

	if n < 0 || n > dstCap {
		t.Fatalf("%s(len=%d, delim=%q, dstCap=%d): n=%d out of [0, %d]", label, len(b), delim, dstCap, n, dstCap)
	}
	if consumed < 0 || consumed > len(b) {
		t.Fatalf("%s(len=%d, delim=%q, dstCap=%d): consumed=%d out of [0, %d]", label, len(b), delim, dstCap, consumed, len(b))
	}
	for i := 0; i < 8; i++ {
		if backing[i] != guard {
			t.Fatalf("%s(len=%d, dstCap=%d): wrote before dst start at %d: %#x", label, len(b), dstCap, i, backing[i])
		}
		if backing[8+dstCap+i] != guard {
			t.Fatalf("%s(len=%d, dstCap=%d): wrote past dst end at %d: %#x", label, len(b), dstCap, i, backing[8+dstCap+i])
		}
	}
	if exactFull && len(b) > 0 && dstCap > 0 && consumed < len(b) && n != dstCap {
		t.Fatalf("%s(len=%d, delim=%q, dstCap=%d): stopped early with consumed=%d < %d and n=%d < dstCap", label, len(b), delim, dstCap, consumed, len(b), n)
	}
	for i := 1; i < n; i++ {
		if dst[i] <= dst[i-1] {
			t.Fatalf("%s(len=%d, delim=%q, dstCap=%d): non-increasing dst[%d]=%d <= dst[%d]=%d", label, len(b), delim, dstCap, i, dst[i], i-1, dst[i-1])
		}
	}

	refDst := make([]uint32, len(b)+1)
	refN, refConsumed := indexStructuralScalar(b[:consumed], delim, refDst)
	if refConsumed != consumed || refN != n {
		t.Fatalf("%s(len=%d, delim=%q, dstCap=%d): got (n=%d, consumed=%d), scalar on b[:consumed] gave (n=%d, consumed=%d)",
			label, len(b), delim, dstCap, n, consumed, refN, refConsumed)
	}
	for i := 0; i < n; i++ {
		if dst[i] != refDst[i] {
			t.Fatalf("%s(len=%d, delim=%q, dstCap=%d): dst[%d]=%d != ref[%d]=%d",
				label, len(b), delim, dstCap, i, dst[i], i, refDst[i])
		}
	}
}

func indexStructuralImplementations() []struct {
	name string
	fn   indexStructuralFn
} {
	impls := []struct {
		name string
		fn   indexStructuralFn
	}{
		{"fast", indexStructuralFast},
		{"sse2", indexStructuralSSE2},
	}
	if hasAVX2 {
		impls = append(impls, struct {
			name string
			fn   indexStructuralFn
		}{"avx2", indexStructuralAVX2})
	}
	return impls
}

func TestIndexStructuralLengthsAndAlignments(t *testing.T) {
	delims := []byte{',', '\t', ';', '|', ' '}
	impls := indexStructuralImplementations()

	for _, delim := range delims {
		// Build a rich buffer of 140 + 32 bytes with mixed delimiters, quotes, CR, LF, and normal bytes.
		raw := make([]byte, 140+32)
		for i := range raw {
			switch i % 11 {
			case 0:
				raw[i] = delim
			case 3:
				raw[i] = '"'
			case 6:
				raw[i] = '\n'
			case 9:
				raw[i] = '\r'
			default:
				raw[i] = byte('a' + (i % 26))
			}
		}

		for align := 0; align < 32; align++ {
			for length := 0; length <= 140; length++ {
				b := raw[align : align+length]
				for _, impl := range impls {
					verifyIndexStructural(t, impl.name, impl.fn, b, delim, 512, true)
				}
			}
		}
	}
}

func TestIndexStructuralSmallDstAndAllDelimiterStress(t *testing.T) {
	dstCaps := []int{0, 1, 15, 16, 31, 32, 33, 64, 512}
	delims := []byte{',', '\t', ';', '|', ' '}
	impls := indexStructuralImplementations()

	for _, delim := range delims {
		patterns := []struct {
			name string
			fill func(i int) byte
		}{
			{"all_delim", func(int) byte { return delim }},
			{"all_quote", func(int) byte { return '"' }},
			{"all_struct", func(i int) byte { return []byte{delim, '"', '\n', '\r'}[i&3] }},
			{"sparse", func(i int) byte {
				if i%19 == 0 {
					return delim
				}
				return 'x'
			}},
		}

		for _, pat := range patterns {
			buf := make([]byte, 200)
			for i := range buf {
				buf[i] = pat.fill(i)
			}
			lengths := []int{0, 1, 15, 16, 17, 31, 32, 33, 63, 64, 65, 95, 96, 97, 140, 200}
			for _, length := range lengths {
				b := buf[:length]
				for _, dstCap := range dstCaps {
					for _, impl := range impls {
						verifyIndexStructural(t, fmt.Sprintf("%s/%s", impl.name, pat.name), impl.fn, b, delim, dstCap, true)
					}
				}
			}
		}
	}

	// Verify direct asm functions respect dst capacity boundaries without overruns.
	allComma := bytes.Repeat([]byte{','}, 140)
	for _, length := range []int{0, 1, 15, 16, 17, 31, 32, 33, 64, 65, 140} {
		b := allComma[:length]
		for _, dstCap := range dstCaps {
			verifyIndexStructural(t, "sse2_asm", indexStructuralSSE2Asm, b, ',', dstCap, false)
			if hasAVX2 {
				verifyIndexStructural(t, "avx2_asm", indexStructuralAVX2Asm, b, ',', dstCap, false)
			}
		}
	}
}

func TestIndexStructuralAllBytesAllPositions(t *testing.T) {
	impls := indexStructuralImplementations()
	buf := make([]byte, 66)
	for byteVal := 0; byteVal < 256; byteVal++ {
		for pos := 0; pos < len(buf); pos++ {
			for i := range buf {
				buf[i] = 'a'
			}
			buf[pos] = byte(byteVal)
			for _, impl := range impls {
				verifyIndexStructural(t, fmt.Sprintf("%s/byte=%02x/pos=%d", impl.name, byteVal, pos), impl.fn, buf, ',', 128, true)
			}
		}
	}
}

func TestScanQuoteCREquivalence(t *testing.T) {
	impls := []struct {
		name string
		fn   scanQuoteCRFn
	}{
		{"fast", scanQuoteCRFast},
		{"sse2", scanQuoteCRSSE2},
	}
	if hasAVX2 {
		impls = append(impls, struct {
			name string
			fn   scanQuoteCRFn
		}{"avx2", scanQuoteCRAVX2})
	}

	// Lengths 0..140 across alignments 0..31.
	base := make([]byte, 140+32)
	for align := 0; align < 32; align++ {
		for length := 0; length <= 140; length++ {
			b := base[align : align+length]
			for i := range b {
				b[i] = byte('a' + (i % 26))
			}
			// Also sprinkle delimiters and '\n' which must NOT match scanQuoteCR.
			if length > 3 {
				b[0] = ','
				b[length/2] = '\n'
			}
			for _, impl := range impls {
				if got, want := impl.fn(b), scanQuoteCRScalar(b); got != want {
					t.Fatalf("%s no-match (align=%d, len=%d): got %d, want %d", impl.name, align, length, got, want)
				}
			}

			// Single match at each position for '"' and '\r'.
			for _, target := range []byte{'"', '\r'} {
				for pos := 0; pos < length; pos++ {
					prev := b[pos]
					b[pos] = target
					for _, impl := range impls {
						if got, want := impl.fn(b), scanQuoteCRScalar(b); got != want {
							t.Fatalf("%s target=%q (align=%d, len=%d, pos=%d): got %d, want %d",
								impl.name, target, align, length, pos, got, want)
						}
					}
					b[pos] = prev
				}
			}
		}
	}

	// Every byte 0x00..0xFF at every position 0..65.
	buf := make([]byte, 66)
	for byteVal := 0; byteVal < 256; byteVal++ {
		for pos := 0; pos < len(buf); pos++ {
			for i := range buf {
				buf[i] = 'a'
			}
			buf[pos] = byte(byteVal)
			for _, impl := range impls {
				if got, want := impl.fn(buf), scanQuoteCRScalar(buf); got != want {
					t.Fatalf("%s byte=%02x pos=%d: got %d, want %d", impl.name, byteVal, pos, got, want)
				}
			}
		}
	}
}

func makeBenchCSV(size int) []byte {
	row := []byte(`12345,"Alice Smith",alice@example.com,99.95,active,2026-11-27` + "\n")
	b := make([]byte, 0, size+len(row))
	for len(b) < size {
		b = append(b, row...)
	}
	return b[:size]
}

func BenchmarkIndexStructural(b *testing.B) {
	sizes := []struct {
		name string
		size int
	}{
		{"1KB", 1024},
		{"16KB", 16 * 1024},
	}

	for _, sz := range sizes {
		data := makeBenchCSV(sz.size)
		dst := make([]uint32, sz.size+64)

		b.Run(sz.name+"/Scalar", func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			for i := 0; i < b.N; i++ {
				_, _ = indexStructuralScalar(data, ',', dst)
			}
		})
		b.Run(sz.name+"/SSE2", func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			for i := 0; i < b.N; i++ {
				_, _ = indexStructuralSSE2(data, ',', dst)
			}
		})
		if hasAVX2 {
			b.Run(sz.name+"/AVX2", func(b *testing.B) {
				b.SetBytes(int64(len(data)))
				for i := 0; i < b.N; i++ {
					_, _ = indexStructuralAVX2(data, ',', dst)
				}
			})
		}
		b.Run(sz.name+"/Fast", func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			for i := 0; i < b.N; i++ {
				_, _ = indexStructuralFast(data, ',', dst)
			}
		})
	}
}

func BenchmarkScanQuoteCR(b *testing.B) {
	sizes := []struct {
		name string
		size int
	}{
		{"1KB", 1024},
		{"16KB", 16 * 1024},
	}

	for _, sz := range sizes {
		noMatch := bytes.Repeat([]byte("abcdefghij,123456\n"), sz.size/18+1)[:sz.size]

		b.Run(sz.name+"/NoMatch/Scalar", func(b *testing.B) {
			b.SetBytes(int64(len(noMatch)))
			for i := 0; i < b.N; i++ {
				_ = scanQuoteCRScalar(noMatch)
			}
		})
		b.Run(sz.name+"/NoMatch/SSE2", func(b *testing.B) {
			b.SetBytes(int64(len(noMatch)))
			for i := 0; i < b.N; i++ {
				_ = scanQuoteCRSSE2(noMatch)
			}
		})
		if hasAVX2 {
			b.Run(sz.name+"/NoMatch/AVX2", func(b *testing.B) {
				b.SetBytes(int64(len(noMatch)))
				for i := 0; i < b.N; i++ {
					_ = scanQuoteCRAVX2(noMatch)
				}
			})
		}
		b.Run(sz.name+"/NoMatch/Fast", func(b *testing.B) {
			b.SetBytes(int64(len(noMatch)))
			for i := 0; i < b.N; i++ {
				_ = scanQuoteCRFast(noMatch)
			}
		})
	}
}
