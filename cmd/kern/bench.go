package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

type benchRow struct {
	Command []string `json:"command"`
	Samples []int64  `json:"samples_ns"`
	Median  int64    `json:"median_ns"`
}

func benchCommand(args []string, out io.Writer) int {
	const usage = "usage: kern bench [--runs=N] [--input=FILE] -- PROGRAM [ARGS] [--vs PROGRAM [ARGS]]"
	runs, input := 10, ""
	sep := slices.Index(args, "--")
	if sep < 0 {
		return fail(out, "CLI_INVALID_FLAGS", usage)
	}
	for _, arg := range args[:sep] {
		k, v, ok := strings.Cut(arg, "=")
		if !ok || v == "" {
			return fail(out, "CLI_INVALID_FLAGS", usage)
		}
		switch k {
		case "--runs":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000 {
				return fail(out, "CLI_INVALID_FLAGS", "--runs must be 1 to 1000")
			}
			runs = n
		case "--input":
			input = v
		default:
			return fail(out, "CLI_INVALID_FLAGS", usage)
		}
	}
	args = args[sep+1:]
	rows := []benchRow{{Command: args}}
	if i := slices.Index(args, "--vs"); i >= 0 {
		rows = []benchRow{{Command: args[:i]}, {Command: args[i+1:]}}
	}
	for _, row := range rows {
		if len(row.Command) == 0 || row.Command[0] == "" {
			return fail(out, "CLI_INVALID_FLAGS", usage)
		}
	}
	var digest string
	// Warm both programs once. Reverse order each round to reduce order bias.
	for round := -1; round < runs; round++ {
		for j := range rows {
			row := &rows[(j+round+1)%len(rows)]
			ns, sum, err := benchOnce(row.Command, input)
			if err != nil {
				return fail(out, "CLI_INVALID_FLAGS", "benchmark failed for %q: %v", row.Command[0], err)
			}
			if digest != "" && digest != sum {
				return fail(out, "CLI_INVALID_FLAGS", "stdout differs across programs or runs, refusing to compare")
			}
			digest = sum
			if round >= 0 {
				row.Samples = append(row.Samples, ns)
			}
		}
	}
	for i, row := range rows {
		samples := slices.Clone(row.Samples)
		slices.Sort(samples)
		rows[i].Median = (samples[(runs-1)/2] + samples[runs/2]) / 2
	}
	_ = json.NewEncoder(out).Encode(struct {
		Rows   []benchRow `json:"rows"`
		Output string     `json:"stdout_sha256"`
	}{rows, digest})
	return 0
}

func benchOnce(args []string, input string) (int64, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.WaitDelay = time.Second
	if input != "" {
		f, err := os.Open(input)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = f.Close() }()
		cmd.Stdin = f
	}
	h := sha256.New()
	cmd.Stdout = h
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	return elapsed.Nanoseconds(), fmt.Sprintf("%x", h.Sum(nil)), err
}
