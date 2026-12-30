package lower_test

import (
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func lowerClean(t *testing.T, src string) *ir.Module {
	t.Helper()
	prog := resolve.Resolve([]*source.File{{Name: "t.kern", Bytes: []byte(src)}})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %v", prog.Diags)
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %v", ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %v", ds)
	}
	if errs := ir.Validate(mod); len(errs) > 0 {
		t.Fatalf("validate: %v", errs)
	}
	return mod
}

// Sub-slicing a returned projection must keep the parent access (and its
// release function / tied temporary) alive until the sub-slice ends.
func TestSubSliceKeepsParentAccessAlive(t *testing.T) {
	mod := lowerClean(t, `module t
func make_vec() -> Vec[i64] {
    v := Vec[i64].new()
    v.push(10i64)
    v.push(20i64)
    return v
}
func f() -> i64 {
    with s := make_vec().as_view()[0usize:2usize] {
        return s[1usize]
    }
}
func g(m: view[Mutex[[4]i64]]) -> i64 {
    with s := m.lock()[0usize:2usize] {
        return s[0usize]
    }
}
`)
	// In g, Mutex.unlock (AccessEnd with Release) must occur AFTER reading s[0usize],
	// not before the body of `with`.
	gf := mod.Func("t.g")
	if gf == nil {
		t.Fatal("missing t.g")
	}
	seenLoad := false
	seenUnlock := false
	for _, b := range gf.Blocks {
		for _, in := range b.Instrs {
			switch x := in.(type) {
			case *ir.Load:
				seenLoad = true
			case *ir.AccessEnd:
				if x.Release != "" {
					if !seenLoad {
						t.Fatalf("Mutex.unlock fired before reading sub-slice element")
					}
					seenUnlock = true
				}
			}
		}
	}
	if !seenUnlock {
		t.Fatal("expected Mutex.unlock AccessEnd in t.g")
	}
}

// Multi-access accessor with a release function must invoke the release
// function once, not once per returned tuple element.
func TestMultiAccessReleaseCalledOnce(t *testing.T) {
	mod := lowerClean(t, `module t
struct Pair { a: i64; b: i64 }
func unlock_pair(p: view[Pair]) {}
impl Pair {
    contract { requires "fields are disjoint" }
    func split(view self) -> (view[i64], view[i64]) release unlock_pair {
        unsafe {
            pa := ptr_from_addr[i64](0usize)
            pb := ptr_from_addr[i64](8usize)
            return ptr_view2(pa, pb)
        }
    }
}
func f(p: view[Pair]) -> i64 {
    with a, b := p.split() {
        return a + b
    }
}
`)
	ff := mod.Func("t.f")
	if ff == nil {
		t.Fatal("missing t.f")
	}
	releases := 0
	for _, b := range ff.Blocks {
		for _, in := range b.Instrs {
			if ae, ok := in.(*ir.AccessEnd); ok && ae.Release != "" {
				releases++
			}
		}
	}
	if releases != 1 {
		t.Fatalf("expected 1 release call, got %d", releases)
	}
}

