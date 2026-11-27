package pcsv

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	defaultBufSize           = 64 * 1024
	maxScanChunk             = 1 << 30
	maxConsecutiveEmptyReads = 100
)

// A ParseError is returned for parsing errors.
// Line and column numbers are 1-indexed.
type ParseError struct {
	StartLine int   // Line where the record starts
	Line      int   // Line where the error occurred
	Column    int   // Column (1-based byte index) where the error occurred
	Err       error // The actual error
}

func (e *ParseError) Error() string {
	if e.Err == ErrFieldCount {
		return fmt.Sprintf("record on line %d: %v", e.Line, e.Err)
	}
	if e.StartLine != e.Line {
		return fmt.Sprintf("record on line %d; parse error on line %d, column %d: %v", e.StartLine, e.Line, e.Column, e.Err)
	}
	return fmt.Sprintf("parse error on line %d, column %d: %v", e.Line, e.Column, e.Err)
}

func (e *ParseError) Unwrap() error { return e.Err }

// These are the errors that can be returned in ParseError.Err.
var (
	ErrBareQuote  = errors.New("bare \" in non-quoted-field")
	ErrQuote      = errors.New("extraneous or missing \" in quoted-field")
	ErrFieldCount = errors.New("wrong number of fields")
)

var errInvalidDelim = errors.New("csv: invalid field or comment delimiter")

func validDelim(r rune) bool {
	return r != 0 && r != '"' && r != '\r' && r != '\n' && utf8.ValidRune(r) && r != utf8.RuneError
}

type fieldSpan struct {
	// If start >= 0, slice is buf[start:end:end].
	// If start < 0, slice is unescapeBuf[^start:end:end].
	start int
	end   int
}

type position struct {
	line int
	col  int
}

// Record is a zero-allocation borrowed view of the current CSV row.
// Borrowed byte slices returned by Field and Fields remain valid only until
// the next call to Scan, Read, Reset, or ResetBytes.
type Record struct {
	buf         []byte
	unescapeBuf []byte
	fields      []fieldSpan
}

// Len returns the number of fields in the record.
func (r Record) Len() int {
	return len(r.fields)
}

// Field returns a borrowed zero-copy byte slice for field i.
func (r Record) Field(i int) []byte {
	f := r.fields[i]
	if f.start < 0 {
		return r.unescapeBuf[^f.start:f.end:f.end]
	}
	return r.buf[f.start:f.end:f.end]
}

// FieldString returns a newly allocated string copy of field i.
func (r Record) FieldString(i int) string {
	return string(r.Field(i))
}

// Fields appends borrowed field byte slices to dst and returns the updated slice.
func (r Record) Fields(dst [][]byte) [][]byte {
	for i := range r.fields {
		dst = append(dst, r.Field(i))
	}
	return dst
}

// Strings appends string copies of all fields in the record to dst and returns
// the updated slice.
func (r Record) Strings(dst []string) []string {
	if len(r.fields) == 0 {
		return dst
	}
	total := 0
	for i := range r.fields {
		total += r.fieldLen(i)
	}
	if total == 0 {
		for range r.fields {
			dst = append(dst, "")
		}
		return dst
	}
	var sb strings.Builder
	sb.Grow(total)
	for i := range r.fields {
		sb.Write(r.Field(i))
	}
	s := sb.String()
	off := 0
	for i := range r.fields {
		n := r.fieldLen(i)
		dst = append(dst, s[off:off+n])
		off += n
	}
	return dst
}

func (r Record) fieldLen(i int) int {
	f := r.fields[i]
	if f.start < 0 {
		return f.end - ^f.start
	}
	return f.end - f.start
}

// Option configures a Reader.
type Option func(*Reader)

// WithComma sets the field delimiter rune (default ',').
func WithComma(c rune) Option {
	return func(r *Reader) { r.Comma = c }
}

// WithComment sets the comment rune (default 0, disabled).
func WithComment(c rune) Option {
	return func(r *Reader) { r.Comment = c }
}

// WithFieldsPerRecord sets the expected number of fields per record.
func WithFieldsPerRecord(n int) Option {
	return func(r *Reader) { r.FieldsPerRecord = n }
}

// WithLazyQuotes configures whether bare/non-doubled quotes are allowed.
func WithLazyQuotes(v bool) Option {
	return func(r *Reader) { r.LazyQuotes = v }
}

