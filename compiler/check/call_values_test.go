package check_test

import "testing"

// A call through a returned function can use any function of that type
// named as a value, even one nested inside a closure. A direct call and
// the direct target of spawn do not add a function to that set.
func TestCalleeGlobalValueDiscovery(t *testing.T) {
	const base = `module t
thread_local n: u8 = 0u8
func edit_n(v: edit[u8]) { v = 1u8 }
func touch() { n = 1u8 }
func pure() {}
func generic[T]() { touch() }
struct Handler { x: u8 }
impl Handler { func call() { touch() } }
func pick() -> func() { return pure }
func relay(f: func()) -> func() { return f }
func run(f: closure()) { f() }
func main() {
    with s := thread.scope() { j := s.spawn(edit_n, n); h := pick(); h() }
}
`
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"touch()", false},
		{"h := generic[u8]", true},
		{"h := Handler.call", true},
		{"with s := thread.scope() { k := s.spawn(generic[u8]) }", false},
		{"with s := thread.scope() { k := s.spawn(Handler.call) }", false},
		{"with s := thread.scope() { k := s.spawn(touch) }", false},
		{"with s := thread.scope() { k := s.spawn((touch)) }", false},
		{"with s := thread.scope() { k := s.spawn(relay(touch)) }", true},
		{"run(|| { run(|| { h := touch }) })", true},
	} {
		t.Run(tc.body, func(t *testing.T) { verifyCall(t, base+"func mentions() { "+tc.body+" }\n", tc.conflict, 0) })
	}
}
