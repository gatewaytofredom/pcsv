//go:build amd64 && !purego

package pcsv

var hasAVX2 = cpuHasAVX2()

//go:noescape
func cpuHasAVX2() bool

//go:noescape
func indexStructuralAVX2Asm(b []byte, delim byte, dst []uint32) (n int, consumed int)

//go:noescape
func indexStructuralSSE2Asm(b []byte, delim byte, dst []uint32) (n int, consumed int)

//go:noescape
func scanQuoteCRAVX2Asm(b []byte) int

//go:noescape
func scanQuoteCRSSE2Asm(b []byte) int

// indexStructuralFast scans b from offset 0 for any byte in {delim, '"', '\n', '\r'},
// appending matching byte offsets into dst[:len(dst)].
// Returns (n, consumed) where dst[:n] contains all matching indices in b[:consumed]
// in strictly increasing order.
func indexStructuralFast(b []byte, delim byte, dst []uint32) (n int, consumed int) {
	if len(b) == 0 || len(dst) == 0 {
		return 0, 0
	}
	if hasAVX2 && len(b) >= 32 && len(dst) >= 32 {
		return indexStructuralAVX2(b, delim, dst)
	}
	if len(b) >= 16 && len(dst) >= 16 {
		return indexStructuralSSE2(b, delim, dst)
	}
	return indexStructuralScalar(b, delim, dst)
}

// indexStructuralAVX2 scans b using AVX2 (32 bytes/iter) with SSE2 and scalar tail.
// Caller must only invoke when hasAVX2 is true.
func indexStructuralAVX2(b []byte, delim byte, dst []uint32) (n int, consumed int) {
	if len(b) == 0 || len(dst) == 0 {
		return 0, 0
	}
	if len(b) >= 32 && len(dst) >= 32 {
		n, consumed = indexStructuralAVX2Asm(b, delim, dst)
		if consumed == len(b) || n == len(dst) {
			return n, consumed
		}
	}
	if len(b)-consumed >= 16 && len(dst)-n >= 16 {
		n2, c2 := indexStructuralSSE2Asm(b[consumed:], delim, dst[n:])
		if n2 > 0 {
			addOffset(dst[n:n+n2], uint32(consumed))
			n += n2
		}
		consumed += c2
		if consumed == len(b) || n == len(dst) {
			return n, consumed
		}
	}
	n2, c2 := indexStructuralScalar(b[consumed:], delim, dst[n:])
	if n2 > 0 {
		addOffset(dst[n:n+n2], uint32(consumed))
		n += n2
	}
	consumed += c2
	return n, consumed
}

// indexStructuralSSE2 scans b using SSE2 (16 bytes/iter) with scalar tail.
func indexStructuralSSE2(b []byte, delim byte, dst []uint32) (n int, consumed int) {
	if len(b) == 0 || len(dst) == 0 {
		return 0, 0
	}
	if len(b) >= 16 && len(dst) >= 16 {
		n, consumed = indexStructuralSSE2Asm(b, delim, dst)
		if consumed == len(b) || n == len(dst) {
			return n, consumed
		}
	}
	n2, c2 := indexStructuralScalar(b[consumed:], delim, dst[n:])
	if n2 > 0 {
		addOffset(dst[n:n+n2], uint32(consumed))
		n += n2
	}
	consumed += c2
	return n, consumed
}

func addOffset(s []uint32, off uint32) {
	if off == 0 {
		return
	}
	for i := range s {
		s[i] += off
	}
}

// scanQuoteCRFast returns the index of the first '"' or '\r' in b,
// or len(b) if neither is present.
func scanQuoteCRFast(b []byte) int {
	if hasAVX2 && len(b) >= 32 {
		return scanQuoteCRAVX2(b)
	}
	if len(b) >= 16 {
		return scanQuoteCRSSE2(b)
	}
	return scanQuoteCRScalar(b)
}

// scanQuoteCRAVX2 scans b for '"' or '\r' using AVX2 (32 bytes/iter) with SSE2/scalar tail.
// Caller must only invoke when hasAVX2 is true.
func scanQuoteCRAVX2(b []byte) int {
	n := len(b)
	if n >= 32 {
		i := scanQuoteCRAVX2Asm(b)
		if i < n&^31 {
			return i
		}
		if i == n {
			return n
		}
		if n-i >= 16 {
			j := scanQuoteCRSSE2Asm(b[i:])
			if j < (n-i)&^15 {
				return i + j
			}
			i += j
			if i == n {
				return n
			}
		}
		return i + scanQuoteCRScalar(b[i:])
	}
	return scanQuoteCRScalar(b)
}

// scanQuoteCRSSE2 scans b for '"' or '\r' using SSE2 (16 bytes/iter) with scalar tail.
func scanQuoteCRSSE2(b []byte) int {
	n := len(b)
	if n >= 16 {
		i := scanQuoteCRSSE2Asm(b)
		if i < n&^15 {
			return i
		}
		if i == n {
			return n
		}
		return i + scanQuoteCRScalar(b[i:])
	}
	return scanQuoteCRScalar(b)
}
