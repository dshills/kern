package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostConstantMatchDrop(t *testing.T) {
	const pre = `module demo
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func set(x: edit[u8]) { x = 1u8 }
struct Token { v: u8 }
impl Token { destructor(edit self) { n = 2u8 } }
const ITEM: Token = Token { v: 3u8 }
const SINGLE: Result[Token,u8] = Ok(ITEM)
`
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"j := s.spawn(set,n); match SINGLE { Ok(v) => { a := v.v }; Err(e) => {} }", true},
		{"match SINGLE { Ok(v) => { j := s.spawn(set,n) }; Err(e) => {} }", true},
		{"match SINGLE { Ok(v) => { j := s.spawn(set,n); return }; Err(e) => {} }", true},
		{"match SINGLE { Ok(v) => { with inner := thread.scope() { j := inner.spawn(set,n) } }; Err(e) => {} }", false},
		{"match SINGLE { Ok(v) => { j := s.spawn(set,other) }; Err(e) => {} }", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			src := pre + "func main() { with s := thread.scope() { " + tc.body + " } }\n"
			var want []flowFinding
			if tc.conflict {
				at := strings.LastIndex(src, "SINGLE")
				want = []flowFinding{{"ACC_CONFLICT", diag.Span{Start: at, End: at + len("SINGLE")}}}
			}
			checkFlowFindings(t, src, want)
		})
	}
}
