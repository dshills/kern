package check_test

import (
	"testing"

	"github.com/dshills/kern/compiler/source"
)

func TestConstantDestructorGlobals(t *testing.T) {
	const pre = callGlobals + `
struct Token { v: u8 }
impl Token {
    destructor(edit self) { touch() }
    func value(view self) -> u8 { return self.v }
}
const ITEM: Token = Token { v: 3u8 }
const BYTE: u8 = 4u8
const PAIR: [2]Token = [ITEM, ITEM]
func use_field() -> u8 { return ITEM.v }
func carry(t: own Token) -> Token { return t }
`
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"ITEM", true},
		{"u := (ITEM).v", true},
		{"u := ITEM.value()", true},
		{"u := PAIR[0usize].v", true},
		{"u := len(PAIR)", true},
		{"u := use_field()", true},
		{"u := BYTE", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			verifyCall(t, pre+"func main() { with s := thread.scope() { j := s.spawn(add, n); "+tc.body+" } }\n", tc.conflict, len(pre))
		})
	}
	verifyCall(t, pre+`
func make() -> Token { with s := thread.scope() { j := s.spawn(add,n); return ITEM } }
func pass() -> Token { with s := thread.scope() { j := s.spawn(add,n); return carry(ITEM) } }
func main() {
    x := ITEM
    with s := thread.scope() { j := s.spawn(add,other); u := ITEM.v }
    with s := thread.scope() { j := s.spawn(add,n); u := x.v }
}
`, false, len(pre))
}

func TestImportedConstantDestructor(t *testing.T) {
	const lib = `module lib
thread_local data: [2]u8 = zero()
const Head: edit[]u8 = data[0usize:1usize]
struct Token { V: u8 }
impl Token { destructor(edit self) { data[0usize] = 2u8 } }
const Item: Token = Token { V: 1u8 }
`
	const app = `module app
import "lib"
func main() { with a := lib.Head { u := lib.Item.V } }
`
	ds := checkFiles(t, []*source.File{{Name: "app.kern", Bytes: []byte(app)}, {Name: "lib/lib.kern", Bytes: []byte(lib)}})
	if len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].File != "app.kern" {
		t.Fatalf("want conflict in app.kern, got %+v", ds)
	}
}
