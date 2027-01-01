package check_test

import "testing"

const resultPrelude = `module t
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func look(x: view[u8]) {}
struct Res nocopy { v: u8 }
impl Res { destructor(edit self) { n = 2u8 } }
func make() -> Res { return Res { v: 0u8 } }
`

func TestResultSnapshot(t *testing.T) {
	const pre = resultPrelude + `
struct Q nocopy { v: u8 }
impl Q { destructor(edit self) { other = 1u8 } }
func mkq() -> Q { return Q { v: 0u8 } }
func eatq(x: own Q) -> Res { return make() }
func f() -> Result[u8, SpawnErr] {
    var r: Res
    with o := thread.scope() {
        with s := thread.scope() {
            v := Vec[Join[Res]].new()
            c := o.spawn(look, n)?
            a := s.spawn(mkq)?
`
	const post = `
        }
    }
    k := r.v
    return Ok(k)
}
func main() {}
`
	for _, stmt := range []string{
		"r = s.spawn(eatq, a.get())?.get()",
		"q := a.get(); r = s.spawn(eatq, q)?.get()",
		"match s.spawn(eatq, a.get()) { Ok(j) => { r = j.get() }; Err(e) => return Err(e) }",
	} {
		verifyDrop(t, pre+stmt+post, false, len(pre))
	}
}

func TestGrowingResultTypes(t *testing.T) {
	const pre = resultPrelude + `
func unrelated() { other = 1u8 }
struct A[T] nocopy { v: T }
struct B[T] nocopy { v: T }
func same[T: Send](x: own T) -> T { return x }
func start[T: Send](s: view[Scope], x: own T, k: u8) -> Result[(), SpawnErr] {
    if k == 0u8 { j := s.spawn(same[T], x)?; return Ok(()) }
    if k == 1u8 { return start(s, A[T] { v: x }, k - 1u8) }
    return start(s, B[T] { v: x }, k - 1u8)
}
func f() -> Result[(), SpawnErr] {
    with s := thread.scope() {
`
	const post = `
    }
    return Ok(())
}
func main() {}
`
	for _, name := range []string{"n", "other"} {
		verifyDrop(t, pre+"start(s, make(), 3u8)?; l := s.spawn(look, "+name+")?"+post, name == "n", len(pre))
	}
}
