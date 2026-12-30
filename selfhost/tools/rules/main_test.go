package main

import (
	"bytes"
	"os"
	"testing"
)

func TestRuleTable(t *testing.T) {
	checked, err := os.ReadFile("../../resolve/rules.kern")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	generate(&buf)
	if !bytes.Equal(buf.Bytes(), checked) {
		t.Fatal("regenerate selfhost/resolve/rules.kern with go run ./selfhost/tools/rules")
	}
}
