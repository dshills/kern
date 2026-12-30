package main

import (
	"testing"

	"github.com/dshills/kern/compiler/project"
)

func TestWasmBuildTarget(t *testing.T) {
	m, ds := project.ParseManifest("kern.mod", []byte(`{"target":"wasm64","stack_bytes":65536}`))
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	for _, flag := range []string{"--unsafe-no-stack-check", "--unsafe-elide-checks", "--backtrace", "--debug", "--test-hooks", "--board=a", "--startup=a", "--linker-script=a", "--heap-bytes=16", "--env=hosted", "--env=freestanding"} {
		bo, _, _, err := parseRunArgs([]string{flag})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := bo.buildTarget("", m, nil); err == nil {
			t.Errorf("accepted %s", flag)
		}
	}
	bo, _, _, err := parseRunArgs([]string{"--stack-bytes=65537"})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := bo.buildTarget("", m, nil); err != nil || !c.Library() || c.StackBytes != 65552 {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := bo.buildTarget("", m, []string{"x"}); err == nil {
		t.Fatal("accepted arguments")
	}
}
