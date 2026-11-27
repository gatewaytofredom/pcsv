package pcsv_test

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gatewaytofredom/pcsv"
)

type chunkedReader struct {
	data  []byte
	chunk int
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := len(p)
	if r.chunk > 0 && n > r.chunk {
		n = r.chunk
	}
	if n > len(r.data) {
		n = len(r.data)
	}
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

type csvCfg struct {
	comma            rune
	comment          rune
	fieldsPerRecord  int
	lazyQuotes       bool
	trimLeadingSpace bool
	reuseRecord      bool
}

func (c csvCfg) newStdlib(r io.Reader) *csv.Reader {
	rd := csv.NewReader(r)
	if c.comma != 0 {
		rd.Comma = c.comma
	}
	rd.Comment = c.comment
	rd.FieldsPerRecord = c.fieldsPerRecord
	rd.LazyQuotes = c.lazyQuotes
	rd.TrimLeadingSpace = c.trimLeadingSpace
	rd.ReuseRecord = c.reuseRecord
	return rd
}

func (c csvCfg) applyPcsv(rd *pcsv.Reader) {
	if c.comma != 0 {
		rd.Comma = c.comma
	}
	rd.Comment = c.comment
	rd.FieldsPerRecord = c.fieldsPerRecord
	rd.LazyQuotes = c.lazyQuotes
	rd.TrimLeadingSpace = c.trimLeadingSpace
	rd.ReuseRecord = c.reuseRecord
}

func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s))
	copy(out, s)
	return out
}

