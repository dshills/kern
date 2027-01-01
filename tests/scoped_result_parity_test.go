package tests

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func checkScopedParityGo(caller, touch string) []diag.Diagnostic {
	files := []*source.File{
		{Name: "caller.kern", Bytes: []byte(caller)},
		{Name: "touch.kern", Bytes: []byte(touch)},
	}
	prog := resolve.Resolve(files)
	if len(prog.Diags) != 0 {
		return prog.Diags
	}
	return check.Check(prog)
}

func assertScopedParityDiags(t *testing.T, label string, wantConflict bool, ds []diag.Diagnostic) {
	t.Helper()
	if !wantConflict {
		if len(ds) != 0 {
			t.Fatalf("%s: want clean check, got %s", label, summarizeParityDiags(ds))
		}
		return
	}
	if len(ds) == 0 {
		t.Fatalf("%s: want ACC_CONFLICT, got clean check", label)
	}
	for _, d := range ds {
		if d.Code != "ACC_CONFLICT" || d.Rule != "5.4.4" {
			t.Fatalf("%s: want only ACC_CONFLICT(5.4.4), got %s", label, summarizeParityDiags(ds))
		}
	}
}

func summarizeParityDiags(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, fmt.Sprintf("%s(%s):%s[%d:%d] %s", d.Code, d.Rule, d.File, d.Span.Start, d.Span.End, d.Message))
	}
	return strings.Join(out, " | ")
}

