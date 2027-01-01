package lower_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// guardProgram puts parent in a scope, between spawning a worker that
// borrows m (or what worker names) and joining it.
func guardProgram(lock, acquire, worker, parent string) string {
	r := strings.NewReplacer("LOCK", lock, "ACQUIRE", acquire, "WORKER", worker, "PARENT", parent)
	return r.Replace(`module t
import "std/sync"
struct Pair { n: u64; items: [2]u64 }
struct Holder nocopy { m: LOCK[Pair]; spare: u64 }
func bump(v: edit[u64]) { v = v + 1u64 }
func bumpPair(v: edit[Pair]) { bump(v.n) }
func first(v: edit[Pair]) -> edit[u64] { return v.n }
func add(m: view[LOCK[Pair]]) -> u64 {
    with g := m.ACQUIRE() { bumpPair(g) }
    return 0u64
}
func addHeld(h: view[Holder]) -> u64 { return add(h.m) }
func addEdit(h: edit[Holder]) -> u64 { return add(h.m) }
func addFirst(v: view[Vec[LOCK[Pair]]]) -> u64 { return add(v.get(0usize)) }
func signal(h: view[Holder], cv: view[Condvar]) -> u64 {
    with g := h.m.ACQUIRE() { bumpPair(g) }
    cv.notify_all()
    return 0u64
}
func run(h: edit[Holder], v: view[Vec[LOCK[Pair]]], cv: view[Condvar]) -> Result[u64, SpawnErr] {
    with s := thread.scope() {
        j := s.spawn(WORKER)?
        PARENT
        return Ok(j.get())
    }
}
func main() -> i32 {
    h := Holder { m: LOCK[Pair].new(Pair { n: 0u64, items: [0u64, 0u64] }), spare: 0u64 }
    v := Vec[LOCK[Pair]].new()
    v.push(LOCK[Pair].new(Pair { n: 0u64, items: [0u64, 0u64] }))
    cv := Condvar.new()
    match run(h, v, cv) {
        Ok(n) => {}
        Err(e) => return 1i32
    }
    with g := h.m.ACQUIRE() { print_u64(g.n) }
    with g := v.get(0usize).ACQUIRE() { print_u64(g.n) }
    return 0i32
}
`)
}

var guardLocks = []struct{ lock, acquire string }{{"Mutex", "lock"}, {"sync.RwLock", "write"}}

// The parent may use its guard in every way a guard allows while a worker
// shares the lock: the checker, the IR validator and both threads agree.
func TestGuardWhileWorkerSharesLock(t *testing.T) {
	for _, l := range guardLocks {
		for _, tc := range []struct{ name, worker, parent, want string }{
			{"reborrow", "add, h.m", "with g := h.m.ACQUIRE() { bumpPair(g); bump(g.n) }", "30"},
			{"store", "add, h.m", "with g := h.m.ACQUIRE() { g.n = g.n + 1u64 }", "20"},
			{"argument", "add, h.m", "bumpPair(h.m.ACQUIRE())", "20"},
			{"derived", "add, h.m", "with n := first(h.m.ACQUIRE()) { bump(n) }", "20"},
			{"derived argument", "add, h.m", "bump(first(h.m.ACQUIRE()))", "20"},
			{"field target", "add, h.m", "h.m.ACQUIRE().n = 5u64; with g := h.m.ACQUIRE() { g.n = 7u64 }", ""},
			{"loop", "add, h.m", "with g := h.m.ACQUIRE() { for x in g.items { bump(x) }; bump(g.n) }", "20"},
			{"exchange", "add, h.m", "old := replace(h.m.ACQUIRE().n, 5u64)", ""},
			{"array in guard", "add, h.m", "for x in h.m.ACQUIRE().items { bump(x) }", "10"},
			{"loop over the guard", "add, h.m", "for x in h.m.ACQUIRE().items[0usize:2usize] { bump(x) }", "10"},
			{"closure", "add, h.m", "with g := h.m.ACQUIRE() { apply(|| { bump(g.n) }) }", "20"},
			{"containing struct", "addHeld, h", "with g := h.m.ACQUIRE() { bumpPair(g) }", "20"},
			{"container element", "addFirst, v", "with g := v.get(0usize).ACQUIRE() { bumpPair(g) }", "02"},
			{"projected element", "add, v.get(0usize)", "with g := v.get(0usize).ACQUIRE() { bumpPair(g) }", "02"},
		} {
			t.Run(l.lock+"/"+tc.name, func(t *testing.T) {
				src := guardProgram(l.lock, l.acquire, tc.worker, strings.ReplaceAll(tc.parent, "ACQUIRE", l.acquire))
				src += "func apply(f: closure()) { f() }\n"
				mod := lowerClean(t, src)
				if tc.want == "" {
					return // the order of the two threads decides the value
				}
				var out, errb bytes.Buffer
				if status := interp.New(mod, "t.kern", &out, &errb).Run(); status != 0 || out.String() != tc.want {
					t.Fatalf("status %d, output %q, want %q: %s", status, out.String(), tc.want, errb.String())
				}
			})
		}
	}
}

