//go:build (!amd64 && !arm64) || purego

package pcsv

func indexStructuralFast(b []byte, delim byte, dst []uint32) (int, int) {
	return indexStructuralScalar(b, delim, dst)
}

func scanQuoteCRFast(b []byte) int {
	return scanQuoteCRScalar(b)
}
