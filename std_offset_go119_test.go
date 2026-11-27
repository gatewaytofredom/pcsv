//go:build go1.19

package pcsv_test

import "encoding/csv"

func stdInputOffset(r *csv.Reader) (int64, bool) {
	return r.InputOffset(), true
}
