package check_test

import "testing"

func TestWorkerPaths(t *testing.T) {
	const prefix = `module m
func read(x: view[u8]) {}
func write(x: edit[u8]) { x = 1 }
func copyFirst(value: u8, target: edit[u8]) { target = value }
func takeFirst(target: edit[u8], value: u8) { target = value }
func project(x: edit[u8]) -> edit[u8] { return x }
func f(c: bool, opt: Option[u8]) {
    a := zero[[2]u8]()
    with s := thread.scope() {
`
	// Use the same roots in the passing and failing variants. Moving an
	// access earlier or changing just one exit changes the answer.
	for _, tc := range []struct{ name, good, bad string }{
		{"argument order",
			"j := s.spawn(copyFirst, a[0usize], a[0usize])",
			"j := s.spawn(takeFirst, a[0usize], a[0usize])"},
		{"match arms",
			"match opt { Some(v) => { j := s.spawn(write, a[0usize]) }; None => a[0usize] = 1 }",
			"match opt { Some(v) => { j := s.spawn(write, a[0usize]) }; None => {} }; a[0usize] = 1"},
		{"projection survives continue",
			"while c { with t := thread.scope() { with v := project(a[0usize]) { j := t.spawn(write, v); continue } } }",
			"while c { with v := project(a[0usize]) { j := s.spawn(write, v); continue } }"},
		{"stored projection",
			"with v := project(a[0usize]) { j := s.spawn(write, v) }; a[1usize] = 2",
			"with v := project(a[0usize]) { j := s.spawn(write, v) }; a[0usize] = 2"},
		{"nested loop",
			"while c { while c { a[1usize] = 2 }; j := s.spawn(read, a[0usize]) }",
			"while c { while c { a[0usize] = 2 }; j := s.spawn(read, a[0usize]) }"},
		{"reaching break",
			"while c { if c { j := s.spawn(write, a[0usize]); return }; break }; a[0usize] = 1",
			"while c { if c { j := s.spawn(write, a[0usize]); break }; return }; a[0usize] = 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const suffix = "\n    }\n}\n"
			if ds := checkProgram(t, prefix+tc.good+suffix); len(ds) != 0 {
				t.Fatalf("valid path: %s", diagSummary(ds))
			}
			if ds := checkProgram(t, prefix+tc.bad+suffix); len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" {
				t.Fatalf("expected one conflict: %s", diagSummary(ds))
			}
		})
	}
}
