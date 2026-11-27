//go:build arm64 && !purego

package pcsv

import (
	"bytes"
	"testing"
)

func equalUint32(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestIndexStructuralNEONEquivalence(t *testing.T) {
	delims := []byte{',', ';', '\t', '|', '"', '\n', '\r', 0x00, 0xff}
	dstCaps := []int{0, 1, 2, 15, 16, 17, 31, 32, 33, 64, 256}

	// Build deterministic pseudo-random buffer containing all 256 byte values.
	pattern := make([]byte, 512)
	for i := range pattern {
		pattern[i] = byte((i*37 + 13) & 0xff)
	}

	// Test all lengths 0..140 across alignments 0..31.
	backing := make([]byte, 32+140+32)
	for align := 0; align < 32; align++ {
		for n := 0; n <= 140; n++ {
			buf := backing[align : align+n]
			copy(buf, pattern[:n])
			// Inject structural characters in varying densities.
			for j := 0; j < n; j += 7 {
				buf[j] = ','
			}
			if n > 5 {
				buf[n-1] = '\n'
				buf[n/2] = '"'
				buf[n/3] = '\r'
			}

			for _, delim := range delims {
				dstFast := make([]uint32, 256)
				dstScalar := make([]uint32, 256)

				nFast, cFast := indexStructuralFast(buf, delim, dstFast)
				nScalar, cScalar := indexStructuralScalar(buf, delim, dstScalar)

				if nFast != nScalar || cFast != cScalar {
					t.Fatalf("align=%d len=%d delim=%q: fast=(%d,%d) != scalar=(%d,%d)",
						align, n, delim, nFast, cFast, nScalar, cScalar)
				}
				if !equalUint32(dstFast[:nFast], dstScalar[:nScalar]) {
					t.Fatalf("align=%d len=%d delim=%q: indices fast=%v != scalar=%v",
						align, n, delim, dstFast[:nFast], dstScalar[:nScalar])
				}
			}
		}
	}

	// Stress small dst capacities (with sentinel guard) on an all-delimiter buffer.
	allDelim := bytes.Repeat([]byte{','}, 140)
	for _, capDst := range dstCaps {
		for n := 0; n <= 140; n++ {
			buf := allDelim[:n]
			const sentinel = uint32(0xDEADBEEF)

			rawFast := make([]uint32, capDst+8)
			for i := range rawFast {
				rawFast[i] = sentinel
			}
			dstFast := rawFast[:capDst]
			dstScalar := make([]uint32, capDst)

			nFast, cFast := indexStructuralFast(buf, ',', dstFast)
			nScalar, cScalar := indexStructuralScalar(buf, ',', dstScalar)

			if nFast != nScalar || cFast != cScalar {
				t.Fatalf("all-delim len=%d dstCap=%d: fast=(%d,%d) != scalar=(%d,%d)",
					n, capDst, nFast, cFast, nScalar, cScalar)
			}
			if !equalUint32(dstFast[:nFast], dstScalar[:nScalar]) {
				t.Fatalf("all-delim len=%d dstCap=%d: indices fast=%v != scalar=%v",
					n, capDst, dstFast[:nFast], dstScalar[:nScalar])
			}
			for i := capDst; i < len(rawFast); i++ {
				if rawFast[i] != sentinel {
					t.Fatalf("all-delim len=%d dstCap=%d: wrote past len(dst) at %d", n, capDst, i)
				}
			}

			// Also verify direct indexStructuralNEONAsm contract.
			rawAsm := make([]uint32, capDst+8)
			for i := range rawAsm {
				rawAsm[i] = sentinel
			}
			nAsm, cAsm := indexStructuralNEONAsm(buf, ',', rawAsm[:capDst])
			if cAsm > n || nAsm > capDst || cAsm%16 != 0 {
				t.Fatalf("asm contract violated len=%d dstCap=%d: (%d,%d)", n, capDst, nAsm, cAsm)
			}
			for i := capDst; i < len(rawAsm); i++ {
				if rawAsm[i] != sentinel {
					t.Fatalf("asm wrote past len(dst) len=%d dstCap=%d at %d", n, capDst, i)
				}
			}
			dstAsmScalar := make([]uint32, capDst)
			nAS, cAS := indexStructuralScalar(buf[:cAsm], ',', dstAsmScalar)
			if nAsm != nAS || cAsm != cAS || !equalUint32(rawAsm[:nAsm], dstAsmScalar[:nAS]) {
				t.Fatalf("asm prefix mismatch len=%d dstCap=%d: asm=(%d,%d)%v != scalar=(%d,%d)%v",
					n, capDst, nAsm, cAsm, rawAsm[:nAsm], nAS, cAS, dstAsmScalar[:nAS])
			}
		}
	}

	// Verify all 256 byte values individually at every position 0..63.
	var singleBuf [64]byte
	for bVal := 0; bVal < 256; bVal++ {
		for pos := 0; pos < 64; pos++ {
			for i := range singleBuf {
				singleBuf[i] = 'a'
			}
			singleBuf[pos] = byte(bVal)
			dstFast := make([]uint32, 64)
			dstScalar := make([]uint32, 64)
			nFast, cFast := indexStructuralFast(singleBuf[:], ',', dstFast)
			nScalar, cScalar := indexStructuralScalar(singleBuf[:], ',', dstScalar)
			if nFast != nScalar || cFast != cScalar || !equalUint32(dstFast[:nFast], dstScalar[:nScalar]) {
				t.Fatalf("byte=0x%02x pos=%d: fast=(%d,%d)%v != scalar=(%d,%d)%v",
					bVal, pos, nFast, cFast, dstFast[:nFast], nScalar, cScalar, dstScalar[:nScalar])
			}
		}
	}
}

func TestScanQuoteCREquivalence(t *testing.T) {
	// Test all 256 byte values at every offset 0..63 for all lengths 0..140 and alignments 0..31.
	backing := make([]byte, 32+140+32)
	for align := 0; align < 32; align++ {
		for n := 0; n <= 140; n++ {
			buf := backing[align : align+n]
			for i := range buf {
				buf[i] = 'x'
			}
			// No match case (including '\n', ',', 0x00, 0xFF).
			if n > 0 {
				buf[0] = '\n'
			}
			if n > 1 {
				buf[n-1] = ','
			}
			got := scanQuoteCRFast(buf)
			want := scanQuoteCRScalar(buf)
			if got != want {
				t.Fatalf("no-match align=%d len=%d: fast=%d != scalar=%d", align, n, got, want)
			}

			// Single match at every index 0..n-1 for both '"' and '\r'.
			for _, target := range []byte{'"', '\r'} {
				for pos := 0; pos < n; pos++ {
					saved := buf[pos]
					buf[pos] = target
					got := scanQuoteCRFast(buf)
					want := scanQuoteCRScalar(buf)
					if got != want {
						t.Fatalf("target=%q align=%d len=%d pos=%d: fast=%d != scalar=%d",
							target, align, n, pos, got, want)
					}
					if n >= 16 {
						aligned := n &^ 15
						asmIdx := scanQuoteCRNEONAsm(buf)
						if pos < aligned {
							if asmIdx != pos {
								t.Fatalf("asm target=%q align=%d len=%d pos=%d: asm=%d",
									target, align, n, pos, asmIdx)
							}
						} else if asmIdx != aligned {
							t.Fatalf("asm tail target=%q align=%d len=%d pos=%d: asm=%d != %d",
								target, align, n, pos, asmIdx, aligned)
						}
					}
					buf[pos] = saved
				}
			}
		}
	}

	// Verify all 256 byte values individually across all positions 0..63.
	var singleBuf [64]byte
	for bVal := 0; bVal < 256; bVal++ {
		for pos := 0; pos < 64; pos++ {
			for i := range singleBuf {
				singleBuf[i] = 'a'
			}
			singleBuf[pos] = byte(bVal)
			got := scanQuoteCRFast(singleBuf[:])
			want := scanQuoteCRScalar(singleBuf[:])
			if got != want {
				t.Fatalf("byte=0x%02x pos=%d: fast=%d != scalar=%d", bVal, pos, got, want)
			}
		}
	}
}

func BenchmarkIndexStructuralNEON(b *testing.B) {
	line := []byte("12345,alpha,beta,\"quoted,val\",100.50,true\n")
	buf := bytes.Repeat(line, 1024)
	dst := make([]uint32, len(buf))
	b.SetBytes(int64(len(buf)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		indexStructuralFast(buf, ',', dst)
	}
}

func BenchmarkScanQuoteCRNEON(b *testing.B) {
	buf := bytes.Repeat([]byte("abcdefghijklmnopqrstuvwxyz0123456789,\n"), 1024)
	buf[len(buf)-1] = '"'
	b.SetBytes(int64(len(buf)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scanQuoteCRFast(buf)
	}
}