func TestWave2LowerFixes(t *testing.T) {
	// 1. break and continue inside unsafe blocks must balance UnsafeEnd.
	lowerClean(t, `module t
contract { requires "demo" }
func f(n: usize) -> usize {
    var i: usize = 0usize
    while i < n {
        unsafe {
            if i == 1usize {
                i = i + 1usize
                continue
            }
            if i == 3usize { break }
        }
        i = i + 1usize
    }
    return i
}
`)

	// 2. Early return via ? inside index, slice, load_be, store_be, replace,
	// assign, and spawn must close pending accesses and pass ir.Validate.
	lowerClean(t, `module t
func get_i(ok: bool) -> Result[usize, u8] {
    if !ok { return Err(1u8) }
    return Ok(0usize)
}
func get_v(ok: bool) -> Result[u32, u8] {
    if !ok { return Err(1u8) }
    return Ok(7u32)
}
func make_vec() -> Vec[u64] { v := Vec[u64].new(); v.push(1u64); return v }
func worker(v: own Vec[u64], n: usize) -> usize { return v.len() + n }
func f(m: view[Mutex[[8]u8]], ok: bool) -> Result[u64, u8] {
    a := m.lock()[get_i(ok)?]
    with s := m.lock()[0usize:get_i(ok)?] {
        n := len(s)
        if n > 0usize {}
    }
    w := load_be[u32](m.lock(), get_i(ok)?)
    store_be[u32](m.lock(), 0usize, get_v(ok)?)
    v := make_vec()
    v.at(get_i(ok)?) = 9u64
    var arr: [2]Vec[u64] = [make_vec(), make_vec()]
    old := replace(arr[get_i(ok)?], make_vec())
    drop(old)
    th := thread.spawn(worker, make_vec(), get_i(ok)?)
    drop(th)
    return Ok(u64(a) + u64(w) + v.get(0usize))
}
`)

	// 3. Float unary negation must NOT emit a CheckOverflow instruction, and
	// negative float thread_local initializers resolve cleanly.
	mod := lowerClean(t, `module t
thread_local bias: f64 = -1.5f64
func neg_f(x: f64) -> f64 { return -x + bias }
`)
	nf := mod.Func("t.neg_f")
	if nf == nil {
		t.Fatal("missing t.neg_f")
	}
	for _, b := range nf.Blocks {
		for _, in := range b.Instrs {
			if _, ok := in.(*ir.CheckOverflow); ok {
				t.Fatalf("unexpected CheckOverflow emitted for float unary negation")
			}
		}
	}
}

func TestReceiverSlicePermissions(t *testing.T) {
	mod := lowerClean(t, `module t
struct Buffer { data: [4]u8 }
impl Buffer {
    func window(edit self) -> edit[]u8 { return self.data[:] }
    func all(view self) -> view[]u8 { return self.data[:] }
}
func main() {
    b := Buffer { data: [1u8, 2u8, 3u8, 4u8] }
    with w := b.window() { w[0] = 5u8 }
    print_str(b.all())
}`)
	for method, edit := range map[string]bool{"Buffer.window": true, "Buffer.all": false} {
		f := mod.Func(method)
		if f == nil {
			t.Fatalf("missing %s", method)
		}
		found := false
		for _, block := range f.Blocks {
			for _, in := range block.Instrs {
				if a, ok := in.(*ir.AccessBegin); ok && len(a.Place.Path) > 0 {
					found = true
					if a.Edit != edit {
						t.Errorf("%s: slice edit = %v, want %v", method, a.Edit, edit)
					}
				}
			}
		}
		if !found {
			t.Fatalf("missing slice in %s", method)
		}
	}
}

func TestWildcardInitializesOutputAfterErr(t *testing.T) {
	lowerClean(t, `module t
struct Item { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
func fill(x: out Item, ok: bool) -> Result[(), u8] {
    if !ok { return Err(1u8) }
    x = Item { id: 7u64 }
    return Ok(())
}
func main() {
    var a: Item
    match (fill(out a, true)) { Err(e) => return; _ => print_u64(a.id) }
    var b: Item
    match fill(out b, false) { Ok(v) => print_u64(b.id); _ => return }
}`)
}

// A with binding has its own exit even for a string literal or an access
// hidden by a named constant. Check the joins as well as normal fallthrough.
func TestWithConstantSliceExits(t *testing.T) {
	lowerClean(t, `module demo
const Alias: view[]u8 = "hello"
const Last: view[]u8 = Alias[1usize:]
func choose(n: usize) -> u8 {
    for i in 0usize..n {
        with v := Last {
            if i == 0usize { continue }
            if i == 1usize { break }
            return v[0usize]
        }
    }
    with text := Alias { print_str(text) }
    with part := [8u8,9u8][1usize:] { return part[0usize] }
}
func main() { print_u64(u64(choose(3usize))) }
`)
}