// WithTrimLeadingSpace configures whether leading whitespace in fields is trimmed.
func WithTrimLeadingSpace(v bool) Option {
	return func(r *Reader) { r.TrimLeadingSpace = v }
}

// WithReuseRecord configures whether Read may reuse the returned string slice backing array.
func WithReuseRecord(v bool) Option {
	return func(r *Reader) { r.ReuseRecord = v }
}

// WithBufferSize sets the initial read buffer size in bytes for io.Reader inputs.
func WithBufferSize(n int) Option {
	return func(r *Reader) {
		if n > 0 {
			r.bufSize = n
		}
	}
}

// Reader reads records from a CSV-encoded input stream or byte slice.
type Reader struct {
	// Comma is the field delimiter. Defaults to ','.
	Comma rune

	// Comment, if not 0, is the comment character. Lines beginning with Comment
	// without preceding whitespace are ignored.
	Comment rune

	// FieldsPerRecord is the number of expected fields per record.
	// If > 0, enforces exact field count. If 0, sets to first record's field count.
	// If < 0, disables the check.
	FieldsPerRecord int

	// If LazyQuotes is true, a quote may appear in an unquoted field and a
	// non-doubled quote may appear in a quoted field.
	LazyQuotes bool

	// If TrimLeadingSpace is true, leading white space in a field is ignored.
	TrimLeadingSpace bool

	// ReuseRecord controls whether calls to Read may return a slice sharing
	// the backing array of the previous call's returned slice.
	ReuseRecord bool

	src        io.Reader
	bytesMode  bool
	buf        []byte
	pos        int
	end        int
	eof        bool
	readErr    error
	baseOffset int64
	bufSize    int

	numLine int

	// Cached structural positions for the ASCII Comma fast path.
	idxBuf      [512]uint32
	idxBase     int
	idxLen      int
	idxPos      int
	idxConsumed int
	idxDelim    byte

	fields      []fieldSpan
	fieldPos    []position
	unescapeBuf []byte
	strBuf      []byte
	lastRecord  []string

	rec Record
	err error
}