func equalStringSlices(a, b []string) bool {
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

func classifyErr(err error) string {
	if err == nil {
		return "nil"
	}
	if err == io.EOF {
		return "EOF"
	}
	if errors.Is(err, csv.ErrBareQuote) || errors.Is(err, pcsv.ErrBareQuote) {
		return "ErrBareQuote"
	}
	if errors.Is(err, csv.ErrQuote) || errors.Is(err, pcsv.ErrQuote) {
		return "ErrQuote"
	}
	if errors.Is(err, csv.ErrFieldCount) || errors.Is(err, pcsv.ErrFieldCount) {
		return "ErrFieldCount"
	}
	return "other:" + err.Error()
}

func checkErrorMatch(t *testing.T, label string, gotErr, wantErr error) {
	t.Helper()
	gotKind := classifyErr(gotErr)
	wantKind := classifyErr(wantErr)
	if gotKind != wantKind {
		t.Fatalf("%s: error kind = %q (%v), want %q (%v)", label, gotKind, gotErr, wantKind, wantErr)
	}
	var wantPE *csv.ParseError
	var gotPE *pcsv.ParseError
	if errors.As(wantErr, &wantPE) {
		if !errors.As(gotErr, &gotPE) {
			t.Fatalf("%s: expected *pcsv.ParseError, got %T (%v)", label, gotErr, gotErr)
		}
		if gotPE.StartLine != wantPE.StartLine || gotPE.Line != wantPE.Line || gotPE.Column != wantPE.Column {
			t.Fatalf("%s: ParseError pos = (start=%d, line=%d, col=%d), want (start=%d, line=%d, col=%d)",
				label, gotPE.StartLine, gotPE.Line, gotPE.Column, wantPE.StartLine, wantPE.Line, wantPE.Column)
		}
	}
}

func compareDifferential(t *testing.T, name, input string, cfg csvCfg) {
	t.Helper()

	type step struct {
		rec    []string
		err    error
		pos    [][2]int
		offset int64
	}

	// Collect reference steps from stdlib encoding/csv.
	std := cfg.newStdlib(strings.NewReader(input))
	var wantSteps []step
	for {
		rec, err := std.Read()
		var positions [][2]int
		if rec != nil {
			positions = make([][2]int, len(rec))
			for i := range rec {
				l, c := std.FieldPos(i)
				positions[i] = [2]int{l, c}
			}
		}
		wantOff, hasOff := stdInputOffset(std)
		wantSteps = append(wantSteps, step{
			rec:    cloneStrings(rec),
			err:    err,
			pos:    positions,
			offset: wantOff,
		})
		_ = hasOff
		if err == io.EOF || (err != nil && !errors.Is(err, csv.ErrFieldCount)) {
			break
		}
	}

	stdAll, stdAllErr := cfg.newStdlib(strings.NewReader(input)).ReadAll()

	modes := []struct {
		name   string
		makeRd func() *pcsv.Reader
	}{
		{"Reader", func() *pcsv.Reader {
			rd := pcsv.NewReader(strings.NewReader(input))
			cfg.applyPcsv(rd)
			return rd
		}},
		{"OneByteReader", func() *pcsv.Reader {
			rd := pcsv.NewReader(&chunkedReader{data: []byte(input), chunk: 1})
			cfg.applyPcsv(rd)
			return rd
		}},
		{"Chunk7Reader", func() *pcsv.Reader {
			rd := pcsv.NewReader(&chunkedReader{data: []byte(input), chunk: 7})
			cfg.applyPcsv(rd)
			return rd
		}},
		{"BytesReader", func() *pcsv.Reader {
			rd := pcsv.NewBytesReader([]byte(input))
			cfg.applyPcsv(rd)
			return rd
		}},
	}

	for _, m := range modes {
		label := name + "/" + m.name

		// 1. Read() parity (records, errors, FieldPos, InputOffset)
		rd := m.makeRd()
		for i, want := range wantSteps {
			gotRec, gotErr := rd.Read()
			checkErrorMatch(t, label, gotErr, want.err)
			if !equalStringSlices(gotRec, want.rec) {
				t.Fatalf("%s step %d: Read() = %#v, want %#v", label, i, gotRec, want.rec)
			}
			if (gotRec == nil) != (want.rec == nil) && len(want.rec) == 0 {
				// Both empty/nil check: only flag if non-empty mismatch above, allow nil vs empty slice?
				// Actually check exact nilness on error vs EOF vs empty.
				if gotErr == nil && want.err == nil && len(gotRec) != len(want.rec) {
					t.Fatalf("%s step %d: len(gotRec)=%d != len(want.rec)=%d", label, i, len(gotRec), len(want.rec))
				}
			}
			for fIdx := range want.pos {
				gl, gc := rd.FieldPos(fIdx)
				if gl != want.pos[fIdx][0] || gc != want.pos[fIdx][1] {
					t.Fatalf("%s step %d field %d: FieldPos = (%d, %d), want (%d, %d)",
						label, i, fIdx, gl, gc, want.pos[fIdx][0], want.pos[fIdx][1])
				}
			}
			if _, hasOff := stdInputOffset(std); hasOff {
				if gotOff := rd.InputOffset(); gotOff != want.offset {
					t.Fatalf("%s step %d: InputOffset = %d, want %d", label, i, gotOff, want.offset)
				}
			}
		}

		// 2. ReadAll() parity
		rdAll := m.makeRd()
		gotAll, gotAllErr := rdAll.ReadAll()
		checkErrorMatch(t, label+"/ReadAll", gotAllErr, stdAllErr)
		if gotAllErr == nil {
			if len(gotAll) != len(stdAll) {
				t.Fatalf("%s/ReadAll: got %d records, want %d", label, len(gotAll), len(stdAll))
			}
			for i := range stdAll {
				if !equalStringSlices(gotAll[i], stdAll[i]) {
					t.Fatalf("%s/ReadAll row %d: got %#v, want %#v", label, i, gotAll[i], stdAll[i])
				}
			}
		}

		// 3. Scan() parity (when no ErrFieldCount mid-stream, or up to first non-EOF error)
		rdScan := m.makeRd()
		var scanRecs [][]string
		for rdScan.Scan() {
			rec := rdScan.Record()
			strs := rec.Strings(nil)
			// Also verify Field / FieldString / Fields consistency.
			fields := rec.Fields(nil)
			if len(fields) != rec.Len() || len(strs) != rec.Len() {
				t.Fatalf("%s/Scan: len mismatch: Fields=%d Strings=%d Len=%d", label, len(fields), len(strs), rec.Len())
			}
			for fi := 0; fi < rec.Len(); fi++ {
				if string(rec.Field(fi)) != strs[fi] || rec.FieldString(fi) != strs[fi] || string(fields[fi]) != strs[fi] {
					t.Fatalf("%s/Scan field %d mismatch", label, fi)
				}
			}
			scanRecs = append(scanRecs, strs)
		}
		scanErr := rdScan.Err()
		// Find first non-EOF error in wantSteps.
		var firstWantErr error
		var wantValidRecs [][]string
		for _, ws := range wantSteps {
			if ws.err != nil {
				if ws.err != io.EOF {
					firstWantErr = ws.err
				}
				break
			}
			wantValidRecs = append(wantValidRecs, ws.rec)
		}
		checkErrorMatch(t, label+"/Scan", scanErr, firstWantErr)
		if len(scanRecs) != len(wantValidRecs) {
			t.Fatalf("%s/Scan: got %d records, want %d", label, len(scanRecs), len(wantValidRecs))
		}
		for i := range wantValidRecs {
			if !equalStringSlices(scanRecs[i], wantValidRecs[i]) {
				t.Fatalf("%s/Scan row %d: got %#v, want %#v", label, i, scanRecs[i], wantValidRecs[i])
			}
		}

		// 4. ForEach() parity
		rdFE := m.makeRd()
		var feRecs [][]string
		feErr := rdFE.ForEach(func(rec pcsv.Record) error {
			feRecs = append(feRecs, rec.Strings(nil))
			return nil
		})
		checkErrorMatch(t, label+"/ForEach", feErr, firstWantErr)
		if len(feRecs) != len(wantValidRecs) {
			t.Fatalf("%s/ForEach: got %d records, want %d", label, len(feRecs), len(wantValidRecs))
		}
		for i := range wantValidRecs {
			if !equalStringSlices(feRecs[i], wantValidRecs[i]) {
				t.Fatalf("%s/ForEach row %d: got %#v, want %#v", label, i, feRecs[i], wantValidRecs[i])
			}
		}
	}
}

func TestDifferentialEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		input string
		cfg   csvCfg
	}{
		{"Empty", "", csvCfg{}},
		{"OnlyNewlines", "\n\n\r\n\n", csvCfg{}},
		{"SingleFieldNoNL", "abc", csvCfg{}},
		{"SingleFieldNL", "abc\n", csvCfg{}},
		{"SingleFieldCRLF", "abc\r\n", csvCfg{}},
		{"SimpleRows", "a,b,c\n1,2,3\n", csvCfg{}},
		{"NoTrailingNewline", "a,b,c\n1,2,3", csvCfg{}},
		{"TrailingComma", "a,b,\n1,,\n", csvCfg{}},
		{"TrailingCommaNoNL", "a,b,", csvCfg{}},
		{"TrailingCRAtEOF", "a,b\rc\r", csvCfg{}},
		{"TrailingCRAtEOFEmpty", "\r", csvCfg{}},
		{"TrailingCROnlyQuoted", "\"a\"\r", csvCfg{}},
		{"TrailingCRInsideQuotedEOF", "\"abc\r", csvCfg{lazyQuotes: true}},
		{"TrailingCRInsideQuotedEOFStrict", "\"abc\r", csvCfg{lazyQuotes: false}},
		{"BareCRInUnquoted", "a\rb,c\nd,e\rf", csvCfg{}},
		{"BareCRInQuoted", "\"a\rb\",c\n", csvCfg{}},
		{"CRLFNormalizedInQuoted", "\"line1\r\nline2\",b\r\n\"x\r\ny\r\n\",z", csvCfg{}},
		{"CRLFAtEndOfQuoted", "\"abc\r\n\"", csvCfg{}},
		{"BlankLinesVsWhitespace", "\n  \n\t\n\r\na,b\n \n", csvCfg{fieldsPerRecord: -1}},
		{"WhitespaceLineWithTrim", "  \n a , b \n", csvCfg{fieldsPerRecord: -1, trimLeadingSpace: true}},
		{"QuotedFieldsAndEscapes", `"hello","a""b","x,y","line1` + "\n" + `line2",""`, csvCfg{}},
		{"EmptyQuotedField", `"",a,""`, csvCfg{}},
		{"QuotedTrailingCRLF", "\"a\",\"b\"\r\n\"c\",\"d\"\r\n", csvCfg{}},
		{"CommaTab", "a\tb\tc\n1\t2\t3\n", csvCfg{comma: '\t'}},
		{"CommaSemi", "a;b;c\n\"1;2\";3;4\n", csvCfg{comma: ';'}},
		{"CommaPipe", "a|b|c\n1|2|3", csvCfg{comma: '|'}},
		{"CommaSpace", "a b c\n1 2 3\n", csvCfg{comma: ' '}},
		{"CommaMultibyte", "a§b§c\n\"1§2\"§3§4\n", csvCfg{comma: '§'}},
		{"CommentHash", "# comment\na,b\n# middle\nc,d\n# eof", csvCfg{comment: '#'}},
		{"CommentSemi", "; comment\na,b\n; middle\nc,d", csvCfg{comment: ';'}},
		{"CommentMultibyte", "§ comment\na,b\n§ another", csvCfg{comment: '§'}},
		{"CommentLeadingSpaceNotSkipped", " # not comment\na,b\n", csvCfg{comment: '#', trimLeadingSpace: false, fieldsPerRecord: -1}},
		{"CommentLeadingSpaceWithTrimNotSkipped", " # not comment\na,b\n", csvCfg{comment: '#', trimLeadingSpace: true, fieldsPerRecord: -1}},
		{"CommentWithCRLF", "# hello\r\na,b\r\n", csvCfg{comment: '#'}},
		{"CommentTrailingCROnly", "# hello\r", csvCfg{comment: '#'}},
		{"FieldsPerRecordZeroAuto", "a,b,c\n1,2,3\n4,5\n6,7,8\n", csvCfg{fieldsPerRecord: 0}},
		{"FieldsPerRecordPositive", "a,b\n1,2,3\n4\n5,6\n", csvCfg{fieldsPerRecord: 2}},
		{"FieldsPerRecordNegative", "a\nb,c\nd,e,f\n", csvCfg{fieldsPerRecord: -1}},
		{"BareQuoteStrict", "a,b\"c,d\ne,f,g\n", csvCfg{lazyQuotes: false, fieldsPerRecord: -1}},
		{"BareQuoteLazy", "a,b\"c,d\ne,f,g\n", csvCfg{lazyQuotes: true, fieldsPerRecord: -1}},
		{"ExtraneousQuoteStrict", `"ab"c,d`, csvCfg{lazyQuotes: false}},
		{"ExtraneousQuoteLazy", `"ab"c,d`, csvCfg{lazyQuotes: true}},
		{"UnclosedQuoteStrict", `a,"bc`, csvCfg{lazyQuotes: false}},
		{"UnclosedQuoteLazy", `a,"bc`, csvCfg{lazyQuotes: true}},
		{"TrimLeadingSpaceASCII", "  a,\t b,\v c,\f d, \"quoted\" \n", csvCfg{trimLeadingSpace: true}},
		{"TrimLeadingSpaceUnicodeNBSP", "\u00a0a,\u00a0 \"b\"\n,\u00a0\n", csvCfg{trimLeadingSpace: true, fieldsPerRecord: -1}},
		{"TrimLeadingSpaceNotNewline", " \na,b\n", csvCfg{trimLeadingSpace: true, fieldsPerRecord: -1}},
		{"TrimLeadingSpaceTrailingSpaceOnly", "   ", csvCfg{trimLeadingSpace: true}},
		{"ReuseRecordTrue", "a,b\n1,2\n3,4\n", csvCfg{reuseRecord: true}},
		{"MultilineFieldPos", "a,\"b\nc\r\nd\",e\n1,2,3\n", csvCfg{}},
		{"MultibyteCommaFieldPos", "  a§\u00a0\"b\nc\"§d\n", csvCfg{comma: '§', trimLeadingSpace: true}},
		{"LongLineSIMD", strings.Repeat("alpha,beta,gamma,delta,", 20) + "omega\n", csvCfg{}},
		{"LongQuotedSIMD", `"` + strings.Repeat("hello world! ", 20) + `","x""y"` + "\n", csvCfg{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compareDifferential(t, tc.name, tc.input, tc.cfg)
		})
	}
}

