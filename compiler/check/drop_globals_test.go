package check_test

import "testing"

func TestDestructorGlobals(t *testing.T) {
	const pre = callGlobals + `
struct Owner { v: u8 }
impl Owner { destructor(edit self) { touch() } }
struct Container { item: Owner }
func make_owner() -> Owner { return Owner { v: 0u8 } }
func implicit() { x := make_owner() }
func discard(x: own Owner) {}
func inspect(x: view[Owner]) {}
func consume[T](x: own T) {}
func relay_drop[T](x: own T) { consume(x) }
func identity[T](x: own T) -> T { return x }
union MaybeOwner { Empty; Full(Owner) }
union ErrKind { Bad }
func fail_idx() -> Result[usize, ErrKind] { return Err(ErrKind.Bad) }
func keep(x: own Owner, index: usize) -> Owner { return x }
func paired(x: edit[u8], y: own Owner) {}
`
	for _, tc := range []struct {
		body string
		bad  bool
	}{
		{"x := make_owner(); drop(x)", true},
		{"x := make_owner()", true},
		{"with x := make_owner() { pure() }", true},
		{"while true { x := make_owner(); break }", true},
		{"x := [make_owner()]", true},
		{"v := make_owner().v", true},
		{"size := len([make_owner()])", true},
		{"match MaybeOwner.Full(make_owner()) { _ => {} }", true},
		{"b := Box[Owner].new(make_owner())", true},
		{"for o in [make_owner()] { inspect(o) }", true},
		{"x := Container { item: make_owner() }", true},
		{"implicit()", true},
		{"job := s.spawn(discard, make_owner())", true},
		{"consume(make_owner())", true},
		{"relay_drop(make_owner())", true},
		{"consume(2u8)", false},
		{"make_owner()", true},
		{"discard(make_owner())", true},
		{"x := make_owner(); return", true},
		{"pure()", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			verifyCall(t, pre+"func main() { with s := thread.scope() { j := s.spawn(add, n); "+tc.body+" } }", tc.bad, len(pre))
		})
	}
	verifyCall(t, pre+"func main() { with s := thread.scope() { j := s.spawn(paired, n, make_owner()) } }", false, len(pre))
	verifyCall(t, pre+"func main() { var x: Owner; with s := thread.scope() { j := s.spawn(add, n); x = identity(make_owner()) } }", false, len(pre))
	verifyCall(t, pre+"func hold[T](x: own T) { with s := thread.scope() { j := s.spawn(add, n); drop(x) } }\nfunc main() { hold(make_owner()) }", true, len(pre))
	verifyCall(t, pre+"func main() { x := make_owner(); with s := thread.scope() { j := s.spawn(add, n); x = make_owner() } }", true, len(pre))
	verifyCall(t, pre+"func main() { x := make_owner(); with s := thread.scope() { j := s.spawn(add, n); inspect(x) } }", false, len(pre))
	verifyCall(t, pre+"func main() { x := make_owner(); with s := thread.scope() { j := s.spawn(add, n); return } }", false, len(pre))
	verifyCall(t, pre+"func main() { v := Vec[Owner].new(); v.push(make_owner()); with s := thread.scope() { j := s.spawn(add, n); v.clear() } }", true, len(pre))
	for _, expr := range []string{"keep(make_owner(), fail_idx()?)", "replace(xs[fail_idx()?], make_owner())"} {
		verifyCall(t, pre+"func f() -> Result[Owner, ErrKind] { xs := [make_owner()]; with s := thread.scope() { j := s.spawn(add, n); return Ok("+expr+") } }\nfunc main() { r := f() }", true, len(pre))
	}
	verifyCall(t, pre+"func f() -> Result[Box[Owner], AllocErr] { with s := thread.scope() { j := s.spawn(add, n); return Box[Owner].try_new(make_owner()) } }\nfunc main() { r := f() }", true, len(pre))
	verifyCall(t, pre+"func f() -> Box[Owner] { with s := thread.scope() { j := s.spawn(add, n); return Box[Owner].new(make_owner()) } }\nfunc main() { r := f() }", false, len(pre))
}
