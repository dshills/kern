package main

import "testing"

func TestVerifyResults(t *testing.T) {
	const sum = "checksum=12"
	built := measurement{lang: "kern", mode: "release", checksum: sum}
	rows := []measurement{{lang: "kern", mode: "check"}, built, {lang: "rattle", mode: "debug", checksum: sum}}
	if got, err := verifyResults(rows); err != nil || got != sum {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, tc := range []struct {
		name string
		rows []measurement
	}{
		{"skipped", nil},
		{"check only", rows[:1]},
		{"failed build", []measurement{built, {lang: "rattle", mode: "release", err: "failed"}}},
		{"failed check", []measurement{built, {lang: "blood", mode: "check", err: "failed"}}},
		{"missing", []measurement{built, {lang: "rattle", mode: "release"}}},
		{"mismatch", []measurement{built, {lang: "rattle", mode: "release", checksum: "checksum=1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := verifyResults(tc.rows); err == nil || got != "" {
				t.Fatalf("expected failure without a checksum, got %q, %v", got, err)
			}
		})
	}
}
