package pcsv_test

import (
	"fmt"
	"io"
	"strings"

	"github.com/gatewaytofredom/pcsv"
)

func ExampleReader_Scan() {
	r := pcsv.NewReader(strings.NewReader("id,name,role\n1,Alice,admin\n2,\"Bob, Jr.\",user\n"))
	for r.Scan() {
		rec := r.Record()
		fmt.Printf("%s | %s | %s\n", rec.Field(0), rec.Field(1), rec.Field(2))
	}
	if err := r.Err(); err != nil {
		panic(err)
	}
	// Output:
	// id | name | role
	// 1 | Alice | admin
	// 2 | Bob, Jr. | user
}

func ExampleReader_ForEach() {
	data := []byte("city,temp\nAustin,78\n\"San Jose\",66\n")
	r := pcsv.NewBytesReader(data)
	err := r.ForEach(func(rec pcsv.Record) error {
		fmt.Printf("%s=%s\n", rec.Field(0), rec.Field(1))
		return nil
	})
	if err != nil {
		panic(err)
	}
	// Output:
	// city=temp
	// Austin=78
	// San Jose=66
}

func ExampleReader_Read() {
	r := pcsv.NewReader(strings.NewReader("# header comment\na;\"b\"\"c\";d\n"),
		pcsv.WithComma(';'),
		pcsv.WithComment('#'),
	)
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		fmt.Println(rec)
	}
	// Output:
	// [a b"c d]
}
