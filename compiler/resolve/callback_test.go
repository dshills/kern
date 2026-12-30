package resolve_test

import "testing"

func TestReleaseAccessorAsCallback(t *testing.T) {
	const plain = `module demo
func finish(x: edit[u64]) { x = x + 1u64 }
func open(x: edit[u64]) -> edit[u64] release finish { return x }
`
	for name, src := range map[string]string{
		"plain":  plain + "func f() { cb := open }",
		"passed": plain + "func run(cb: func(edit[u64]) -> edit[u64]) {}\nfunc f() { run(open) }",
		"static": plain + `struct Access {}
impl Access { func start(x: edit[u64]) -> edit[u64] release finish { return x } }
func f() { cb := Access.start }`,
		"generic": `module demo
func finish[T: Copy](x: edit[T]) {}
func open[T: Copy](x: edit[T]) -> edit[T] release finish { return x }
func f() { cb := open[u64] }`,
	} {
		t.Run(name, func(t *testing.T) {
			codes := resolveCodes(map[string]string{"demo.kern": src})
			if len(codes) != 1 || codes[0] != "TYPE_MISMATCH" {
				t.Fatalf("expected TYPE_MISMATCH, got %v", codes)
			}
		})
	}
	src := plain + "func f() { x := 1u64; with v := open(x) { v = 2u64 } }"
	if codes := resolveCodes(map[string]string{"demo.kern": src}); len(codes) != 0 {
		t.Fatalf("direct call: %v", codes)
	}
}
