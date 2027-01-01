package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Check only. Running a conflicting worker would introduce a race.
func TestSelfhostForwardOutputDrop(t *testing.T) {
	const pre = `module demo
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func set(x: edit[u8]) { x = 1u8 }
struct Owner { v: u8 }
impl Owner { destructor(edit self) { n = 2u8 } }
struct Pair[T] { first: T; second: u8 }
func make_owner() -> Owner { return Owner { v: 0u8 } }
func fill(o: out Pair[Owner]) { o = Pair[Owner] { first: make_owner(), second: 0u8 } }
func fill_borrow(o: out Pair[Owner], x: edit[u8]) { fill(out o) }
func forward(o: out Pair[Owner], b: bool) {
`
	for _, tc := range []struct {
		name, body string
		conflict   bool
	}{
		{"worker", "o.first = make_owner(); with s := thread.scope() { j := s.spawn(set, n); fill(out o) }", true},
		{"conditional", "if b { o.first = make_owner() }; with s := thread.scope() { j := s.spawn(set, n); fill(out o) }", true},
		{"conditional_whole", "if b { fill(out o) }; with s := thread.scope() { j := s.spawn(set, n); fill(out o) }", true},
		{"later_argument", "o.first = make_owner(); fill_borrow(out o, n)", true},
		{"unrelated", "o.first = make_owner(); with s := thread.scope() { j := s.spawn(set, other); fill(out o) }", false},
		{"empty", "with s := thread.scope() { j := s.spawn(set, n); fill(out o) }", false},
		{"plain_field", "o.second = 1u8; with s := thread.scope() { j := s.spawn(set, n); fill(out o) }", false},
		{"joined", "o.first = make_owner(); with s := thread.scope() { j := s.spawn(set, n) }; fill(out o)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, write, run := selfhostJSONProject(t)
			write("main.kern", pre+tc.body+"\n}\nfunc main() {}\n")
			status := 0
			if tc.conflict {
				status = 2
			}
			for _, opt := range []string{"debug", "release"} {
				ds := run(status, &diag.CheckResult{}, "check", "--opt="+opt, "main.kern")
				if !tc.conflict && len(ds) != 0 || tc.conflict && (len(ds) != 1 || ds[0].Code != "ACC_CONFLICT") {
					t.Fatalf("%s: %+v", opt, ds)
				}
			}
		})
	}
}
