package check_test

import "testing"

func TestBoundDestructorGlobals(t *testing.T) {
	const pre = callGlobals + `
interface Clock { func tick(view self) }
struct Local { x: u8 }
impl Clock for Local { func tick(view self) { touch() } }
struct Quiet { x: u8 }
impl Clock for Quiet { func tick(view self) {} }
struct Watch[T: Clock] { item: T }
impl[C: Clock] Watch[C] { destructor(edit self) { self.item.tick() } }
func loud() -> Watch[Local] { return Watch[Local] { item: Local { x: 1u8 } } }
func quiet() -> Watch[Quiet] { return Watch[Quiet] { item: Quiet { x: 1u8 } } }
func discard[T](x: own T) {}
func relay[T](x: own T) { discard(x) }
func through_field() { x := Boxed { item: loud() } }
struct Boxed { item: Watch[Local] }
func both() { a := loud(); b := quiet() }
struct ClockWrapper[T: Clock] { inner: T }
impl[T: Clock] Clock for ClockWrapper[T] { func tick(view self) { self.inner.tick() } }
func nested() -> Watch[ClockWrapper[Local]] {
    return Watch[ClockWrapper[Local]] { item: ClockWrapper[Local] { inner: Local { x: 1u8 } } }
}
func nested_quiet() -> Watch[ClockWrapper[Quiet]] {
    return Watch[ClockWrapper[Quiet]] { item: ClockWrapper[Quiet] { inner: Quiet { x: 1u8 } } }
}
`
	for _, tc := range []struct {
		body string
		bad  bool
	}{
		{"x := loud(); drop(x)", true},
		{"x := quiet(); drop(x)", false},
		{"relay(loud())", true},
		{"relay(quiet())", false},
		{"through_field()", true},
		{"x := loud()", true},
		{"x := nested(); drop(x)", true},
		{"x := nested_quiet(); drop(x)", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			verifyCall(t, pre+"func main() { with s := thread.scope() { j := s.spawn(add, n); "+tc.body+" } }\n", tc.bad, len(pre))
		})
	}
}
