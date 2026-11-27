package pcsv_test

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"testing"

	"github.com/gatewaytofredom/pcsv"
)

func FuzzDifferentialEncodingCSV(f *testing.F) {
	seeds := []struct {
		data   []byte
		opts   uint16
		fields int8
	}{
		{[]byte(""), 0, 0},
		{[]byte("a,b,c\n1,2,3\n"), 0, 0},
		{[]byte("\"a\"\"b\",c\r\n\"d\r\ne\",f\r"), 0, 0},
		{[]byte("# comment\n # not comment\n  a , \"b\" \n"), 0x0f, -1},
		{[]byte("a;b;c\n1;\"2;3\";4\n"), 0x120, 3},
		{[]byte("a§b§c\n\"x§y\"§z§w\n"), 0x400, 0},
		{[]byte("a,b\"c,d\n\"unclosed"), 0, 0},
		{[]byte("a,b\"c,d\n\"unclosed"), 1, 0},
		{[]byte("\r\n\n  \n\t\n\r"), 0x02, 0},
		{[]byte(bytes.Repeat([]byte("col1,col2,\"val,3\"\r\n"), 20)), 0, 0},
	}
	for _, s := range seeds {
		f.Add(s.data, s.opts, s.fields)
	}

	commas := []rune{',', '\t', ';', ' ', '§'}
	comments := []rune{0, '#', ';', '§'}

	f.Fuzz(func(t *testing.T, data []byte, optBits uint16, fieldsPerRecord int8) {
		lazyQuotes := optBits&1 != 0
		trimLeadingSpace := optBits&2 != 0
		reuseRecord := optBits&4 != 0
		comma := commas[int(optBits>>3)%len(commas)]
		comment := comments[int(optBits>>6)%len(comments)]
		if comma == comment {
			comment = 0
		}

		fpr := int(fieldsPerRecord)
		if fpr < -1 {
			fpr = -1
		} else if fpr > 5 {
			fpr = 5
		}

		cfg := csvCfg{
			comma:            comma,
			comment:          comment,
			fieldsPerRecord:  fpr,
			lazyQuotes:       lazyQuotes,
			trimLeadingSpace: trimLeadingSpace,
			reuseRecord:      reuseRecord,
		}

		std := cfg.newStdlib(bytes.NewReader(data))
		pReader := pcsv.NewReader(bytes.NewReader(data))
		cfg.applyPcsv(pReader)
		pBytes := pcsv.NewBytesReader(data)
		cfg.applyPcsv(pBytes)
		pSmall := pcsv.NewReader(&chunkedReader{data: data, chunk: 7}, pcsv.WithBufferSize(16))
		cfg.applyPcsv(pSmall)

		for step := 0; ; step++ {
			wantRec, wantErr := std.Read()
			gotR, errR := pReader.Read()
			gotB, errB := pBytes.Read()
			gotS, errS := pSmall.Read()

			for _, item := range []struct {
				name string
				rec  []string
				err  error
				rd   *pcsv.Reader
			}{
				{"Reader", gotR, errR, pReader},
				{"BytesReader", gotB, errB, pBytes},
				{"SmallChunkReader", gotS, errS, pSmall},
			} {
				if classifyErr(item.err) != classifyErr(wantErr) {
					t.Fatalf("%s step %d (comma=%q comment=%q lazy=%v trim=%v fpr=%d): err=%v, want=%v",
						item.name, step, comma, comment, lazyQuotes, trimLeadingSpace, fpr, item.err, wantErr)
				}
				var wantPE *csv.ParseError
				var gotPE *pcsv.ParseError
				if errors.As(wantErr, &wantPE) && errors.As(item.err, &gotPE) {
					if gotPE.StartLine != wantPE.StartLine || gotPE.Line != wantPE.Line || gotPE.Column != wantPE.Column {
						t.Fatalf("%s step %d: ParseError pos=(%d,%d,%d), want=(%d,%d,%d)",
							item.name, step, gotPE.StartLine, gotPE.Line, gotPE.Column,
							wantPE.StartLine, wantPE.Line, wantPE.Column)
					}
				}
				if !equalStringSlices(item.rec, wantRec) {
					t.Fatalf("%s step %d: rec=%#v, want=%#v", item.name, step, item.rec, wantRec)
				}
				for i := range wantRec {
					wl, wc := std.FieldPos(i)
					gl, gc := item.rd.FieldPos(i)
					if gl != wl || gc != wc {
						t.Fatalf("%s step %d field %d: FieldPos=(%d,%d), want=(%d,%d)",
							item.name, step, i, gl, gc, wl, wc)
					}
				}
				if wantOff, ok := stdInputOffset(std); ok {
					if gotOff := item.rd.InputOffset(); gotOff != wantOff {
						t.Fatalf("%s step %d: InputOffset=%d, want=%d", item.name, step, gotOff, wantOff)
					}
				}
			}

			if wantErr == io.EOF || (wantErr != nil && !errors.Is(wantErr, csv.ErrFieldCount)) {
				break
			}
		}

		// Also verify Scan() matches Read() up to the first non-EOF error.
		std2 := cfg.newStdlib(bytes.NewReader(data))
		pScan := pcsv.NewBytesReader(data)
		cfg.applyPcsv(pScan)
		for pScan.Scan() {
			wantRec, wantErr := std2.Read()
			if wantErr != nil {
				t.Fatalf("Scan yielded record when stdlib returned err %v", wantErr)
			}
			gotRec := pScan.Record().Strings(nil)
			if !equalStringSlices(gotRec, wantRec) {
				t.Fatalf("Scan rec=%#v, want=%#v", gotRec, wantRec)
			}
		}
		_, wantErr := std2.Read()
		var wantScanErr error
		if wantErr != io.EOF {
			wantScanErr = wantErr
		}
		if classifyErr(pScan.Err()) != classifyErr(wantScanErr) {
			t.Fatalf("Scan err=%v, want=%v", pScan.Err(), wantScanErr)
		}
	})
}
