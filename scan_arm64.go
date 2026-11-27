//go:build arm64 && !purego

package pcsv

// indexStructuralNEONAsm scans 32B/16B chunks of b using NEON and writes the
// byte offsets of matches in {delim, '"', '\n', '\r'} into dst.
// It stops before a chunk could exceed len(b) or len(dst), returning the number
// of indices written (n) and the number of bytes scanned (consumed).
//
//go:noescape
func indexStructuralNEONAsm(b []byte, delim byte, dst []uint32) (n int, consumed int)

// scanQuoteCRNEONAsm scans 32B/16B chunks of b using NEON for '"' or '\r'.
// It returns either the byte index of the first match within the scanned
// 16B-aligned prefix, or len(b)&^15 if no match occurred in that prefix.
//
//go:noescape
func scanQuoteCRNEONAsm(b []byte) int

func indexStructuralFast(b []byte, delim byte, dst []uint32) (n int, consumed int) {
	if len(b) == 0 || len(dst) == 0 {
		return 0, 0
	}
	if len(b) >= 16 && len(dst) >= 16 {
		n, consumed = indexStructuralNEONAsm(b, delim, dst)
		if consumed == len(b) || n == len(dst) {
			return n, consumed
		}
		tn, tc := indexStructuralScalar(b[consumed:], delim, dst[n:])
		if tn > 0 {
			base := uint32(consumed)
			tail := dst[n : n+tn]
			for i := range tail {
				tail[i] += base
			}
			n += tn
		}
		consumed += tc
		return n, consumed
	}
	return indexStructuralScalar(b, delim, dst)
}

func scanQuoteCRFast(b []byte) int {
	if len(b) >= 16 {
		idx := scanQuoteCRNEONAsm(b)
		aligned := len(b) &^ 15
		if idx < aligned {
			return idx
		}
		if idx == len(b) {
			return idx
		}
		return idx + scanQuoteCRScalar(b[idx:])
	}
	return scanQuoteCRScalar(b)
}
