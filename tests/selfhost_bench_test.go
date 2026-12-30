package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSelfhostBench(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	bin := frontBinary(t)
	check := func(runs int, output []byte, flags []string, programs ...[]string) {
		t.Helper()
		args := append([]string{"bench"}, flags...)
		for i, program := range programs {
			if i == 0 {
				args = append(args, "--")
			} else {
				args = append(args, "--vs")
			}
			args = append(args, program...)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KERN_ROOT=", "KERN_ALLOC_REPORT=0")
		cmd.Stdin = strings.NewReader("must not inherit stdin")
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v %.400s", args, err, data)
		}
		var result struct {
			Rows []struct {
				Command []string
				Samples []int64 `json:"samples_ns"`
				Median  int64   `json:"median_ns"`
			}
			Digest string `json:"stdout_sha256"`
		}
		if err := json.Unmarshal(data, &result); err != nil || len(result.Rows) != len(programs) || result.Digest != fmt.Sprintf("%x", sha256.Sum256(output)) {
			t.Fatalf("report: %v %.500s", err, data)
		}
		for i, row := range result.Rows {
			if !slices.Equal(row.Command, programs[i]) || len(row.Samples) != runs {
				t.Fatalf("row: %+v", row)
			}
			slices.Sort(row.Samples)
			if row.Samples[0] <= 0 || row.Median != (row.Samples[(runs-1)/2]+row.Samples[runs/2])/2 {
				t.Fatalf("median: %+v", row)
			}
		}
	}
	check(10, nil, nil, []string{"cat"})
	payload := bytes.Repeat([]byte{0, 255, 10, 1, 127}, 65547)
	write("in put=data", string(payload))
	program := func(id string) []string {
		return []string{"sh", "-c", `test -f /dev/fd/0 || exit 7; printf %s "$1" >> order; echo noisy >&2; cat`, "example", id, "a \"quote\"\n", ""}
	}
	check(3, payload, []string{"--runs=+3", "--input=in put=data"}, program("a"), program("b"))
	if order, err := os.ReadFile(filepath.Join(dir, "order")); err != nil || string(order) != "abbaabba" {
		t.Fatalf("warmup and three measured rounds: %q %v", order, err)
	}
	for _, n := range []int{1, 55, 56, 63, 64, 65, 128, 32769} {
		write("data", string(payload[:n]))
		check(2, payload[:n], []string{"--runs=2", "--input=data"}, []string{"cat"}, []string{"cat", "data"})
	}
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"usage", nil}, {"usage", []string{"--"}}, {"usage", []string{"--", ""}},
		{"usage", []string{"--", "true", "--vs"}}, {"usage", []string{"--", "--vs", "true"}},
		{"usage", []string{"--input=", "--", "true"}}, {"usage", []string{"--other=1", "--", "true"}},
		{"1 to 1000", []string{"--runs=0", "--", "true"}}, {"1 to 1000", []string{"--runs=1001", "--", "true"}},
		{"1 to 1000", []string{"--runs=18446744073709551616", "--", "true"}},
		{"cannot open input", []string{"--input=absent", "--", "cat"}},
		{"executable not found", []string{"--", "./absent"}},
		{"exit status 7", []string{"--", "sh", "-c", "exit 7"}},
		{"signal", []string{"--", "sh", "-c", "kill -TERM $$"}},
		{"stdout differs", []string{"--", "printf", "a", "--vs", "printf", "b"}},
		{"stdout differs", []string{"--", "sh", "-c", "echo x >> log; cat log"}},
		{"stdout still open", []string{"--", "sh", "-c", "sleep 2 &"}},
	} {
		ds := run(2, nil, append([]string{"bench"}, tc.args...)...)
		if len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" || !strings.Contains(ds[0].Message, tc.want) {
			t.Fatalf("%q: %+v", tc.args, ds)
		}
	}
}
