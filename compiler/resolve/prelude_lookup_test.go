package resolve_test

import "testing"

// The prelude is visible inside a module, but only declarations of that
// module can be selected through its import alias.
func TestQualifiedPrelude(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"value", "func f() { p := time.now_ns }"},
		{"call", "func f() { t := time.now_ns() }"},
		{"type", "func f(v: view[time.Vec[u64]]) {}"},
		{"static call", "func f() { v := time.Vec[u64].new() }"},
		{"static value", "func f() { cb := time.Vec[u64].new }"},
		{"interface", "func f[T: time.Allocator]() {}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := resolveCodes(map[string]string{"main.kern": "module app\nimport \"std/time\"\n" + tc.body})
			if len(ds) != 1 || ds[0] != "NAME_UNRESOLVED" {
				t.Fatalf("want one NAME_UNRESOLVED, got %v", ds)
			}
		})
	}
	ds := resolveCodes(map[string]string{
		"main.kern":    "module app\nimport \"std/time\"\nimport \"lib\"\nfunc f() { a := now_ns(); b := time.nanos(a); v := Vec[u64].new(); w := lib.Vec { N: 1u64 } }",
		"lib/lib.kern": "module lib\nstruct Vec { N: u64 }",
	})
	if len(ds) != 0 {
		t.Fatalf("declared or unqualified names rejected: %v", ds)
	}
}
