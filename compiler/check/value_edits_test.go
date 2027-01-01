package check_test

import (
	"reflect"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Only the imported callback changes. Its generic target and the
// caller borrowing its storage are both in untouched files.
func TestCalleeGlobalImportedGenericEdits(t *testing.T) {
	const base = `module base
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
func Touch[T]() { data[0usize] = 1u8 }
func Pure[T]() {}
`
	const app = `module app
import "base"
import "lib"
func main() { with w := base.Head { h := lib.Hook; h() } }
`
	var bodies, modules incremental.Session
	var batch incremental.Bodies
	dir := t.TempDir()
	for i, step := range []struct {
		callback string
		conflict bool
	}{
		{"Pure[u8]", false}, {"Pure[u16]", false}, {"Touch[u8]", true},
		{"Pure[u8]", false}, {"Touch[u16]", true}, {"Pure[u16]", false},
	} {
		callback, conflict := step.callback, step.conflict
		lib := "module lib\nimport \"base\"\nconst Hook: func() = base." + callback + "\n"
		files := []*source.File{{Name: "app.kern", Bytes: []byte(app)}, {Name: "lib/lib.kern", Bytes: []byte(lib)}, {Name: "base/base.kern", Bytes: []byte(base)}}
		prog := resolve.Resolve(files)
		if len(prog.Diags) > 0 {
			t.Fatal(prog.Diags)
		}
		cold := check.Check(prog)
		if conflict && (len(cold) != 1 || cold[0].Code != "ACC_CONFLICT" || cold[0].File != "app.kern") || !conflict && len(cold) != 0 {
			t.Fatalf("%s: %+v", callback, cold)
		}
		verifyWarm(t, callback, cold, files, &bodies, &modules, dir)
		if i == 0 {
			batch = incremental.NewBodies(prog, incremental.Config{}, 3)
		} else if next, ok := batch.Recheck(files, incremental.Config{}, nil); ok {
			if conflict {
				t.Fatal("accepted conflicting batch", callback)
			}
			batch = next.Next
		}
		if other := checkFiles(t, []*source.File{files[2], files[0], files[1]}); !reflect.DeepEqual(other, cold) {
			t.Errorf("input order %v %v", cold, other)
		}
	}
}
