package pcsv_test

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"testing"

	"github.com/gatewaytofredom/pcsv"
)

func buildUnquotedCSV100KB() []byte {
	var buf bytes.Buffer
	buf.Grow(102 * 1024)
	statuses := []string{"active", "pending", "settled", "archived"}
	for i := 0; buf.Len() < 100*1024; i++ {
		fmt.Fprintf(&buf, "%d,acct_%06d,2026-11-27T%02d:%02d:%02dZ,%.2f,%s,%d\n",
			100000+i,
			i%9973,
			i%24,
			(i*7)%60,
			(i*13)%60,
			float64((i%10000)+100)/100.0,
			statuses[i&3],
			(i*17)%1000,
		)
	}
	return buf.Bytes()
}

func buildMixedQuotedCSV100KB() []byte {
	var buf bytes.Buffer
	buf.Grow(102 * 1024)
	cities := []string{"Austin, TX", "San Jose, CA", "New York, NY", "Seattle, WA"}
	notes := []string{
		`"Priority ""Alpha"" delivery, signature required"`,
		`"Leave at front desk, suite 400"`,
		`"Fragile: handle with care, ""do not stack"""`,
		`"Standard ground shipment"`,
	}
	for i := 0; buf.Len() < 100*1024; i++ {
		fmt.Fprintf(&buf, "%d,\"Customer %d, Inc.\",\"%s\",%.2f,%s\n",
			200000+i,
			i,
			cities[i&3],
			float64((i%50000)+500)/100.0,
			notes[i&3],
		)
	}
	return buf.Bytes()
}

var (
	benchUnquoted100KB = buildUnquotedCSV100KB()
	benchMixed100KB    = buildMixedQuotedCSV100KB()
	benchSink          int
)

func benchmarkCSVSuite(b *testing.B, data []byte) {
	b.Run("StdlibRead", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		src := bytes.NewReader(data)
		for i := 0; i < b.N; i++ {
			src.Reset(data)
			r := csv.NewReader(src)
			for {
				rec, err := r.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					b.Fatal(err)
				}
				benchSink += len(rec)
			}
		}
	})

	b.Run("StdlibReadReuse", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		src := bytes.NewReader(data)
		for i := 0; i < b.N; i++ {
			src.Reset(data)
			r := csv.NewReader(src)
			r.ReuseRecord = true
			for {
				rec, err := r.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					b.Fatal(err)
				}
				benchSink += len(rec)
			}
		}
	})

	b.Run("PcsvBytesScan", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		r := pcsv.NewBytesReader(data)
		for i := 0; i < b.N; i++ {
			r.ResetBytes(data)
			for r.Scan() {
				rec := r.Record()
				benchSink += len(rec.Field(0))
			}
			if err := r.Err(); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("PcsvReaderScan", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		src := bytes.NewReader(data)
		r := pcsv.NewReader(src)
		for i := 0; i < b.N; i++ {
			src.Reset(data)
			r.Reset(src)
			for r.Scan() {
				rec := r.Record()
				benchSink += len(rec.Field(0))
			}
			if err := r.Err(); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("PcsvBytesForEach", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		r := pcsv.NewBytesReader(data)
		for i := 0; i < b.N; i++ {
			r.ResetBytes(data)
			if err := r.ForEach(func(rec pcsv.Record) error {
				benchSink += len(rec.Field(0))
				return nil
			}); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("PcsvReadReuse", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		src := bytes.NewReader(data)
		r := pcsv.NewReader(src, pcsv.WithReuseRecord(true))
		for i := 0; i < b.N; i++ {
			src.Reset(data)
			r.Reset(src)
			for {
				rec, err := r.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					b.Fatal(err)
				}
				benchSink += len(rec)
			}
		}
	})
}

func BenchmarkCSVUnquoted100KB(b *testing.B) {
	benchmarkCSVSuite(b, benchUnquoted100KB)
}

func BenchmarkCSVMixed100KB(b *testing.B) {
	benchmarkCSVSuite(b, benchMixed100KB)
}
