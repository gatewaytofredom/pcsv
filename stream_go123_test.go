//go:build go1.23

package pcsv_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gatewaytofredom/pcsv"
)

func TestRecordsIter(t *testing.T) {
	input := "id,name,role\n1,Alice,admin\n2,Bob,user\n3,Carol,guest\n"
	var rows [][]string
	for rec, err := range pcsv.Records(strings.NewReader(input)) {
		if err != nil {
			t.Fatalf("Records unexpected error: %v", err)
		}
		rows = append(rows, rec.Strings(nil))
	}
	if len(rows) != 4 || rows[1][1] != "Alice" || rows[3][2] != "guest" {
		t.Fatalf("unexpected rows: %#v", rows)
	}

	// Early break should stop cleanly.
	count := 0
	for _, err := range pcsv.Records(strings.NewReader(input)) {
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		count++
		if count == 2 {
			break
		}
	}
	if count != 2 {
		t.Fatalf("expected early break at 2, got %d", count)
	}

	// Parse error should yield zero Record + non-nil error.
	var gotErr error
	for _, err := range pcsv.Records(strings.NewReader("a,b\n1,\"unclosed")) {
		if err != nil {
			gotErr = err
		}
	}
	if gotErr == nil {
		t.Fatal("expected parse error from Records")
	}
}

func ExampleRecords() {
	r := strings.NewReader("name;score\nAlice;98\nBob;91\n")
	for rec, err := range pcsv.Records(r, pcsv.WithComma(';')) {
		if err != nil {
			panic(err)
		}
		fmt.Printf("%s: %s\n", rec.Field(0), rec.Field(1))
	}
	// Output:
	// name: score
	// Alice: 98
	// Bob: 91
}
