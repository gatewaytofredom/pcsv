//go:build !go1.19

package pcsv_test

import "encoding/csv"

func stdInputOffset(_ *csv.Reader) (int64, bool) {
	return 0, false
}
