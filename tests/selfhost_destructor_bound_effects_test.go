package tests

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Regression tests for destructor bound effects collected after drop calls
// converge (while self.effects is intact, before link_effects replaces it).
// Covers three bound-effect paths:
//  1. Concrete parameterized type on a destructor bound whose impl drops its
//     own pattern parameter (bound_targets -> argument_drops).
//  2. Open type parameter on a destructor bound reaching a generic impl that
//     drops its own pattern parameter (bound_targets -> implementations).
//  3. Directly constructed generic destructor types with no generic caller,
//     binding impl pattern parameters through destructor bounds
//     (type_binds -> list_bound_binds).
func TestSelfhostDestructorBoundEffects(t *testing.T) {
	const pre = `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func set(x: edit[u8]) { x = 1u8 }
struct Owner nocopy { v: u8 }
impl Owner { destructor(edit self) { touch() } }
struct Other nocopy { v: u8 }
impl Other { destructor(edit self) { other = 2u8 } }
interface Make { func make() -> Self }
impl Make for Owner { func make() -> Owner { return Owner { v: 1u8 } } }
impl Make for Other { func make() -> Other { return Other { v: 1u8 } } }
interface Run { func run(view self) }
struct Phantom[U: Make] { tag: u8 }
impl[U: Make] Run for Phantom[U] { func run(view self) { v := U.make(); drop(v) } }
struct Wrap[R: Run] { inner: R }
impl[R: Run] Run for Wrap[R] { func run(view self) { self.inner.run() } }
struct Watch[C: Run] nocopy { c: C }
impl[C: Run] Watch[C] { destructor(edit self) { self.c.run() } }
func hold[T](x: own T) { with s := thread.scope() { j := s.spawn(set, n); drop(x) } }
func relay[C: Run](w: own Watch[C]) { hold(w) }
`
	holdStart := strings.Index(pre, "func hold[T]")
	// Keep checking the concrete drop beyond the usual eight bound steps.
	deep := func(owner string) string {
		typ := "Phantom[" + owner + "]"
		value := typ + " { tag: 0u8 }"
		for i := 0; i < 9; i++ {
			typ = "Wrap[" + typ + "]"
			value = typ + " { inner: " + value + " }"
		}
		return "relay(Watch[" + typ + "] { c: " + value + " })"
	}

	extra, wide := wideBoundRelay()

	for _, tc := range []struct {
		name, mainBody, extraDefs string
		conflict                  bool
	}{
		{
			name: "wide_relay/last_owner", mainBody: wide, extraDefs: extra, conflict: true,
		},
		{
			name: "deep_relay/owner", mainBody: deep("Owner"), conflict: true,
		},
		{
			name: "deep_relay/other", mainBody: deep("Other"), conflict: false,
		},
		{
			name:     "concrete_bound_arg_drop/owner",
			mainBody: "hold(Watch[Phantom[Owner]] { c: Phantom[Owner] { tag: 0u8 } })",
			conflict: true,
		},
		{
			name:     "concrete_bound_arg_drop/other",
			mainBody: "hold(Watch[Phantom[Other]] { c: Phantom[Other] { tag: 0u8 } })",
			conflict: false,
		},
		{
			name:     "concrete_bound_nested_wrap/owner",
			mainBody: "hold(Watch[Wrap[Phantom[Owner]]] { c: Wrap[Phantom[Owner]] { inner: Phantom[Owner] { tag: 0u8 } } })",
			conflict: true,
		},
		{
			name:     "concrete_bound_nested_wrap/other",
			mainBody: "hold(Watch[Wrap[Phantom[Other]]] { c: Wrap[Phantom[Other]] { inner: Phantom[Other] { tag: 0u8 } } })",
			conflict: false,
		},
		{
			name:     "concrete_bound_spawn/owner",
			mainBody: "with s := thread.scope() { j := s.spawn(hold[Watch[Phantom[Owner]]], Watch[Phantom[Owner]] { c: Phantom[Owner] { tag: 0u8 } }) }",
			conflict: true,
		},
		{
			name:     "open_param_bound_impl_drop/owner",
			mainBody: "relay(Watch[Phantom[Owner]] { c: Phantom[Owner] { tag: 0u8 } })",
			conflict: true,
		},
		{
			name:     "open_param_bound_impl_drop/other",
			mainBody: "relay(Watch[Phantom[Other]] { c: Phantom[Other] { tag: 0u8 } })",
			conflict: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			write("main.kern", pre+tc.extraDefs+"func main() { "+tc.mainBody+" }\n")
			edit := func(body string) { write("leaf.kern", "module app\nfunc touch() { "+body+" }\n") }
			args := []string{"main.kern", "leaf.kern"}
			edit("")
			dev := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
			for _, step := range []struct {
				name, body string
				touchesN   bool
			}{
				{"quiet", "", false},
				{"n", "n = 1u8", true},
				{"other", "other = 1u8", false},
				{"n_again", "n = 2u8", true},
				{"quiet_again", "", false},
			} {
				edit(step.body)
				checkDropLoan(t, step.name, tc.conflict && step.touchesN, "main.kern", holdStart, dev, clean, args...)
			}
		})
	}
}

