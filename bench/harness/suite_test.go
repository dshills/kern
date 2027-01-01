package main

import (
	"strings"
	"testing"
)

func suiteRows() []*row {
	var rows []*row
	for i, w := range allWorkloads {
		k, c := mkRow(w, "kern", "release", w), mkRow(w, "c", "release", w)
		for j := 0; j < 5; j++ {
			run := runResult{round: j, ops: uint64(i + 1), ns: 100, checksum: uint64(i)}
			k.runs = append(k.runs, run)
			run.ns = 200
			c.runs = append(c.runs, run)
		}
		rows = append(rows, k, c)
	}
	return rows
}

func TestSuiteThroughput(t *testing.T) {
	rows := suiteRows()
	// Opposite swings cancel within rounds, even with runs stored out of order.
	rows[1].runs[2].ns = 400
	rows[3].runs[2].ns = 100
	rows[3].runs[0], rows[3].runs[2] = rows[3].runs[2], rows[3].runs[0]
	rows = append(rows, mkRow(allWorkloads[0], "kern", "debug", ""), mkRow(allWorkloads[0], "kern", "release", "variant"))
	if got := suiteThroughput(rows, 5); !strings.Contains(got, "2.000× (95% CI 2.000–2.000, 5 paired rounds") {
		t.Fatal(got)
	}
	if got := suiteThroughput(rows[1:], 5); got != "" {
		t.Fatal(got)
	}
	if got := suiteThroughput(append(rows, rows[1]), 5); got != "" {
		t.Fatal(got)
	}
}

func TestSuiteRequiresCompletePairs(t *testing.T) {
	for name, change := range map[string]func(*row){
		"checksum":  func(r *row) { r.runs[4].checksum++ },
		"ops":       func(r *row) { r.runs[1].ops++ },
		"time":      func(r *row) { r.runs[3].ns = 0 },
		"duplicate": func(r *row) { r.runs[1].round = 0 },
		"invalid":   func(r *row) { r.runs[2].round = 5 },
		"short":     func(r *row) { r.runs = r.runs[:4] },
		"error":     func(r *row) { r.errs = []string{"failed"} },
		"skipped":   func(r *row) { r.skip = "unavailable"; r.runs = nil },
	} {
		t.Run(name, func(t *testing.T) {
			for _, i := range []int{0, 1} {
				rows := suiteRows()
				change(rows[i])
				if got := suiteThroughput(rows, 5); !strings.Contains(got, "unavailable") {
					t.Fatal(got)
				}
			}
		})
	}
}

func TestSuiteRoundInterval(t *testing.T) {
	rows := suiteRows()
	// All workloads move together. The five round ratios are 1,2,2,2,4.
	// Their log standard error is log(2)/sqrt(10), with four degrees of freedom.
	for _, r := range rows {
		if r.lang == "c" {
			r.runs[0].ns = 100
			r.runs[4].ns = 400
		}
	}
	if got := suiteThroughput(rows, 5); !strings.Contains(got, "2.000× (95% CI 1.088–3.675, 5 paired rounds") {
		t.Fatal(got)
	}
}