// NewReader returns a new Reader that reads from src.
func NewReader(src io.Reader, opts ...Option) *Reader {
	r := &Reader{
		Comma:   ',',
		bufSize: defaultBufSize,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	r.Reset(src)
	return r
}

// NewBytesReader returns a new zero-copy Reader over b.
// b must not be mutated while the Reader is in use; the Reader never mutates b.
func NewBytesReader(b []byte, opts ...Option) *Reader {
	r := &Reader{
		Comma:   ',',
		bufSize: defaultBufSize,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	r.ResetBytes(b)
	return r
}

// Reset resets the Reader to read from src while preserving configuration and
// reusing internal buffers when possible.
func (r *Reader) Reset(src io.Reader) {
	if r.bytesMode {
		r.buf = nil
	}
	r.src = src
	r.bytesMode = false
	r.pos = 0
	r.end = 0
	r.eof = false
	r.readErr = nil
	r.baseOffset = 0
	r.numLine = 0
	r.invalidateIdx()
	r.fields = r.fields[:0]
	r.fieldPos = r.fieldPos[:0]
	r.unescapeBuf = r.unescapeBuf[:0]
	r.rec = Record{}
	r.err = nil
}

// ResetBytes resets the Reader to read zero-copy from b while preserving
// configuration and reusing internal metadata slices.
func (r *Reader) ResetBytes(b []byte) {
	r.src = nil
	r.bytesMode = true
	r.buf = b
	r.pos = 0
	r.end = len(b)
	r.eof = true
	r.readErr = nil
	r.baseOffset = 0
	r.numLine = 0
	r.invalidateIdx()
	r.fields = r.fields[:0]
	r.fieldPos = r.fieldPos[:0]
	r.unescapeBuf = r.unescapeBuf[:0]
	r.rec = Record{}
	r.err = nil
}

// Scan advances the Reader to the next record, which will then be available
// through the Record method. It returns false when the input ends or an error occurs.
func (r *Reader) Scan() bool {
	if r.err != nil {
		return false
	}
	err := r.nextRecord()
	if err == io.EOF {
		return false
	}
	if err != nil {
		r.err = err
		return false
	}
	return true
}

// Record returns the most recent record parsed by Scan.
func (r *Reader) Record() Record {
	return r.rec
}

// Err returns the first non-EOF error encountered by Scan.
func (r *Reader) Err() error {
	return r.err
}

// ForEach calls fn for every record in the input until EOF or an error occurs.
func (r *Reader) ForEach(fn func(Record) error) error {
	for r.Scan() {
		if err := fn(r.rec); err != nil {
			return err
		}
	}
	return r.err
}

// Read reads one record (a slice of fields) from r, matching encoding/csv.Reader.Read.
func (r *Reader) Read() (record []string, err error) {
	if r.ReuseRecord {
		record, err = r.readStrings(r.lastRecord)
		r.lastRecord = record
	} else {
		record, err = r.readStrings(nil)
	}
	return record, err
}

// ReadAll reads all the remaining records from r, matching encoding/csv.Reader.ReadAll.
func (r *Reader) ReadAll() (records [][]string, err error) {
	for {
		record, err := r.readStrings(nil)
		if err == io.EOF {
			return records, nil
		}
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
}

// FieldPos returns the 1-based line and byte column of the start of field in
// the most recently parsed record. It panics if field is out of range.
func (r *Reader) FieldPos(field int) (line, column int) {
	if field < 0 || field >= len(r.fieldPos) {
		panic("out of range index passed to FieldPos")
	}
	p := r.fieldPos[field]
	return p.line, p.col
}

// InputOffset returns the input stream byte offset of the current reader position.
func (r *Reader) InputOffset() int64 {
	return r.baseOffset + int64(r.pos)
}

func (r *Reader) readStrings(dst []string) ([]string, error) {
	err := r.nextRecord()
	if err == io.EOF {
		return nil, io.EOF
	}
	if err == errInvalidDelim {
		return nil, errInvalidDelim
	}
	if err != nil && len(r.fields) == 0 && r.readErr == err {
		return nil, err
	}

	n := len(r.fields)
	r.strBuf = r.strBuf[:0]
	for i := 0; i < n; i++ {
		r.strBuf = append(r.strBuf, r.rec.Field(i)...)
	}
	str := string(r.strBuf)

	dst = dst[:0]
	if cap(dst) < n {
		dst = make([]string, n)
	}
	dst = dst[:n]

	pre := 0
	for i := 0; i < n; i++ {
		end := pre + r.rec.fieldLen(i)
		dst[i] = str[pre:end]
		pre = end
	}
	return dst, err
}

func (r *Reader) invalidateIdx() {
	r.idxBase = 0
	r.idxLen = 0
	r.idxPos = 0
	r.idxConsumed = 0
}

func (r *Reader) ensureBuf() {
	if r.bytesMode || r.buf != nil {
		return
	}
	sz := r.bufSize
	if sz <= 0 {
		sz = defaultBufSize
	}
	r.buf = make([]byte, sz)
}

// refill shifts incomplete record data starting at recStart to offset 0 of r.buf
// (growing r.buf if recStart == 0 and the buffer is full) and reads more bytes
// from r.src. It returns shift (equal to recStart) by which all buffer-relative
// offsets must be decremented.
func (r *Reader) refill(recStart int) int {
	if r.eof {
		return 0
	}
	shift := recStart
	rem := r.end - recStart
	if shift > 0 {
		if rem > 0 {
			copy(r.buf[0:], r.buf[recStart:r.end])
		}
		r.baseOffset += int64(shift)
		r.end = rem
		for i := range r.fields {
			if r.fields[i].start >= 0 {
				r.fields[i].start -= shift
				r.fields[i].end -= shift
			}
		}
	} else if r.end == len(r.buf) {
		newCap := len(r.buf) * 2
		if newCap < 64 {
			newCap = 64
		}
		if r.bufSize > newCap {
			newCap = r.bufSize
		}
		nb := make([]byte, newCap)
		copy(nb, r.buf[:r.end])
		r.buf = nb
	}
	r.invalidateIdx()

	for empty := 0; r.end < len(r.buf); {
		n, err := r.src.Read(r.buf[r.end:])
		if n > 0 {
			r.end += n
			if err != nil {
				if err == io.EOF {
					r.eof = true
				} else {
					r.readErr = err
					r.eof = true
				}
			}
			return shift
		}
		if err != nil {
			if err == io.EOF {
				r.eof = true
			} else {
				r.readErr = err
				r.eof = true
			}
			return shift
		}
		empty++
		if empty >= maxConsecutiveEmptyReads {
			r.readErr = io.ErrNoProgress
			r.eof = true
			return shift
		}
	}
	return shift
}

func (r *Reader) nextRecord() error {
	if r.Comma == r.Comment || !validDelim(r.Comma) || (r.Comment != 0 && !validDelim(r.Comment)) {
		return errInvalidDelim
	}
	r.ensureBuf()

	r.fields = r.fields[:0]
	r.fieldPos = r.fieldPos[:0]
	r.unescapeBuf = r.unescapeBuf[:0]

	if err := r.skipBlankAndComments(); err != nil {
		r.rec = Record{}
		return err
	}

	var err error
	var recLine int
	if r.Comma < utf8.RuneSelf {
		recLine, err = r.parseRecordFast(byte(r.Comma))
	} else {
		recLine, err = r.parseRecordSlow()
	}

	if r.FieldsPerRecord > 0 {
		if len(r.fields) != r.FieldsPerRecord && err == nil {
			err = &ParseError{
				StartLine: recLine,
				Line:      recLine,
				Column:    1,
				Err:       ErrFieldCount,
			}
		}
	} else if r.FieldsPerRecord == 0 {
		r.FieldsPerRecord = len(r.fields)
	}

	r.rec = Record{
		buf:         r.buf,
		unescapeBuf: r.unescapeBuf,
		fields:      r.fields,
	}
	return err
}

func (r *Reader) skipBlankAndComments() error {
	p := r.pos
	for {
		for p >= r.end {
			if r.eof {
				r.pos = p
				if r.readErr != nil {
					return r.readErr
				}
				return io.EOF
			}
			shift := r.refill(p)
			p -= shift
		}

		c := r.buf[p]
		if c == '\n' {
			r.numLine++
			p++
			continue
		}
		if c == '\r' {
			for p+1 >= r.end && !r.eof {
				shift := r.refill(p)
				p -= shift
			}
			if p+1 < r.end && r.buf[p+1] == '\n' {
				r.numLine++
				p += 2
				continue
			}
			if p+1 == r.end && r.eof {
				// Trailing \r right before EOF is dropped by encoding/csv, yielding a blank line.
				r.numLine++
				p++
				continue
			}
		}

		if r.Comment != 0 {
			var rn rune
			if r.buf[p] < utf8.RuneSelf {
				rn = rune(r.buf[p])
			} else {
				for r.end-p < utf8.UTFMax && !r.eof {
					shift := r.refill(p)
					p -= shift
				}
				rn, _ = utf8.DecodeRune(r.buf[p:r.end])
			}
			if rn == r.Comment {
				r.numLine++
				for {
					if idx := bytes.IndexByte(r.buf[p:r.end], '\n'); idx >= 0 {
						p += idx + 1
						break
					}
					if r.eof {
						r.pos = r.end
						if r.readErr != nil {
							return r.readErr
						}
						return io.EOF
					}
					r.refill(r.end)
					p = 0
				}
				continue
			}
		}

		r.pos = p
		return nil
	}
}

func (r *Reader) findStructInBuf(from int, delim byte) (idx int, ch byte, found bool) {
	if r.idxDelim != delim {
		r.invalidateIdx()
	}
	for {
		for r.idxPos < r.idxLen {
			pos := r.idxBase + int(r.idxBuf[r.idxPos])
			if pos >= from {
				r.idxPos++
				return pos, r.buf[pos], true
			}
			r.idxPos++
		}

		scanStart := r.idxConsumed
		if from > scanStart {
			scanStart = from
		}
		if scanStart >= r.end {
			return r.end, 0, false
		}
		scanEnd := r.end
		if scanEnd-scanStart > maxScanChunk {
			scanEnd = scanStart + maxScanChunk
		}
		n, consumed := indexStructuralFast(r.buf[scanStart:scanEnd], delim, r.idxBuf[:])
		r.idxBase = scanStart
		r.idxLen = n
		r.idxPos = 0
		r.idxConsumed = scanStart + consumed
		r.idxDelim = delim
		if n > 0 {
			r.idxPos = 1
			pos := scanStart + int(r.idxBuf[0])
			return pos, r.buf[pos], true
		}
	}
}

func (r *Reader) appendUnescapedField(startOff int) {
	r.fields = append(r.fields, fieldSpan{
		start: ^startOff,
		end:   len(r.unescapeBuf),
	})
}

func (r *Reader) appendBufField(start, end int) {
	r.fields = append(r.fields, fieldSpan{
		start: start,
		end:   end,
	})
}

// preserveFieldsForError copies any borrowed buf-slice fields into unescapeBuf
// before skipToEndOfLine discards/overwrites r.buf.
func (r *Reader) preserveFieldsForError() {
	for i := range r.fields {
		f := r.fields[i]
		if f.start >= 0 {
			off := len(r.unescapeBuf)
			r.unescapeBuf = append(r.unescapeBuf, r.buf[f.start:f.end]...)
			r.fields[i] = fieldSpan{start: ^off, end: len(r.unescapeBuf)}
		}
	}
}

func (r *Reader) skipToEndOfLine(p int) int {
	for {
		if idx := bytes.IndexByte(r.buf[p:r.end], '\n'); idx >= 0 {
			return p + idx + 1
		}
		if r.eof {
			return r.end
		}
		r.refill(r.end)
		p = 0
	}
}

func (r *Reader) trimSpace(p, recStart, lineStart int) (int, int, int) {
	for {
		for p < r.end {
			c := r.buf[p]
			if c == ' ' || c == '\t' || c == '\v' || c == '\f' {
				p++
				continue
			}
			if c == '\n' {
				return p, recStart, lineStart
			}
			if c == '\r' {
				for p+1 >= r.end && !r.eof {
					shift := r.refill(recStart)
					p -= shift
					recStart -= shift
					lineStart -= shift
				}
				if (p+1 < r.end && r.buf[p+1] == '\n') || (p+1 == r.end && r.eof) {
					return p, recStart, lineStart
				}
				p++
				continue
			}
			if c < utf8.RuneSelf {
				return p, recStart, lineStart
			}
			for r.end-p < utf8.UTFMax && !r.eof {
				shift := r.refill(recStart)
				p -= shift
				recStart -= shift
				lineStart -= shift
			}
			rn, size := utf8.DecodeRune(r.buf[p:r.end])
			if !unicode.IsSpace(rn) {
				return p, recStart, lineStart
			}
			p += size
		}
		if r.eof {
			return p, recStart, lineStart
		}
		shift := r.refill(recStart)
		p -= shift
		recStart -= shift
		lineStart -= shift
	}
}

func countLinesInSegment(buf []byte, segStart, segEnd int, atEOF bool, lineNum, lineStart int) (int, int) {
	if segEnd <= segStart {
		return lineNum, lineStart
	}
	scanEnd := segEnd
	if atEOF && buf[segEnd-1] == '\n' {
		scanEnd--
	}
	if scanEnd <= segStart {
		return lineNum, lineStart
	}
	seg := buf[segStart:scanEnd]
	if lastNL := bytes.LastIndexByte(seg, '\n'); lastNL >= 0 {
		if bytes.IndexByte(seg[:lastNL], '\n') < 0 {
			lineNum++
		} else {
			lineNum += bytes.Count(seg[:lastNL+1], []byte{'\n'})
		}
		lineStart = segStart + lastNL + 1
	}
	return lineNum, lineStart
}

func (r *Reader) parseRecordFast(delim byte) (int, error) {
	r.numLine++
	recLine := r.numLine
	lineNum := r.numLine
	recStart := r.pos
	lineStart := r.pos
	p := r.pos

parseField:
	for {
		if r.TrimLeadingSpace {
			p, recStart, lineStart = r.trimSpace(p, recStart, lineStart)
		}

		for p >= r.end && !r.eof {
			shift := r.refill(recStart)
			p -= shift
			recStart -= shift
			lineStart -= shift
		}

		col := 1 + (p - lineStart)

		if p >= r.end || r.buf[p] != '"' {
			// Unquoted field.
			fieldStart := p
			scanFrom := p
			for {
				idx, ch, found := r.findStructInBuf(scanFrom, delim)
				if !found {
					if !r.eof {
						scanFrom = r.end
						shift := r.refill(recStart)
						p -= shift
						fieldStart -= shift
						scanFrom -= shift
						recStart -= shift
						lineStart -= shift
						continue
					}
					r.appendBufField(fieldStart, r.end)
					r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
					p = r.end
					if r.readErr != nil {
						r.pos = p
						r.numLine = lineNum
						return recLine, r.readErr
					}
					break parseField
				}

				switch ch {
				case delim:
					r.appendBufField(fieldStart, idx)
					r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
					p = idx + 1
					continue parseField

				case '\n':
					r.appendBufField(fieldStart, idx)
					r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
					p = idx + 1
					break parseField

				case '\r':
					for idx+1 >= r.end && !r.eof {
						shift := r.refill(recStart)
						p -= shift
						fieldStart -= shift
						idx -= shift
						recStart -= shift
						lineStart -= shift
					}
					if idx+1 < r.end && r.buf[idx+1] == '\n' {
						r.appendBufField(fieldStart, idx)
						r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
						p = idx + 2
						break parseField
					}
					if idx+1 == r.end && r.eof {
						// Trailing \r right before EOF.
						r.appendBufField(fieldStart, idx)
						r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
						p = idx + 1
						break parseField
					}
					// Bare \r inside unquoted field.
					scanFrom = idx + 1

				case '"':
					if !r.LazyQuotes {
						errCol := 1 + (idx - lineStart)
						r.preserveFieldsForError()
						r.pos = r.skipToEndOfLine(idx)
						r.numLine = lineNum
						return recLine, &ParseError{
							StartLine: recLine,
							Line:      lineNum,
							Column:    errCol,
							Err:       ErrBareQuote,
						}
					}
					scanFrom = idx + 1
				}
			}
		} else {
			var more bool
			var err error
			p, recStart, lineStart, lineNum, more, err = r.parseQuotedField(p, recStart, lineStart, lineNum, recLine, col)
			if err != nil {
				return recLine, err
			}
			if more {
				continue parseField
			}
			break parseField
		}
	}

	r.pos = p
	r.numLine = lineNum
	return recLine, nil
}

func (r *Reader) finishQuotedField(needsUnescape bool, unescapeStart, contentStart, p, hit int, fieldStartPos position) {
	if needsUnescape {
		r.unescapeBuf = append(r.unescapeBuf, r.buf[p:hit]...)
		r.appendUnescapedField(unescapeStart)
	} else {
		r.appendBufField(contentStart, hit)
	}
	r.fieldPos = append(r.fieldPos, fieldStartPos)
}

func (r *Reader) parseQuotedField(p, recStart, lineStart, lineNum, recLine, col int) (int, int, int, int, bool, error) {
	fieldStartPos := position{line: lineNum, col: col}
	p++ // skip opening '"'
	contentStart := p
	needsUnescape := false
	unescapeStart := len(r.unescapeBuf)
	comma := r.Comma
	isASCII := comma < utf8.RuneSelf
	needAfterQuote := 2
	if !isASCII {
		needAfterQuote = utf8.UTFMax
	}

	for {
		rel := scanQuoteCRFast(r.buf[p:r.end])
		hit := p + rel

		if hit == r.end {
			if !r.eof {
				// Leave a trailing \n uncounted until after refill so we know whether EOF follows immediately.
				flushEnd := hit
				if flushEnd > p && r.buf[flushEnd-1] == '\n' {
					flushEnd--
				}
				lineNum, lineStart = countLinesInSegment(r.buf, p, flushEnd, false, lineNum, lineStart)
				if needsUnescape {
					r.unescapeBuf = append(r.unescapeBuf, r.buf[p:flushEnd]...)
				}
				p = flushEnd
				shift := r.refill(recStart)
				p -= shift
				contentStart -= shift
				recStart -= shift
				lineStart -= shift
				continue
			}

			lineNum, lineStart = countLinesInSegment(r.buf, p, hit, true, lineNum, lineStart)
			if r.readErr != nil {
				r.pos = r.end
				r.numLine = lineNum
				return p, recStart, lineStart, lineNum, false, r.readErr
			}
			if !r.LazyQuotes {
				errCol := 1 + (hit - lineStart)
				r.preserveFieldsForError()
				r.pos = hit
				r.numLine = lineNum
				return p, recStart, lineStart, lineNum, false, &ParseError{
					StartLine: recLine,
					Line:      lineNum,
					Column:    errCol,
					Err:       ErrQuote,
				}
			}
			r.finishQuotedField(needsUnescape, unescapeStart, contentStart, p, hit, fieldStartPos)
			return hit, recStart, lineStart, lineNum, false, nil
		}

		if r.buf[hit] == '\r' {
			for hit+1 >= r.end && !r.eof {
				shift := r.refill(recStart)
				p -= shift
				hit -= shift
				contentStart -= shift
				recStart -= shift
				lineStart -= shift
			}
			trailingCREOF := hit+1 == r.end && r.eof
			lineNum, lineStart = countLinesInSegment(r.buf, p, hit, trailingCREOF, lineNum, lineStart)
			if hit+1 < r.end && r.buf[hit+1] == '\n' {
				if !needsUnescape {
					needsUnescape = true
					r.unescapeBuf = append(r.unescapeBuf, r.buf[contentStart:hit]...)
				} else {
					r.unescapeBuf = append(r.unescapeBuf, r.buf[p:hit]...)
				}
				r.unescapeBuf = append(r.unescapeBuf, '\n')
				p = hit + 2
				for p >= r.end && !r.eof {
					shift := r.refill(recStart)
					p -= shift
					contentStart -= shift
					recStart -= shift
					lineStart -= shift
				}
				if p < r.end && r.buf[p] == '\r' {
					for p+1 >= r.end && !r.eof {
						shift := r.refill(recStart)
						p -= shift
						contentStart -= shift
						recStart -= shift
						lineStart -= shift
					}
				}
				if p < r.end && !(p+1 == r.end && r.eof && r.buf[p] == '\r') {
					lineNum++
					lineStart = p
				} else {
					// Normalized \r\n -> \n right at EOF (or followed only by trailing \r at EOF): match encoding/csv column accounting.
					lineStart++
				}
				continue
			}
			if trailingCREOF {
				// Trailing \r right before EOF inside quoted field.
				if !needsUnescape {
					needsUnescape = true
					r.unescapeBuf = append(r.unescapeBuf, r.buf[contentStart:hit]...)
				} else {
					r.unescapeBuf = append(r.unescapeBuf, r.buf[p:hit]...)
				}
				p = hit + 1
				lineStart++
				continue
			}
			// Bare \r inside quoted field stays as \r.
			if needsUnescape {
				r.unescapeBuf = append(r.unescapeBuf, r.buf[p:hit+1]...)
			}
			p = hit + 1
			continue
		}

		lineNum, lineStart = countLinesInSegment(r.buf, p, hit, false, lineNum, lineStart)

		// r.buf[hit] == '"'
		for r.end-(hit+1) < needAfterQuote && !r.eof {
			shift := r.refill(recStart)
			p -= shift
			hit -= shift
			contentStart -= shift
			recStart -= shift
			lineStart -= shift
		}
		after := hit + 1
		if after < r.end {
			next := r.buf[after]
			if next == '"' {
				if !needsUnescape {
					needsUnescape = true
					r.unescapeBuf = append(r.unescapeBuf, r.buf[contentStart:hit]...)
				} else {
					r.unescapeBuf = append(r.unescapeBuf, r.buf[p:hit]...)
				}
				r.unescapeBuf = append(r.unescapeBuf, '"')
				p = after + 1
				continue
			}
			if isASCII && next == byte(comma) {
				r.finishQuotedField(needsUnescape, unescapeStart, contentStart, p, hit, fieldStartPos)
				return after + 1, recStart, lineStart, lineNum, true, nil
			}
			if !isASCII && next >= utf8.RuneSelf {
				rn, size := utf8.DecodeRune(r.buf[after:r.end])
				if rn == comma {
					r.finishQuotedField(needsUnescape, unescapeStart, contentStart, p, hit, fieldStartPos)
					return after + size, recStart, lineStart, lineNum, true, nil
				}
			}
			if next == '\n' {
				r.finishQuotedField(needsUnescape, unescapeStart, contentStart, p, hit, fieldStartPos)
				return after + 1, recStart, lineStart, lineNum, false, nil
			}
			if next == '\r' {
				if (after+1 < r.end && r.buf[after+1] == '\n') || (after+1 == r.end && r.eof) {
					r.finishQuotedField(needsUnescape, unescapeStart, contentStart, p, hit, fieldStartPos)
					if after+1 < r.end {
						return after + 2, recStart, lineStart, lineNum, false, nil
					}
					return after + 1, recStart, lineStart, lineNum, false, nil
				}
			}
		} else if r.eof {
			r.finishQuotedField(needsUnescape, unescapeStart, contentStart, p, hit, fieldStartPos)
			return after, recStart, lineStart, lineNum, false, nil
		}

		if r.LazyQuotes {
			if !needsUnescape {
				needsUnescape = true
				r.unescapeBuf = append(r.unescapeBuf, r.buf[contentStart:hit]...)
			} else {
				r.unescapeBuf = append(r.unescapeBuf, r.buf[p:hit]...)
			}
			r.unescapeBuf = append(r.unescapeBuf, '"')
			p = after
			continue
		}

		errCol := 1 + (hit - lineStart)
		r.preserveFieldsForError()
		r.pos = r.skipToEndOfLine(hit)
		r.numLine = lineNum
		return p, recStart, lineStart, lineNum, false, &ParseError{
			StartLine: recLine,
			Line:      lineNum,
			Column:    errCol,
			Err:       ErrQuote,
		}
	}
}

func (r *Reader) parseRecordSlow() (int, error) {
	r.numLine++
	recLine := r.numLine
	lineNum := r.numLine
	recStart := r.pos
	lineStart := r.pos
	p := r.pos
	comma := r.Comma

parseField:
	for {
		if r.TrimLeadingSpace {
			p, recStart, lineStart = r.trimSpace(p, recStart, lineStart)
		}

		for p >= r.end && !r.eof {
			shift := r.refill(recStart)
			p -= shift
			recStart -= shift
			lineStart -= shift
		}

		col := 1 + (p - lineStart)

		if p >= r.end || r.buf[p] != '"' {
			fieldStart := p
			q := p
			for {
				for q >= r.end && !r.eof {
					shift := r.refill(recStart)
					p -= shift
					fieldStart -= shift
					q -= shift
					recStart -= shift
					lineStart -= shift
				}
				if q >= r.end {
					r.appendBufField(fieldStart, r.end)
					r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
					p = r.end
					if r.readErr != nil {
						r.pos = p
						r.numLine = lineNum
						return recLine, r.readErr
					}
					break parseField
				}

				c := r.buf[q]
				if c < utf8.RuneSelf {
					switch c {
					case '\n':
						r.appendBufField(fieldStart, q)
						r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
						p = q + 1
						break parseField
					case '\r':
						for q+1 >= r.end && !r.eof {
							shift := r.refill(recStart)
							p -= shift
							fieldStart -= shift
							q -= shift
							recStart -= shift
							lineStart -= shift
						}
						if q+1 < r.end && r.buf[q+1] == '\n' {
							r.appendBufField(fieldStart, q)
							r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
							p = q + 2
							break parseField
						}
						if q+1 == r.end && r.eof {
							r.appendBufField(fieldStart, q)
							r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
							p = q + 1
							break parseField
						}
						q++
					case '"':
						if !r.LazyQuotes {
							errCol := 1 + (q - lineStart)
							r.preserveFieldsForError()
							r.pos = r.skipToEndOfLine(q)
							r.numLine = lineNum
							return recLine, &ParseError{
								StartLine: recLine,
								Line:      lineNum,
								Column:    errCol,
								Err:       ErrBareQuote,
							}
						}
						q++
					default:
						q++
					}
					continue
				}

				for r.end-q < utf8.UTFMax && !r.eof {
					shift := r.refill(recStart)
					p -= shift
					fieldStart -= shift
					q -= shift
					recStart -= shift
					lineStart -= shift
				}
				rn, size := utf8.DecodeRune(r.buf[q:r.end])
				if rn == comma {
					r.appendBufField(fieldStart, q)
					r.fieldPos = append(r.fieldPos, position{line: lineNum, col: col})
					p = q + size
					continue parseField
				}
				q += size
			}
		} else {
			var more bool
			var err error
			p, recStart, lineStart, lineNum, more, err = r.parseQuotedField(p, recStart, lineStart, lineNum, recLine, col)
			if err != nil {
				return recLine, err
			}
			if more {
				continue parseField
			}
			break parseField
		}
	}

	r.pos = p
	r.numLine = lineNum
	return recLine, nil
}
