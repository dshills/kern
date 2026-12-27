package incremental_test

import (
	"testing"

	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/source"
)

// Nested module imports like `import "pkg/util"` must normalize to module
// name `"util"` so depOrder/keyWith succeed and hit the incremental cache.
func TestNestedImportHitsCache(t *testing.T) {
	dir := t.TempDir()
	srcs := []*source.File{
		{Name: "pkg/util/util.kern", Bytes: []byte("module util\nfunc Twice(x: u64) -> u64 { return x * 2u64 }\n")},
		{Name: "app.kern", Bytes: []byte("module app\nimport \"pkg/util\"\nfunc main() -> i32 { n := util.Twice(21u64); if n == 42u64 { return 0i32 }; return 1i32 }\n")},
	}

	cfg := incremental.Config{Target: "aarch64-apple-macosx", Opt: "debug", Env: "hosted"}
	ds1, st1, err := incremental.Check(dir, srcs, cfg)
	if err != nil || len(ds1) > 0 {
		t.Fatalf("first check failed: err=%v diags=%v", err, ds1)
	}
	if len(st1.Rechecked) != 2 {
		t.Fatalf("first check rechecked %v, want 2 modules", st1.Rechecked)
	}
	ds2, st2, err := incremental.Check(dir, srcs, cfg)
	if err != nil || len(ds2) > 0 {
		t.Fatalf("second check failed: err=%v diags=%v", err, ds2)
	}
	if len(st2.Rechecked) != 0 {
		t.Fatalf("second check should hit cache for nested import, rechecked=%v", st2.Rechecked)
	}
}
