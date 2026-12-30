package target

import (
	"github.com/dshills/kern/compiler/project"
	"testing"
)

func TestResolve(t *testing.T) {
	parse := func(json string) *project.Manifest {
		t.Helper()
		m, ds := project.ParseManifest("kern.mod", []byte(json))
		if len(ds) > 0 {
			t.Fatal(ds)
		}
		return m
	}
	m := parse(`{"target":"wasm64","env":"wasm","stack_bytes":65537,"output":"dist/a.wasm"}`)
	for _, tc := range []struct {
		name, env string
		size      int
		m         *project.Manifest
		want      Config
	}{
		{"", "", 0, nil, Config{"", "hosted", 0}},
		{"", "freestanding", 0, nil, Config{"", "freestanding", 0}},
		{"", "", 0, m, Config{Wasm64, "wasm", 65552}},
		{"wasm64", "", 0, nil, Config{Wasm64, "wasm", 1 << 20}},
		{"wasm32", "", 0, m, Config{Wasm32, "wasm", 65552}},
		{Wasm32, "wasm", 65536, nil, Config{Wasm32, "wasm", 65536}},
		{"", "", 0, parse(`{"target":"wasm32"}`), Config{Wasm32, "wasm", 1 << 20}},
		{Wasm64, "wasm", 1 << 30, m, Config{Wasm64, "wasm", 1 << 30}},
		{"aarch64-apple-macosx", "hosted", 0, m, Config{"aarch64-apple-macosx", "hosted", 0}},
		{"wasm64", "wasm", 65536, parse(`{"env":"hosted"}`), Config{Wasm64, "wasm", 65536}},
	} {
		got, err := Resolve(tc.name, tc.env, tc.size, tc.m)
		if err != nil || got != tc.want {
			t.Errorf("%+v: %+v, %v", tc, got, err)
		}
	}
	for _, tc := range []struct {
		name, env string
		stack     int
		m         *project.Manifest
	}{
		{"wasm32-wasi", "", 0, nil}, {"wasm64-wasi", "", 0, nil}, {"wasm32-unknown", "", 0, nil},
		{"wasm32", "hosted", 0, nil}, {Wasm32, "freestanding", 0, nil},
		{"wasm32", "", 65535, nil}, {Wasm32, "", 0, parse(`{"board":"board.c"}`)},
		{"wasm64", "hosted", 0, nil}, {"wasm64", "freestanding", 0, nil}, {"", "wasm", 0, nil},
		{"wasm64", "", 65535, nil}, {"wasm64", "", 1<<30 + 1, nil},
		{"wasm64", "", 0, parse(`{"board":"board.c"}`)},
		{"wasm64", "", 0, parse(`{"env":"hosted"}`)},
	} {
		if _, err := Resolve(tc.name, tc.env, tc.stack, tc.m); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
}
