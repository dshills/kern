package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSuppliedCompiler(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "compiler with spaces")
	if _, err := describeCompiler(root, path); err == nil {
		t.Fatal("missing compiler accepted")
	}
	script := []byte("#!/bin/sh\ntest \"$1\" = --version || exit 1\necho 'kern custom'\n")
	if err := os.WriteFile(path, script, 0700); err != nil {
		t.Fatal(err)
	}
	label, err := describeCompiler(root, path)
	if err != nil {
		t.Fatal(err)
	}
	report := writeReport(root, toolchain{kernDriver: label}, nil, nil, 5, "", "")
	if !strings.Contains(report, fmt.Sprintf("kern custom (SHA-256 %x)", sha256.Sum256(script))) ||
		strings.Contains(report, "go build ./cmd/kern") {
		t.Fatalf("incorrect compiler provenance: %s", report)
	}
}