func wideBoundRelay() (string, string) {
	// Use distinct impl patterns to fill the bound cache. The only
	// potential conflict is in the last argument, after it fills.
	const width = 34
	var wrappers strings.Builder
	var params, names, fields, calls, types, values []string
	for i := range width {
		fmt.Fprintf(&wrappers, "struct W%d[R: Run] { inner: R }\nimpl[R: Run] Run for W%d[R] { func run(view self) { self.inner.run() } }\n", i, i)
		params = append(params, fmt.Sprintf("R%d: Run", i))
		names = append(names, fmt.Sprintf("R%d", i))
		fields = append(fields, fmt.Sprintf("v%d: R%d", i, i))
		calls = append(calls, fmt.Sprintf("self.v%d.run()", i))
		arg := "Phantom[Other]"
		if i == width-1 {
			arg = "Phantom[Owner]"
		}
		typ := fmt.Sprintf("W%d[%s]", i, arg)
		types = append(types, typ)
		values = append(values, fmt.Sprintf("v%d: %s { inner: %s { tag: 0u8 } }", i, typ, arg))
	}
	bounds := strings.Join(params, ", ")
	fmt.Fprintf(&wrappers, "struct Group[%s] { %s }\nimpl[%s] Run for Group[%s] { func run(view self) { %s } }\n", bounds, strings.Join(fields, "; "), bounds, strings.Join(names, ", "), strings.Join(calls, "; "))
	group := "Group[" + strings.Join(types, ", ") + "]"
	return wrappers.String(), "relay(Watch[" + group + "] { c: " + group + " { " + strings.Join(values, ", ") + " } })"
}

// Directly constructed generic destructor types with no generic function
// caller must still bind their bound implementation's pattern parameters.
func TestSelfhostDestructorBoundDirectConstructor(t *testing.T) {
	const defs = `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func set(x: edit[u8]) { x = 1u8 }
struct Owner nocopy { v: u8 }
impl Owner { destructor(edit self) { n = 1u8 } }
struct Other nocopy { v: u8 }
impl Other { destructor(edit self) { other = 2u8 } }
interface Make { func make() -> Self }
impl Make for Owner { func make() -> Owner { return Owner { v: 1u8 } } }
impl Make for Other { func make() -> Other { return Other { v: 1u8 } } }
interface Run { func run(view self) }
struct Phantom[U: Make] { tag: u8 }
impl[U: Make] Run for Phantom[U] {
    func run(view self) {
        with s := thread.scope() { j := s.spawn(set, n); v := U.make(); drop(v) }
    }
}
struct Watch[C: Run] nocopy { c: C }
impl[C: Run] Watch[C] { destructor(edit self) { self.c.run() } }
struct Outer[T] nocopy { item: Option[T] }
impl[T] Outer[T] {
    destructor(edit self) {
        match take(self.item) { Some(x) => drop(x); None => {} }
    }
}
`
	runStart := strings.Index(defs, "impl[U: Make] Run for Phantom[U]")

	dir, write, clean := selfhostJSONProject(t)
	write("defs.kern", defs)
	editMain := func(body string) { write("main.kern", "module app\nfunc main() { "+body+" }\n") }
	args := []string{"defs.kern", "main.kern"}
	editMain("w := Watch[Phantom[Other]] { c: Phantom[Other] { tag: 0u8 } }; drop(w)")
	dev := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)

	for _, step := range []struct {
		name, body string
		conflict   bool
	}{
		{"direct_other", "w := Watch[Phantom[Other]] { c: Phantom[Other] { tag: 0u8 } }; drop(w)", false},
		{"direct_owner", "w := Watch[Phantom[Owner]] { c: Phantom[Owner] { tag: 0u8 } }; drop(w)", true},
		{"nested_other", "o := Outer[Watch[Phantom[Other]]] { item: Some(Watch[Phantom[Other]] { c: Phantom[Other] { tag: 0u8 } }) }; drop(o)", false},
		{"nested_owner", "o := Outer[Watch[Phantom[Owner]]] { item: Some(Watch[Phantom[Owner]] { c: Phantom[Owner] { tag: 0u8 } }) }; drop(o)", true},
		{"back_to_other", "w := Watch[Phantom[Other]] { c: Phantom[Other] { tag: 0u8 } }; drop(w)", false},
	} {
		editMain(step.body)
		status := 0
		if step.conflict {
			status = 2
		}
		want := clean(status, &diag.CheckResult{}, append([]string{"check"}, args...)...)
		got := dev("check")
		if got.OK == step.conflict || !reflect.DeepEqual(got.Diagnostics, want) {
			t.Fatalf("%s: warm=%+v clean=%+v", step.name, got.Diagnostics, want)
		}
		if step.conflict && (len(want) != 1 || want[0].Code != "ACC_CONFLICT" || want[0].Rule != "5.4.4" || want[0].File != "defs.kern" || want[0].Span.Start < runStart) {
			t.Fatalf("%s: wanted one conflict in Phantom.run, got %+v", step.name, want)
		}
	}
}
