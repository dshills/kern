package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/interp"
)

func TestBenchComparison(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("data", []byte("ok\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if benchCommand([]string{"--runs=2", "--input=data", "--", "cat", "--vs", "cat", "data"}, &stdout) != 0 {
		t.Fatal(stdout.String())
	}
	var report struct {
		Rows []benchRow `json:"rows"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil || len(report.Rows) != 2 {
		t.Fatal(stdout.String())
	}
	for _, row := range report.Rows {
		if len(row.Samples) != 2 || row.Median != (row.Samples[0]+row.Samples[1])/2 {
			t.Fatal(row)
		}
	}
	for _, args := range [][]string{{}, {"--"}, {"--runs=0", "--", "true"}, {"--", "false"}, {"--", "cat", "--vs"}, {"--", "printf", "a", "--vs", "printf", "b"}} {
		stdout.Reset()
		if benchCommand(args, &stdout) != 2 {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestProfileAndVirtualTime(t *testing.T) {
	t.Chdir(t.TempDir())
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("app.kern", `module m
func inc(n: u64) -> u64 { return n + 1u64 }
func main() -> i32 { print_u64(inc(inc(40u64))); return 0i32 }
`)
	var out, errbuf bytes.Buffer
	if run([]string{"profile", "app.kern"}, strings.NewReader(""), &out, &errbuf) != 0 || out.String() != "42" {
		t.Fatal(out.String(), errbuf.String())
	}
	var rows []interp.FunctionProfile
	if err := json.Unmarshal(errbuf.Bytes(), &rows); err != nil || len(rows) != 2 || rows[0].Name != "m.inc" || rows[0].Calls != 2 || rows[0].Blocks < 2 {
		t.Fatal(errbuf.String())
	}
	write("clock_test.kern", `module m
import "std/time"
func test_first() {
    expect(now_ns() == 17u64)
    time.sleep(time.seconds(2u64))
    expect(time.wall_nanos() == 2000000017u64)
}
func test_second() { expect(time.wall_nanos() == 17u64) }
//! prop: cases=3 seed=42
func test_cases(x: u64) {
    expect(now_ns() == 17u64)
    time.sleep(time.nanos(1u64))
    expect(now_ns() == 18u64)
}
`)
	if code, r, _ := runWith(t, []string{"test", "--clock-ns=17", "--timeout=1", "clock_test.kern"}, ""); code != 0 {
		t.Fatalf("%d %+v", code, r)
	}
	for _, args := range [][]string{{"--engine=native", "--clock-ns=0"}, {"--clock-ns=-1"}, {"--clock-ns=0", "--clock-ns=1"}} {
		if code, _, _ := runWith(t, append([]string{"test"}, args...), ""); code != 2 {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestFiniteInterlock(t *testing.T) {
	t.Chdir("../../examples/property_lab")
	if code, result, _ := runWith(t, []string{"test", "--run=^lab\\.test_interlock$"}, ""); code != 0 {
		t.Fatalf("%d %+v", code, result)
	}
}
