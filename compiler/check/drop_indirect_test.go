package check_test

import "testing"

func TestIndirectGenericDropLoans(t *testing.T) {
	const pre = callGlobals + `
struct Owner { v: u8 }
impl Owner { destructor(edit self) { touch() } }
struct Other { v: u8 }
impl Other { destructor(edit self) { other = 2u8 } }
`
	const worker = pre + `func discard[T](x: own T) {}
func hold[U](x: own U) {
    with s := thread.scope() { j := s.spawn(add, n); h := discard[U]; h(x) }
}
`
	const method = pre + `interface Dropper { func run_drop(own self) }
struct Boxed[V] { item: V }
impl Dropper for Boxed[U] { func run_drop(own self) {} }
func run_bound[T: Dropper](t: own T) { t.run_drop() }
`
	for _, tc := range []struct {
		typ, value string
		bad        bool
	}{
		{"Owner", "Owner { v: 0u8 }", true},
		{"Other", "Other { v: 0u8 }", false},
		{"u8", "1u8", false},
	} {
		t.Run("worker/"+tc.typ, func(t *testing.T) {
			body := "with s := thread.scope() { j := s.spawn(hold[" + tc.typ + "], " + tc.value + ") }"
			verifyCall(t, worker+"func main() { "+body+" }\n", tc.bad, len(callGlobals))
		})
		t.Run("method/"+tc.typ, func(t *testing.T) {
			box := "Boxed[" + tc.typ + "]"
			prefix := method + "func main() { run_bound(Boxed[Owner] { item: Owner { v: 0u8 } }); with s := thread.scope() { j := s.spawn(add, n); "
			verifyCall(t, prefix+"h := run_bound["+box+"]; h("+box+" { item: "+tc.value+" }) } }\n", tc.bad, len(prefix))
		})
	}
}
