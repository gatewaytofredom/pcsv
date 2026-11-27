package pcsv

import (
	"encoding/binary"
	"math/bits"
)

// indexStructuralScalar scans b using 8-byte SWAR for any byte in
// {delim, '"', '\n', '\r'}, writing up to len(dst) matching byte offsets
// into dst[0:n] in strictly increasing order.
// It returns (n, consumed) where dst[:n] contains all matches in b[:consumed]
// and either consumed == len(b) or n == len(dst).
func indexStructuralScalar(b []byte, delim byte, dst []uint32) (n int, consumed int) {
	if len(b) == 0 || len(dst) == 0 {
		return 0, 0
	}

	const (
		mask7F = 0x7f7f7f7f7f7f7f7f
		mask80 = 0x8080808080808080
		lo     = 0x0101010101010101
	)

	pDelim := lo * uint64(delim)
	pQuote := lo * uint64('"')
	pLF := lo * uint64('\n')
	pCR := lo * uint64('\r')

	i := 0
	for ; i+8 <= len(b); i += 8 {
		w := binary.LittleEndian.Uint64(b[i:])
		x1 := w ^ pDelim
		x2 := w ^ pQuote
		x3 := w ^ pLF
		x4 := w ^ pCR

		// Borrow-free byte-zero test: bit 7 is 0 iff the byte is 0.
		a := ((x1 & mask7F) + mask7F) | x1
		c := ((x2 & mask7F) + mask7F) | x2
		d := ((x3 & mask7F) + mask7F) | x3
		e := ((x4 & mask7F) + mask7F) | x4

		m := mask80 &^ (a & c & d & e)
		for m != 0 {
			off := bits.TrailingZeros64(m) >> 3
			if n == len(dst) {
				return n, i + off
			}
			dst[n] = uint32(i + off)
			n++
			m &= m - 1
		}
		if n == len(dst) {
			return n, i + 8
		}
	}

	for ; i < len(b); i++ {
		c := b[i]
		if c == delim || c == '"' || c == '\n' || c == '\r' {
			if n == len(dst) {
				return n, i
			}
			dst[n] = uint32(i)
			n++
		}
	}
	return n, len(b)
}

// scanQuoteCRScalar uses 8-byte SWAR to return the index of the first byte
// in b equal to '"' or '\r', or len(b) if neither is present.
func scanQuoteCRScalar(b []byte) int {
	const (
		mask7F = 0x7f7f7f7f7f7f7f7f
		mask80 = 0x8080808080808080
		lo     = 0x0101010101010101
	)

	pQuote := lo * uint64('"')
	pCR := lo * uint64('\r')

	i := 0
	for ; i+8 <= len(b); i += 8 {
		w := binary.LittleEndian.Uint64(b[i:])
		x1 := w ^ pQuote
		x2 := w ^ pCR

		a := ((x1 & mask7F) + mask7F) | x1
		c := ((x2 & mask7F) + mask7F) | x2

		m := mask80 &^ (a & c)
		if m != 0 {
			return i + (bits.TrailingZeros64(m) >> 3)
		}
	}

	for ; i < len(b); i++ {
		if b[i] == '"' || b[i] == '\r' {
			return i
		}
	}
	return len(b)
}