// TestScopedResultParity exercises Go (resolve+check) and selfhost (check) on
// shared abandoned-scoped-result regression fixtures (Rule 5.5.3 / 5.4.4).
// Check-only: conflicting programs race and are never executed.
// Each case is first checked with touch() editing an unrelated thread_local
// (`other`) to ensure no incidental type/loop errors, then with touch() editing
// the lent thread_local (`n`).
func TestScopedResultParity(t *testing.T) {
	const header = `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
struct Item nocopy { k: u8 }
impl Item { destructor(edit self) { touch() } }
struct Cell[T] nocopy { v: T }
struct Box[X] nocopy { v: X }
struct HoldBox[T] nocopy { j: Join[Box[T]] }
struct Pair[A, B] nocopy { j: Join[Box[A]]; tag: B }
struct WrapScope nocopy { s: Scope }
func set(x: edit[u8]) { x = 1u8 }
func look(x: view[u8]) {}
func make() -> Item { return Item { k: 1u8 } }
func make_box[X: Send](f: func() -> X) -> Box[X] { return Box[X] { v: f() } }
func make_box_u8() -> Box[u8] { return Box[u8] { v: 1u8 } }
func num() -> u8 { return 1u8 }
func fail() -> Result[u8, SpawnErr] { return Ok(1u8) }
func pass(j: own Join[Item]) -> Join[Item] { return j }
func give(j: own Join[Item]) {}
func finish(j: own Join[Item]) -> u8 { x := j.get(); return 1u8 }
func finish_gen[T](j: own Join[T]) -> u8 { x := j.get(); return 1u8 }
func discard[T](x: own T) {}
func drain(v: edit[Vec[Join[Item]]]) { v.clear() }
func helper(s: view[Scope]) { j := s.spawn(make) }
func start[T: Send](s: view[Scope], f: func() -> T) { j := s.spawn(f) }
func around(s: view[Scope], f: closure(view[Scope])) { f(s) }
func restart(s: edit[Scope]) { s = thread.scope() }
func open() -> Scope { s := thread.scope(); { j := s.spawn(make) }; return s }
func private_scope_helper() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    return Ok(())
}
func helper_private_with_param(o: view[Scope]) -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    return Ok(())
}
func spawn_first[A: Send, B](s: view[Scope], f: func() -> Box[A], y: own B) {
    j := s.spawn(f)
}
func via_closure(cb: closure(view[Scope])) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        cb(s)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func run_cb[T: Send](mk: func() -> T, cb: closure(view[Scope], func() -> T)) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        cb(s, mk)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
interface Spawner { func go(view self, s: view[Scope]) }
struct GenSpawner[U: Send] { f: func() -> U }
impl[U: Send] Spawner for GenSpawner[U] {
    func go(view self, s: view[Scope]) { j := s.spawn(self.f) }
}
struct BoxSpawner[U: Send] { f: func() -> U }
impl[U: Send] Spawner for BoxSpawner[U] {
    func go(view self, s: view[Scope]) { j := s.spawn(make_box[U], self.f) }
}
func run_spawner[T: Spawner](x: view[T]) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        x.go(s)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
interface Runner { func go[U: Send](view self, s: view[Scope], f: func() -> U) }
struct MyRunner {}
impl Runner for MyRunner {
    func go[U: Send](view self, s: view[Scope], f: func() -> U) { j := s.spawn(f) }
}
`
	const (
		touchOther = "module app\nfunc touch() { other = 2u8 }\n"
		touchN     = "module app\nfunc touch() { n = 2u8 }\n"
	)

	cases := []struct {
		name     string
		src      string
		conflict bool
	}{
		// --- Interface dispatch & generic impl spawners (Go soundness gaps + shared MC6) ---
		{"iface_spawner_item", `func main() { g := GenSpawner[Item] { f: make }; e := run_spawner(g) }`, true},
		{"iface_spawner_plain_only", `func main() { g := GenSpawner[u8] { f: num }; e := run_spawner(g) }`, false},
		{"iface_box_spawner_item", `func main() { g := BoxSpawner[Item] { f: make }; e := run_spawner(g) }`, true},
		{"iface_box_spawner_plain_only", `func main() { g := BoxSpawner[u8] { f: num }; e := run_spawner(g) }`, false},
		{"iface_method_type_param_spawner", `func run_it[R: Runner](r: view[R]) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r.go(s, make)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() { m := MyRunner {}; e := run_it(m) }`, true},

		// --- Scope replacement, worker/closure/mutex/alias soundness (selfhost soundness gaps) ---
		{"assign_replaces_outer_scope", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    with o := thread.scope() {
        l := o.spawn(set, n)?
        s = thread.scope()
    }
    return Ok(())
}
func main() {}`, true},
		{"replace_outer_scope", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    with o := thread.scope() {
        l := o.spawn(set, n)?
        replace(s, thread.scope())
    }
    return Ok(())
}
func main() {}`, true},
		{"struct_field_scope_replaced", `func f() -> Result[(), SpawnErr] {
    w := WrapScope { s: thread.scope() }
    { r := w.s.spawn(make)? }
    with o := thread.scope() {
        l := o.spawn(set, n)?
        w.s = thread.scope()
    }
    return Ok(())
}
func main() {}`, true},
		{"worker_returns_scope_with_abandoned", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        r := o.spawn(open)?
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
		{"ended_by_callee_edit_scope", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        l := s.spawn(look, n)?
        restart(s)
        r := s.spawn(make)?
    }
    return Ok(())
}
func main() {}`, true},
		{"generic_closure_leaves_param", `func f[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return via_closure(|s: view[Scope]| { j := s.spawn(mk) })
}
func main() { e := f(make) }`, true},
		{"generic_closure_to_generic_callee", `func wrap[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return run_cb(mk, |s: view[Scope], f: func() -> U| { j := s.spawn(f) })
}
func main() { e := wrap(make) }`, true},
		{"closure_arg_spawns_on_lent_scope", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        around(s, |q: view[Scope]| { a := q.spawn(make) })
        l := s.spawn(look, n)?
    }
    return Ok(())
}
func main() {}`, true},
		{"worker_spawns_on_lent_scope", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        with q := thread.scope() { w := q.spawn(helper, s)? }
        l := s.spawn(look, n)?
    }
    return Ok(())
}
func main() {}`, true},
		{"spawn_aliased_generic_discard", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        {
            r := s.spawn(make)?
            h := discard[Join[Item]]
            q := s.spawn(h, r)?
        }
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
		{"spawn_aliased_give", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        {
            r := s.spawn(make)?
            h := give
            q := s.spawn(h, r)?
        }
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
		{"thread_spawn_aliased_give", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        {
            r := s.spawn(make)?
            h := give
            t := thread.spawn(h, r)?
        }
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
		{"generic_closure_drops_join_param", `func run_drop[T: Send](mk: func() -> T, cb: closure(own Join[T])) -> Result[(), SpawnErr] {
    var l: Join[()]
    with s := thread.scope() {
        r := s.spawn(mk)?
        cb(r)
        l = s.spawn(set, n)?
    }
    return Ok(())
}
func wrap[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return run_drop(mk, |j: own Join[U]| {})
}
func main() { e := wrap(make) }`, true},
		{"mutex_stored_handle", `func f() -> Result[(), SpawnErr] {
    m := Mutex[Vec[Join[Item]]].new(Vec[Join[Item]].new())
    with s := thread.scope() {
        r := s.spawn(make)?
        with g := m.lock() { g.push(r) }
        l := s.spawn(look, n)?
    }
    return Ok(())
}
func main() {}`, true},

		// --- Precision cases (selfhost false positives) ---
		{"joined_then_later_worker_drops_r2", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with s := thread.scope() {
        r1 := s.spawn(make)?
        x = r1.get()
        l := s.spawn(set, n)?
        r2 := s.spawn(make)?
        q := s.spawn(give, r2)?
    }
    return Ok(())
}
func main() {}`, false},
		{"joined_then_private_scope_helper", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with o := thread.scope() {
        r := o.spawn(make)?
        e := private_scope_helper()?
        l := o.spawn(set, n)?
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},
		{"dropped_scope_before_later_with", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    drop(s)
    with o := thread.scope() {
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
		{"ended_open_scope_before_later_with", `func f() -> Result[(), SpawnErr] {
    { s := open() }
    with o := thread.scope() {
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
		{"option_scope_outlives_outer_with", `func f() -> Result[(), SpawnErr] {
    s := thread.scope()
    { r := s.spawn(make)? }
    opt := Some(s)
    with o := thread.scope() {
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
		{"unrelated_second_type_param_arg", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        spawn_first(s, make_box_u8, make())
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
		{"unrelated_second_type_param_field", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with s := thread.scope() {
        r := s.spawn(make)?
        p := Pair[u8, Item] { j: s.spawn(make_box_u8)?, tag: make() }
        drop(p)
        l := s.spawn(set, n)?
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},
		{"holdbox_u8_does_not_abandon_item", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with s := thread.scope() {
        r := s.spawn(make)?
        h := HoldBox[u8] { j: s.spawn(make_box_u8)? }
        drop(h)
        l := s.spawn(set, n)?
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},
		{"joined_then_empty_vec_clear", `func f() -> Result[(), SpawnErr] {
    var x: Item
    v := Vec[Join[Item]].new()
    with s := thread.scope() {
        r := s.spawn(make)?
        x = r.get()
        v.clear()
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
		{"both_branches_spawn_after_loan", `func f(c: bool) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        l := s.spawn(set, n)?
        var k: Join[Item]
        if c {
            k = s.spawn(make)?
        } else {
            k = s.spawn(make)?
        }
    }
    return Ok(())
}
func main() {}`, false},
		{"generic_r_joined_before_loan", `func f[T: Send](mk: func() -> T) -> Result[(), SpawnErr] {
    var x: T
    with s := thread.scope() {
        r := s.spawn(mk)?
        x = r.get()
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() { e := f(make) }`, false},
		{"generic_r_joined_after_loan", `func f[T: Send](mk: func() -> T) -> Result[(), SpawnErr] {
    var x: T
    with s := thread.scope() {
        r := s.spawn(mk)?
        l := s.spawn(set, n)?
        x = r.get()
    }
    return Ok(())
}
func main() { e := f(make) }`, false},
		{"generic_closure_cb_joins_handle", `func run_join[T: Send](mk: func() -> T, cb: closure(own Join[T]) -> T) -> Result[(), SpawnErr] {
    var x: T
    with s := thread.scope() {
        r := s.spawn(mk)?
        x = cb(r)
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func wrap[U: Send](mk: func() -> U) -> Result[(), SpawnErr] {
    return run_join(mk, |j: own Join[U]| { return j.get() })
}
func main() { e := wrap(make) }`, false},
		{"generic_spawn_finish_gen_safe", `func spawn_with_cb[T: Send](mk: func() -> T, cb: func(own Join[T]) -> u8) -> Result[(), SpawnErr] {
    with s := thread.scope() {
        {
            r := s.spawn(mk)?
            h := cb
            q := s.spawn(h, r)?
        }
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() { e := spawn_with_cb(make, finish_gen[Item]) }`, false},
		{"handle_held_here_while_other_vec_drained", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r := s.spawn(make)?
        { w := Vec[Join[Item]].new(); drain(w) }
        k := finish(r)
        l := s.spawn(look, n)?
    }
    return Ok(())
}
func main() {}`, false},
		{"handle_held_over_loop_clearing_other_vec", `func f(b: bool) -> Result[(), SpawnErr] {
    var x: Item
    v := Vec[Join[Item]].new()
    with s := thread.scope() {
        r := s.spawn(make)?
        while b { v.clear() }
        l := s.spawn(look, n)?
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},
		{"failed_worker_leaves_arm", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r := s.spawn(make)?
        match s.spawn(finish, r) {
            Ok(q) => {}
            Err(e) => return Err(e)
        }
        l := s.spawn(look, n)?
    }
    return Ok(())
}
func main() {}`, false},
		{"container_after_loan", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        l := s.spawn(look, n)?
        v := Vec[Join[Item]].new()
        v.push(s.spawn(make)?)
    }
    return Ok(())
}
func main() {}`, false},
		{"field_after_loan", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        l := s.spawn(look, n)?
        x := Cell[Join[Item]] { v: s.spawn(make)? }
    }
    return Ok(())
}
func main() {}`, false},
		{"failed_loan_spawn_in_arm", `func f() -> Result[(), SpawnErr] {
    var x: Item
    with s := thread.scope() {
        r := s.spawn(make)?
        match s.spawn(set, n) {
            Ok(l) => {}
            Err(e) => return Err(e)
        }
        x = r.get()
    }
    return Ok(())
}
func main() {}`, false},

		// --- Shared precision gaps (false positives in both compilers) ---
		{"open_scope_outlives_outer_scope", `func f() -> Result[(), SpawnErr] {
    var kept: Scope
    with o := thread.scope() {
        l := o.spawn(set, n)?
        kept = open()
    }
    return Ok(())
}
func main() {}`, false},
		// If spawn(pass, r1) fails, it drops r1. Scope exit can then
		// destroy make's result before joining set (§5.5.3).
		{"handle_in_later_result_after_loan", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r1 := s.spawn(make)?
        l := s.spawn(set, n)?
        r2 := s.spawn(pass, r1)?
    }
    return Ok(())
}
func main() {}`, true},
		{"private_local_scope_helper_with_param", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        e := helper_private_with_param(o)?
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},
		{"joined_via_finish_then_empty_vec_clear", `func f() -> Result[(), SpawnErr] {
    v := Vec[Join[Item]].new()
    with s := thread.scope() {
        r := s.spawn(make)?
        k := finish(r)
        v.clear()
        l := s.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, false},

		// --- Spec 5.5.3 & nested-scope anchors (both compilers currently agree) ---
		{"loan_handle_joined_keeps_scope_loan", `func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
        r := s.spawn(make)?
        l := s.spawn(set, n)?
        l.get()
    }
    return Ok(())
}
func main() {}`, true},
		{"nested_return_outer_loan", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        l := o.spawn(set, n)?
        with s := thread.scope() {
            r := s.spawn(make)?
            return Ok(())
        }
    }
    return Ok(())
}
func main() {}`, true},
		{"nested_try_outer_loan", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        l := o.spawn(set, n)?
        with s := thread.scope() {
            r := s.spawn(make)?
            e := fail()?
            x := r.get()
        }
    }
    return Ok(())
}
func main() {}`, true},
		{"nested_continue_outer_loan", `func f(c: bool) -> Result[(), SpawnErr] {
    with o := thread.scope() {
        l := o.spawn(set, n)?
        while c {
            with s := thread.scope() {
                r := s.spawn(make)?
                continue
            }
        }
    }
    return Ok(())
}
func main() {}`, true},
		{"nested_continue_outer_view_loan_later_iter", `func f(c: bool) -> Result[(), SpawnErr] {
    with o := thread.scope() {
        for i in 0usize..2usize {
            if c {
                with s := thread.scope() {
                    r := s.spawn(make)?
                    continue
                }
            }
            l := o.spawn(look, n)?
        }
    }
    return Ok(())
}
func main() {}`, true},
		{"outer_result_dropped_on_inner_break", `func f(c: bool) -> Result[(), SpawnErr] {
    with o := thread.scope() {
        for i in 0usize..2usize {
            with s := thread.scope() {
                r := o.spawn(make)?
                if c { break }
                x := r.get()
            }
        }
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
		{"inner_result_holds_outer_join_on_break", `func f(c: bool) -> Result[(), SpawnErr] {
    with o := thread.scope() {
        while c {
            r_out := o.spawn(make)?
            with s := thread.scope() {
                q := s.spawn(pass, r_out)?
                break
            }
        }
        l_out := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
		{"outer_result_holds_inner_join_after_inner_ends", `func f() -> Result[(), SpawnErr] {
    with o := thread.scope() {
        var q: Join[Join[Item]]
        with s := thread.scope() {
            r := s.spawn(make)?
            q = o.spawn(pass, r)?
        }
        l := o.spawn(set, n)?
    }
    return Ok(())
}
func main() {}`, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caller := header + tc.src + "\n"
			t.Run("go", func(t *testing.T) {
				assertScopedParityDiags(t, "go/other", false, checkScopedParityGo(caller, touchOther))
				assertScopedParityDiags(t, "go/n", tc.conflict, checkScopedParityGo(caller, touchN))
			})
			t.Run("selfhost", func(t *testing.T) {
				_, write, run := selfhostJSONProject(t)
				write("caller.kern", caller)
				write("touch.kern", touchOther)
				var res struct{ Files []string }
				assertScopedParityDiags(t, "selfhost/other", false, run(0, &res, "check", "caller.kern", "touch.kern"))
				write("touch.kern", touchN)
				wantStatus := 0
				if tc.conflict {
					wantStatus = 2
				}
				assertScopedParityDiags(t, "selfhost/n", tc.conflict, run(wantStatus, &res, "check", "caller.kern", "touch.kern"))
			})
		})
	}
}