func TestInvalidDelimiters(t *testing.T) {
	badConfigs := []struct {
		name    string
		comma   rune
		comment rune
	}{
		{"CommaEqualsComment", ',', ','},
		{"CommaZero", 0, 0},
		{"CommaQuote", '"', 0},
		{"CommaLF", '\n', 0},
		{"CommaCR", '\r', 0},
		{"CommaInvalidRune", utf8.RuneError, 0},
		{"CommaAboveMax", rune(0x110000), 0},
		{"CommentQuote", ',', '"'},
		{"CommentLF", ',', '\n'},
		{"CommentCR", ',', '\r'},
		{"CommentInvalidRune", ',', utf8.RuneError},
	}

	for _, tc := range badConfigs {
		t.Run(tc.name, func(t *testing.T) {
			std := csv.NewReader(strings.NewReader("a,b\n"))
			std.Comma = tc.comma
			std.Comment = tc.comment
			_, stdErr := std.Read()
			if stdErr == nil {
				t.Fatalf("expected stdlib error for %s", tc.name)
			}

			rd := pcsv.NewReader(strings.NewReader("a,b\n"))
			rd.Comma = tc.comma
			rd.Comment = tc.comment
			if _, err := rd.Read(); err == nil {
				t.Fatalf("expected pcsv Read error for %s", tc.name)
			}

			rd2 := pcsv.NewBytesReader([]byte("a,b\n"))
			rd2.Comma = tc.comma
			rd2.Comment = tc.comment
			if rd2.Scan() || rd2.Err() == nil {
				t.Fatalf("expected pcsv Scan error for %s", tc.name)
			}
		})
	}
}

