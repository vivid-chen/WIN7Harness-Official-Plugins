package main

import "testing"

func TestParseCSV(t *testing.T) {
	rows, err := parseCSV([]byte("a,b\n1,\"x,y\"\n"), ',')
	if err != nil || len(rows) != 2 || rows[1][1] != "x,y" {
		t.Fatalf("%v %v", err, rows)
	}
}

func TestJSONRowsToTable(t *testing.T) {
	rows, err := jsonRowsToTable([]byte(`[{"a":1,"b":"x"},{"b":"y","c":true}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0][0] != "a" || rows[0][1] != "b" || rows[0][2] != "c" {
		t.Fatalf("%v", rows)
	}
	if rows[1][0] != "1" || rows[1][1] != "x" || rows[2][1] != "y" || rows[2][2] != "true" {
		t.Fatalf("%v", rows)
	}
}

func TestUniqueHeaders(t *testing.T) {
	got := uniqueHeaders([]string{"a", "a", ""})
	if got[0] != "a" || got[1] == "a" || got[2] == "" {
		t.Fatalf("%v", got)
	}
}