// Condvar.wait reborrows the guard too.
func TestCondvarWaitWhileWorkerSharesMutex(t *testing.T) {
	mod := lowerClean(t, guardProgram("Mutex", "lock", "signal, h, cv",
		"with g := h.m.lock() { while g.n == 0u64 { cv.wait(g) } }"))
	var out, errb bytes.Buffer
	if status := interp.New(mod, "t.kern", &out, &errb).Run(); status != 0 || out.String() != "10" {
		t.Fatalf("status %d, output %q: %s", status, out.String(), errb.String())
	}
}

func guardDiags(t *testing.T, src string) string {
	t.Helper()
	prog := resolve.Resolve([]*source.File{{Name: "t.kern", Bytes: []byte(src)}})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags)
	}
	var codes []string
	for _, d := range check.Check(prog) {
		codes = append(codes, string(d.Code))
	}
	return strings.Join(codes, " ")
}

// Sharing the lock excuses only guards: not other access to the lock's
// storage, and not a worker that holds the lock exclusively.
func TestGuardConflictsKept(t *testing.T) {
	for _, l := range guardLocks {
		for _, tc := range []struct{ name, worker, parent string }{
			{"worker edits", "addEdit, h", "with g := h.m.ACQUIRE() { bumpPair(g) }"},
			{"replaced lock", "add, h.m", "h.m = LOCK[Pair].new(Pair { n: 0u64, items: [0u64, 0u64] })"},
			{"written neighbour", "addHeld, h", "h.spare = 1u64"},
			{"lock used under its guard", "add, h.m", "with g := h.m.ACQUIRE() { k := add(h.m) }"},
			{"spawn under guard", "add, h.m", "with g := h.m.ACQUIRE() { k := s.spawn(add, h.m)? }"},
			{"two guards in a call", "add, h.m", "both(h.m.ACQUIRE(), h.m.ACQUIRE())"},
		} {
			t.Run(l.lock+"/"+tc.name, func(t *testing.T) {
				parent := strings.NewReplacer("LOCK", l.lock, "ACQUIRE", l.acquire).Replace(tc.parent)
				src := guardProgram(l.lock, l.acquire, tc.worker, parent)
				src += "func both(a: edit[Pair], b: edit[Pair]) {}\n"
				if got := guardDiags(t, src); got != "ACC_CONFLICT" {
					t.Fatalf("got %q, want ACC_CONFLICT", got)
				}
			})
		}
	}
}

// A user type's own guard counts when the type is asserted Interior, and
// only for workers that go through the type: not for one that reads what
// the guard protects.
func TestUserGuardWhileWorkerShares(t *testing.T) {
	program := func(assert, worker string) string {
		return `module t
struct Cell nocopy { n: u64; data: RawPtr[u64] }
` + assert + `
impl Cell {
    contract { invariant "the edit is exclusive until unpin" }
    func pin(view self) -> edit[u64] release unpin { unsafe { return ptr_edit(self.data) } }
    func unpin(view self) {}
}
func bump(v: edit[u64]) { v = v + 1u64 }
func share(c: view[Cell]) -> u64 { return 0u64 }
func peek(n: view[u64]) -> u64 { return n }
func run(c: view[Cell]) -> Result[u64, SpawnErr] {
    with s := thread.scope() {
        j := s.spawn(` + worker + `)?
        with g := c.pin() { bump(g) }
        return Ok(j.get())
    }
}
`
	}
	const interior = "unsafe assert Interior for Cell\nunsafe assert Share for Cell"
	lowerClean(t, program(interior, "share, c"))
	if got := guardDiags(t, program(interior, "peek, c.n")); got != "ACC_CONFLICT" {
		t.Errorf("worker inside the lock: %q", got)
	}
	if got := guardDiags(t, program("unsafe assert Share for Cell", "share, c")); got != "ACC_CONFLICT" {
		t.Errorf("type without the Interior assertion: %q", got)
	}
}