func TestLargeRecordOver128KB(t *testing.T) {
	bigUnquoted := strings.Repeat("x", 150*1024)
	bigQuoted := `"` + strings.Repeat("abc\"\"def,", 20*1024) + `"`
	input := bigUnquoted + "," + bigQuoted + "\nsmall1,small2\n"

	compareDifferential(t, "LargeRecord", input, csvCfg{})

	// Also test with tiny initial buffer size via WithBufferSize(32).
	rd := pcsv.NewReader(strings.NewReader(input), pcsv.WithBufferSize(32))
	recs, err := rd.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll with small bufSize failed: %v", err)
	}
	if len(recs) != 2 || len(recs[0]) != 2 || len(recs[0][0]) != len(bigUnquoted) {
		t.Fatalf("unexpected large record shape: rows=%d", len(recs))
	}
}

func TestResetAndResetBytes(t *testing.T) {
	rd := pcsv.NewReader(
		strings.NewReader("a;b\n1;2\n"),
		pcsv.WithComma(';'),
		pcsv.WithComment('#'),
		pcsv.WithFieldsPerRecord(2),
		pcsv.WithTrimLeadingSpace(true),
		pcsv.WithLazyQuotes(false),
		pcsv.WithReuseRecord(true),
	)

	recs, err := rd.ReadAll()
	if err != nil || len(recs) != 2 {
		t.Fatalf("initial ReadAll: recs=%v err=%v", recs, err)
	}

	// Switch Reader to BytesReader mode.
	rd.ResetBytes([]byte("# skip\n x ; \"y\"\n3;4\n"))
	var got [][]string
	if err := rd.ForEach(func(r pcsv.Record) error {
		got = append(got, r.Strings(nil))
		return nil
	}); err != nil {
		t.Fatalf("ForEach after ResetBytes: %v", err)
	}
	if len(got) != 2 || got[0][0] != "x " || got[0][1] != "y" || got[1][0] != "3" || got[1][1] != "4" {
		t.Fatalf("unexpected ResetBytes output: %#v", got)
	}

	// Switch back to io.Reader mode.
	rd.Reset(strings.NewReader("5;6\n"))
	rec, err := rd.Read()
	if err != nil || len(rec) != 2 || rec[0] != "5" || rec[1] != "6" {
		t.Fatalf("Read after Reset: rec=%#v err=%v", rec, err)
	}
}

