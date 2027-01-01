package check_test

import "testing"

func TestIncomingScopes(t *testing.T) {
	const pre = resultPrelude + `
struct Quiet nocopy { v: u8 }
impl Quiet { destructor(edit self) { other = 1u8 } }
func hush() -> Quiet { return Quiet { v: 1u8 } }
func open() -> Scope { q := thread.scope(); { a := q.spawn(make) }; return q }
func quiet() -> Scope { q := thread.scope(); { a := q.spawn(hush) }; return q }
func close(q: own Scope) {}
func reset(s: edit[Scope]) { s = thread.scope() }
func num() -> u8 { return 0u8 }
func main() {}
`
	const closeQuiet = "with s := thread.scope() { l := s.spawn(look,n)?; close(quiet()) }"
	for _, tc := range []struct {
		name, extra, body string
		conflict          bool
	}{
		{"quiet", "", closeQuiet, false},
		{"noisy", "", "with s := thread.scope() { l := s.spawn(look,n)?; close(open()) }", true},
		{"both quiet", "func another() { close(quiet()) }", closeQuiet, false},
		{"union", "func another() { close(open()) }", closeQuiet, true},
		{"indirect", "func another(q: own Scope) { h := close; h(q) }", closeQuiet, true},
		{"unknown", "func another(q: own Scope) { close(q) }", closeQuiet, true},
		{"worker", "func another() { with s := thread.scope() { a := s.spawn(close,open()) } }", closeQuiet, true},
		{"branch", "func pick() -> Scope { if n == 1u8 { return open() }; return quiet() }", "with s := thread.scope() { l := s.spawn(look,n)?; close(pick()) }", true},
		{"fresh edit", "", "s := thread.scope(); with o := thread.scope() { l := o.spawn(look,n)?; reset(s) }", false},
		{"populated edit", "", "s := thread.scope(); { a := s.spawn(make)? }; with o := thread.scope() { l := o.spawn(look,n)?; reset(s) }", true},
		{"replace plain", "", "with s := thread.scope() { l := s.spawn(look,n)?; reset(s); r := s.spawn(num)? }", false},
		{"replace noisy", "", "with s := thread.scope() { l := s.spawn(look,n)?; reset(s); r := s.spawn(make)? }", true},
		{"hidden spawn", "func fill(s: view[Scope]) { a := s.spawn(make) }", "s := thread.scope(); fill(s); with o := thread.scope() { l := o.spawn(look,n)?; reset(s) }", true},
		{"nested scope", "", "s := thread.scope(); { a := s.spawn(open)? }; with o := thread.scope() { l := o.spawn(look,n)?; reset(s) }", true},
		{"captured", "func run(f: closure()) { f() }", "s := thread.scope(); run(|| { a := s.spawn(make) }); with o := thread.scope() { l := o.spawn(look,n)?; reset(s) }", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := pre + tc.extra + "\nfunc f() -> Result[(),SpawnErr] { " + tc.body + "; return Ok(()) }\n"
			verifyDrop(t, src, tc.conflict, len(pre))
		})
	}
}
