package tests

import (
	"reflect"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Only the leaf changes. A destructor reaches the thread-local through a
// bound method whose implementation and caller both survive the edit.
func TestSelfhostDevBoundDrop(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	write("main.kern", `module demo
thread_local n: u8 = 0u8
func set(x: edit[u8]) { x = 1u8 }
interface Clock { func tick(view self) }
struct Local { x: u8 }
impl Clock for Local { func tick(view self) { touch() } }
struct Watch[T: Clock] { item: T }
impl[T: Clock] Watch[T] { destructor(edit self) { self.item.tick() } }
func main() {
    with s := thread.scope() {
        j := s.spawn(set, n)
        x := Watch[Local] { item: Local { x: 1u8 } }
        drop(x)
    }
}
`)
	edit := func(body string) { write("leaf.kern", "module demo\nfunc touch() { "+body+" }\n") }
	edit("")
	dev := nativeDev(t, dir, "--stdio", "main.kern", "leaf.kern")
	for _, body := range []string{"", "n = 2u8", ""} {
		edit(body)
		got := dev("check")
		if body == "" {
			if !got.OK || len(got.Diagnostics) != 0 {
				t.Fatalf("unexpected conflict: %+v", got.Diagnostics)
			}
			continue
		}
		if got.OK || len(got.Diagnostics) != 1 || got.Diagnostics[0].Code != "ACC_CONFLICT" {
			t.Fatalf("missing conflict: %+v", got.Diagnostics)
		}
		want := clean(2, &diag.CheckResult{}, "check", "main.kern", "leaf.kern")
		if !reflect.DeepEqual(got.Diagnostics, want) {
			t.Fatalf("warm %+v, clean %+v", got.Diagnostics, want)
		}
	}
}