func TestOptionsAndErrors(t *testing.T) {
	rd := pcsv.NewBytesReader(
		[]byte("# head\n  a | \"b\"\"c\" \n"),
		pcsv.WithComma('|'),
		pcsv.WithComment('#'),
		pcsv.WithFieldsPerRecord(-1),
		pcsv.WithLazyQuotes(true),
		pcsv.WithTrimLeadingSpace(true),
		pcsv.WithReuseRecord(true),
		pcsv.WithBufferSize(1024),
	)
	rec, err := rd.Read()
	if err != nil || len(rec) != 2 || rec[0] != "a" || rec[1] != `b"c ` {
		// Note: "b""c" followed by trailing space before \n with LazyQuotes=true.
		// Compare against stdlib to be sure.
		std := csv.NewReader(strings.NewReader("# head\n  a | \"b\"\"c\" \n"))
		std.Comma = '|'
		std.Comment = '#'
		std.FieldsPerRecord = -1
		std.LazyQuotes = true
		std.TrimLeadingSpace = true
		want, wantErr := std.Read()
		if wantErr != err || !equalStringSlices(rec, want) {
			t.Fatalf("got (%#v, %v), want (%#v, %v)", rec, err, want, wantErr)
		}
	}

	// FieldPos out-of-range panics.
	func() {
		defer func() {
			if recover() == nil {
				t.Fatalf("expected panic on negative FieldPos index")
			}
		}()
		rd.FieldPos(-1)
	}()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatalf("expected panic on out-of-bounds FieldPos index")
			}
		}()
		rd.FieldPos(99)
	}()

	// ParseError formatting & Unwrap.
	pe1 := &pcsv.ParseError{StartLine: 1, Line: 1, Column: 3, Err: pcsv.ErrBareQuote}
	if !errors.Is(pe1, pcsv.ErrBareQuote) || !strings.Contains(pe1.Error(), "parse error on line 1, column 3") {
		t.Fatalf("unexpected ParseError string: %q", pe1.Error())
	}
	pe2 := &pcsv.ParseError{StartLine: 1, Line: 3, Column: 2, Err: pcsv.ErrQuote}
	if !strings.Contains(pe2.Error(), "record on line 1; parse error on line 3, column 2") {
		t.Fatalf("unexpected multiline ParseError string: %q", pe2.Error())
	}
	pe3 := &pcsv.ParseError{StartLine: 2, Line: 2, Column: 1, Err: pcsv.ErrFieldCount}
	if !strings.Contains(pe3.Error(), "record on line 2:") {
		t.Fatalf("unexpected ErrFieldCount string: %q", pe3.Error())
	}

	// ForEach early stop returns callback error.
	sentinel := errors.New("stop early")
	rd2 := pcsv.NewBytesReader([]byte("a,b\nc,d\n"))
	if got := rd2.ForEach(func(pcsv.Record) error { return sentinel }); !errors.Is(got, sentinel) {
		t.Fatalf("ForEach early stop: got %v, want %v", got, sentinel)
	}
}

