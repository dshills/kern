package resolve

import (
	"strings"
	"testing"
)

func TestControlTransfers(t *testing.T) {
	for _, tc := range []struct{ name, body, site string }{
		{"break", "func f() { break }", "break"},
		{"unreachable continue", "func f() { return; continue }", "continue"},
		{"missing else", "func f(c: bool) -> u8 { if c { return 1 } }", "{ if c { return 1 } }"},
		{"empty loop", "func f() -> u8 { for i in 0usize..1usize { return 1 } }", "{ for i in 0usize..1usize { return 1 } }"},
		{"closure loop boundary", "func run(f: closure()) { f() }\nfunc f() { while true { run(|| { break }) } }", "break"},
		{"closure return", "func run(f: closure() -> u8) {}\nfunc f() { run(|| { }) }", "{ }"},
		{"uninstantiated", "func f[T: Copy](n: T) -> T { }", "{ }"},
		{"nested break", "func f() -> u8 { while true { while true { break }; break } }", "{ while true { while true { break }; break } }"},
		{"destructor", "struct S { v: u64 }\nimpl S { destructor(edit self) { continue } }", "continue"},
		{"method", "struct S { v: u64 }\nimpl S { func get(view self) -> u64 { } }", "{ }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "module app\n" + tc.body + "\n"
			ds := resolveSrc(t, text).Diags
			start := strings.Index(text, tc.site)
			if len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" || ds[0].Span.Start != start || ds[0].Span.End != start+len(tc.site) {
				t.Fatalf("expected control-flow diagnostic on %q, got %+v", tc.site, ds)
			}
		})
	}
}
