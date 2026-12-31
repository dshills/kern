package main

import (
	"os"
	"testing"
)

func TestRuntimeInventory(t *testing.T) {
	checked, err := os.ReadFile("../../ir/provided.kern")
	if err != nil {
		t.Fatal(err)
	}
	if string(checked) != inventory() {
		t.Fatal("regenerate with go run ./selfhost/tools/provided > selfhost/ir/provided.kern")
	}
}