type failingReader struct {
	chunks [][]byte
	err    error
	empty  int
}

func (f *failingReader) Read(p []byte) (int, error) {
	if f.empty > 0 {
		f.empty--
		return 0, nil
	}
	if len(f.chunks) > 0 {
		c := f.chunks[0]
		f.chunks = f.chunks[1:]
		n := copy(p, c)
		if len(f.chunks) == 0 && f.err != nil {
			return n, f.err
		}
		return n, nil
	}
	if f.err != nil {
		return 0, f.err
	}
	return 0, io.EOF
}

func TestReadErrorsAndNoProgress(t *testing.T) {
	sentinel := errors.New("disk read failed")
	rd := pcsv.NewReader(&failingReader{chunks: [][]byte{[]byte("a,b\nc,")}, err: sentinel})
	rec, err := rd.Read()
	if err != nil || !equalStringSlices(rec, []string{"a", "b"}) {
		t.Fatalf("first row: got (%#v, %v)", rec, err)
	}
	_, err = rd.Read()
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}

	rdNoProg := pcsv.NewReader(&failingReader{empty: 200})
	if rdNoProg.Scan() || !errors.Is(rdNoProg.Err(), io.ErrNoProgress) {
		t.Fatalf("expected io.ErrNoProgress, got %v", rdNoProg.Err())
	}
}

