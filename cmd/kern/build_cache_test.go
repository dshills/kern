package main

import (
	"path/filepath"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

func TestBuildObjectCacheFlag(t *testing.T) {
	file := writeProgram(t, "module t\nfunc main() -> i32 { return 0i32 }\n")
	cache := filepath.Join(t.TempDir(), "object cache")
	saved := buildHook
	defer func() { buildHook = saved }()
	var got []string
	buildHook = func(_ []*source.File, _ string, opts native.Options) ([]diag.Diagnostic, error) {
		got = append(got, opts.ObjectCache)
		return nil, nil
	}
	for _, args := range [][]string{{}, {"--cache=" + cache}} {
		if code, out, _ := invoke(t, "", append([]string{"build", "-o", "app", file}, args...)...); code != 0 {
			t.Fatalf("build %v: %s", args, out)
		}
	}
	if code, out, _ := invoke(t, "", "build", "--cache=", "-o", "app", file); code != 2 || firstCode(t, out) != "CLI_INVALID_FLAGS" {
		t.Fatalf("empty cache directory: exit %d, %s", code, out)
	}
	if len(got) != 2 || got[0] != "" || got[1] != cache {
		t.Fatalf("unexpected cache paths %q", got)
	}
}
