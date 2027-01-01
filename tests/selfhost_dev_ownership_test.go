package tests

import (
	"reflect"
	"testing"
)

// A signature edit can invalidate an untouched file even when the
// declaration has the same name and the call still type checks.
func TestSelfhostDevOwnershipReuse(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	const caller = "module app\nfunc test_use() { x := Box.new(1u64); sink(x); expect(x.get() == 1u64) }\n"
	const borrow = "module app\nfunc sink(b: view[Box[u64]]) { }\n"
	const consume = "module app\nfunc sink(b: own Box[u64]) { }\n"
	const body = "module app\nfunc sink(b: view[Box[u64]]) { n := b.get() }\n"
	const broken = "module app\nfunc sink(b: view[Box[u64]]) { var v: u64; print_u64(v) }\n"
	write("app_test.kern", caller)
	write("api.kern", borrow)
	session := nativeDev(t, dir, "--stdio", "api.kern", "app_test.kern")
	for i, step := range []struct{ source, code string }{
		{borrow, ""}, {body, ""}, {broken, "INIT_UNINITIALIZED_READ"},
		{body, ""}, {borrow, ""}, {consume, "OWN_USE_AFTER_MOVE"},
		{body, ""}, {borrow, ""},
	} {
		write("api.kern", step.source)
		r := session("test")
		if step.code == "" {
			if !r.OK || r.Result == nil || r.Result.Tests == nil || r.Result.Tests.Pass != 1 {
				t.Fatalf("step %d: %+v diagnostics %+v", i, r.Result, r.Diagnostics)
			}
			continue
		}
		want := clean(2, nil, "test", "api.kern", "app_test.kern")
		if r.OK || len(want) != 1 || string(want[0].Code) != step.code || !reflect.DeepEqual(r.Diagnostics, want) {
			t.Fatalf("step %d: warm %+v, clean %+v", i, r.Diagnostics, want)
		}
	}
}
