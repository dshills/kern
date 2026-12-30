package tests

import "testing"

// An index can propagate after the new owner is evaluated. On failure it
// must be destroyed before the original array. On success assignment drops
// the previous element immediately, whereas replace and take return it.
func TestSelfhostProjectionCleanup(t *testing.T) {
	const src = `module demo
struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
func make() -> Item { print_str("M"); return Item { id: 2u64 } }
func index(fail: bool) -> Result[usize, u64] {
    print_str("I")
    if fail { return Err(9u64) }
    return Ok(0usize)
}
func assign(fail: bool) -> Result[u64, u64] {
    xs := [Item { id: 1u64 }]
    xs[index(fail)?] = make()
    print_str("S")
    return Ok(8u64)
}
func exchange(fail: bool) -> Result[u64, u64] {
    xs := [Item { id: 1u64 }]
    old := replace(xs[index(fail)?], make())
    print_str("S")
    return Ok(8u64)
}
func extract(fail: bool) -> Result[u64, u64] {
    xs := [Some(Item { id: 1u64 })]
    old := take(xs[index(fail)?])
    print_str("S")
    return Ok(8u64)
}
func show(r: Result[u64, u64]) {
    match r { Ok(v) => print_u64(v); Err(e) => print_u64(e) }
    print_str("|")
}
func main() {
    show(assign(true))
    show(assign(false))
    show(exchange(true))
    show(exchange(false))
    show(extract(true))
    show(extract(false))
}
`
	const want = "MI219|MI1S28|MI219|MIS128|I19|IS18|"
	if out, stderr, err := ranEngine(t, src, true); err != nil || out != want {
		t.Fatalf("interpreter: %v, got %q, want %q, stderr %s", err, out, want, stderr)
	}
	checkOutputTrace(t, src, []byte(want))
}
