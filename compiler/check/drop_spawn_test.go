package check_test

import "testing"

func TestCalleeGlobalDestructorValues(t *testing.T) {
	const pre = callGlobals + `
struct Owner { v: u8 }
impl Owner { destructor(edit self) { touch() } }
func make_owner() -> Owner { return Owner { v: 0u8 } }
func hold[T](x: own T) { with s := thread.scope() { j := s.spawn(add, n); drop(x) } }
func discard_open[T](x: own T) { drop(x) }
`
	for _, tc := range []struct {
		body string
		bad  bool
	}{
		{"h := hold[Owner]; h(make_owner())", true},
		{"run(|| { h := hold[Owner]; h(make_owner()) })", true},
		{"h := hold[u8]; h(1u8)", false},
		{"with s := thread.scope() { j := s.spawn(add, n); h := discard_open[Owner]; h(make_owner()) }", true},
		{"with s := thread.scope() { j := s.spawn(add, other); h := discard_open[Owner]; h(make_owner()) }", false},
		{"with s := thread.scope() { j := s.spawn(hold[Owner], make_owner()) }", true},
		{"with s := thread.scope() { j := s.spawn((hold[Owner]), make_owner()) }", true},
	} {
		t.Run(tc.body, func(t *testing.T) { verifyCall(t, pre+"func main() { "+tc.body+" }\n", tc.bad, len(callGlobals)) })
	}
}
