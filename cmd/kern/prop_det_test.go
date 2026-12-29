package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/testrun"
)

func TestCLIPropAndDetSchedFlags(t *testing.T) {
	dir := writeProjectFiles(t, map[string]string{
		"kern.mod": `{"entry": "main.kern"}`,
		"main.kern": `module main
func main() -> i32 { return 0i32 }
`,
		"main_test.kern": `module main
import "std/prop"

//! prop: cases=30 seed=4
func test_small_limit() {
    g := prop.Gen.new()
    x := g.u64_range(0u64, 200u64)
    if x >= 12u64 { trap() }
}
`,
	})
	t.Chdir(dir)

	// 1. Human mode prints shrunk replay command.
	var out, errb bytes.Buffer
	code := run([]string{"test", "--engine=interp", "--opt=debug", "--human"}, strings.NewReader(""), &out, &errb)
	if code != 1 {
		t.Fatalf("expected exit 1 for failing property, got %d\n%s\n%s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "--replay=c") {
		t.Fatalf("expected human output to include shrunk --replay=c (12 in hex), got:\n%s", out.String())
	}

	// 2. JSON mode includes prop metadata and replay flag works.
	out.Reset()
	errb.Reset()
	code = run([]string{"test", "--engine=interp", "--opt=debug", "--replay=c"}, strings.NewReader(""), &out, &errb)
	if code != 1 {
		t.Fatalf("replay expected exit 1, got %d\n%s", code, out.String())
	}
	var resp struct {
		OK     bool           `json:"ok"`
		Result testrun.Result `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if resp.OK || len(resp.Result.Tests) != 1 || resp.Result.Tests[0].Prop == nil || resp.Result.Tests[0].Prop.Replay != "c" {
		t.Fatalf("unexpected replay JSON result: %+v", resp)
	}

	// 3. Replaying a passing choice (5) passes cleanly!
	out.Reset()
	errb.Reset()
	code = run([]string{"test", "--engine=interp", "--opt=debug", "--replay=5"}, strings.NewReader(""), &out, &errb)
	if code != 0 {
		t.Fatalf("passing replay expected exit 0, got %d\n%s", code, out.String())
	}

	// 4. Invalid flag validation.
	for _, bad := range [][]string{
		{"test", "--seed=notanumber"},
		{"test", "--replay=zzzz"},
		{"test", "--det-runs=0"},
		{"test", "--det-seed=-1"},
	} {
		out.Reset()
		code = run(bad, strings.NewReader(""), &out, &errb)
		if code != 2 || !strings.Contains(out.String(), "CLI_INVALID_FLAGS") {
			t.Fatalf("%v: expected CLI_INVALID_FLAGS (exit 2), got %d: %s", bad, code, out.String())
		}
	}
}