func TestZeroAllocScan(t *testing.T) {
	row := []byte(`1001,2026-11-27T01:00:00Z,"Alice ""A"" Smith",active,99.95` + "\n")
	var buf bytes.Buffer
	for i := 0; i < 64; i++ {
		buf.Write(row)
	}
	data := buf.Bytes()

	bytesRd := pcsv.NewBytesReader(data)
	readerRd := pcsv.NewReader(bytes.NewReader(data))
	br := bytes.NewReader(data)
	fieldsScratch := make([][]byte, 0, 8)
	var sum int

	// Warmup both readers once so internal metadata slices are sized.
	for bytesRd.Scan() {
		rec := bytesRd.Record()
		fieldsScratch = rec.Fields(fieldsScratch[:0])
		sum += len(fieldsScratch[0])
	}
	if err := bytesRd.Err(); err != nil {
		t.Fatalf("warmup BytesReader err: %v", err)
	}

	for readerRd.Scan() {
		rec := readerRd.Record()
		fieldsScratch = rec.Fields(fieldsScratch[:0])
		sum += len(fieldsScratch[0])
	}
	if err := readerRd.Err(); err != nil {
		t.Fatalf("warmup Reader err: %v", err)
	}

	allocsBytesScan := testing.AllocsPerRun(50, func() {
		bytesRd.ResetBytes(data)
		for bytesRd.Scan() {
			rec := bytesRd.Record()
			fieldsScratch = rec.Fields(fieldsScratch[:0])
			sum += len(fieldsScratch[2])
		}
		if bytesRd.Err() != nil {
			t.Fatal(bytesRd.Err())
		}
	})
	if allocsBytesScan != 0 {
		t.Fatalf("BytesReader.Scan allocs/op = %.2f, want 0", allocsBytesScan)
	}

	allocsBytesForEach := testing.AllocsPerRun(50, func() {
		bytesRd.ResetBytes(data)
		if err := bytesRd.ForEach(func(rec pcsv.Record) error {
			sum += len(rec.Field(2))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	if allocsBytesForEach != 0 {
		t.Fatalf("BytesReader.ForEach allocs/op = %.2f, want 0", allocsBytesForEach)
	}

	allocsReaderScan := testing.AllocsPerRun(50, func() {
		br.Reset(data)
		readerRd.Reset(br)
		for readerRd.Scan() {
			rec := readerRd.Record()
			fieldsScratch = rec.Fields(fieldsScratch[:0])
			sum += len(fieldsScratch[2])
		}
		if readerRd.Err() != nil {
			t.Fatal(readerRd.Err())
		}
	})
	if allocsReaderScan != 0 {
		t.Fatalf("Reader.Scan allocs/op = %.2f, want 0", allocsReaderScan)
	}

	allocsReaderForEach := testing.AllocsPerRun(50, func() {
		br.Reset(data)
		readerRd.Reset(br)
		if err := readerRd.ForEach(func(rec pcsv.Record) error {
			sum += len(rec.Field(2))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	if allocsReaderForEach != 0 {
		t.Fatalf("Reader.ForEach allocs/op = %.2f, want 0", allocsReaderForEach)
	}

	if sum == 0 {
		t.Fatal("unreachable sum check")
	}
}
