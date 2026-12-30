package main

import (
	"os"
	"strings"
	"testing"
)

func TestExecutableEntry(t *testing.T) {
	root := inProject(t, map[string]string{"kern.mod": `{"entry":"main.kern"}`, "previous": "untouched"})
	session := devSession{cwd: root, devOptions: devOptions{json: true, stdio: true}}
	for _, tc := range []struct{ name, src, code string }{
		{"missing", "func helper() {}", "CLI_INVALID_FLAGS"},
		{"generic", "func main[T: Copy]() {}", "TYPE_MISMATCH"},
		{"parameter", "func main(x: i32) {}", "TYPE_MISMATCH"},
		{"bool", "func main() -> bool { return true }", "TYPE_MISMATCH"},
		{"foreign", `extern "C" func main() -> i32`, "TYPE_MISMATCH"},
		{"implicit parameter", "interface Clock { func read(view self) -> u64 }\ncapability clock: Clock\nfunc main() needs { clock } { print_u64(clock.read()) }", "TYPE_MISMATCH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "module demo\n" + tc.src + "\n"
			devWrite(t, "main.kern", src)
			if code, out, log := invoke(t, "", "check"); code != 0 {
				t.Fatalf("check must allow library code: %d %s %s", code, out, log)
			}
			for _, args := range [][]string{{"build", "-o", "previous"}, {"run"}} {
				code, out, log := invoke(t, "", args...)
				if code != 2 || log != "" {
					t.Fatalf("%v: exit %d, %q %q", args, code, out, log)
				}
				ds := response(t, out).Diagnostics
				if len(ds) != 1 || string(ds[0].Code) != tc.code {
					t.Fatalf("%v: %v", args, ds)
				}
				if tc.code == "TYPE_MISMATCH" && (ds[0].Span.Start != strings.LastIndex(src[:len(src)-1], "\n")+1 || ds[0].Span.End != len(src)-1) {
					t.Fatalf("wrong declaration span: %v", ds)
				}
			}
			if r := devRequest(t, &session, "run", 2); len(r.Diagnostics) != 1 || string(r.Diagnostics[0].Code) != tc.code {
				t.Fatal(r)
			}
			if got, err := os.ReadFile("previous"); err != nil || string(got) != "untouched" {
				t.Fatalf("failed build replaced previous output: %q %v", got, err)
			}
		})
	}
	devWrite(t, "main.kern", "module demo\nfunc main() -> u64 { return 0u64 }\n")
	devRequest(t, &session, "run", 0)
}
