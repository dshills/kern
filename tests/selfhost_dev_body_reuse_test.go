package tests

import (
	"fmt"
	"reflect"
	"testing"
)

// Calls in untouched files must still find their method after edits move
// the declaring file's absolute node offsets. Cross the snapshot refresh
// boundary and check that neither stale code nor failed edits are retained.
func TestSelfhostDevBodyReuse(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	write("b_test.kern", "module app\nfunc test_current() { expect(Value.read() == 7u64) }\n")
	write("c.kern", "module app\nstruct Value { x: u64 }\nimpl Value { func read() -> u64 { return current() } }\n")
	args := []string{"a.kern", "b_test.kern", "c.kern"}
	edit := func(body string) { write("a.kern", "module app\nfunc current() -> u64 { "+body+" }\n") }
	edit("return 7u64")
	session := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
	for i := 0; i < 20; i++ {
		pad := ""
		if i%2 != 0 {
			pad = fmt.Sprintf("if %du64 == 0u64 { return 1u64 }; ", i)
		}
		edit(pad + "return 7u64")
		r := session("test")
		if !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 1 {
			t.Fatalf("step %d: %+v diagnostics %+v", i, r.Result, r.Diagnostics)
		}
	}
	edit("return 8u64")
	if r := session("test"); r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Fail != 1 {
		t.Fatalf("stale result: %+v diagnostics %+v", r.Result, r.Diagnostics)
	}
	edit("return true")
	r := session("test")
	want := clean(2, nil, append([]string{"test"}, args...)...)
	if r.OK || len(want) == 0 || !reflect.DeepEqual(r.Diagnostics, want) {
		t.Fatalf("warm %+v, clean %+v", r.Diagnostics, want)
	}
	edit("return 7u64")
	if r := session("test"); !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 1 {
		t.Fatalf("repair: %+v diagnostics %+v", r.Result, r.Diagnostics)
	}
}
