//go:build go1.23

package pcsv

import (
	"io"
	"iter"
)

// Records returns an iterator over all records read from r.
// Each yielded Record is valid only until the next iteration step.
// If a read or parse error occurs, Records yields a zero Record and the error, then stops.
func Records(r io.Reader, opts ...Option) iter.Seq2[Record, error] {
	return func(yield func(Record, error) bool) {
		rd := NewReader(r, opts...)
		for rd.Scan() {
			if !yield(rd.Record(), nil) {
				return
			}
		}
		if err := rd.Err(); err != nil {
			yield(Record{}, err)
		}
	}
}
