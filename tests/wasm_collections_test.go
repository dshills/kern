package tests

import (
	"strings"
	"testing"
)

// Pins Rule 6.11 for the heap-backed collections: Wasm libraries have no
// heap, so an allocating call is rejected where it is written. Dropping the
// collection is reported too, as kern_sysalloc_free on its binding, so the
// call must name kern_sysalloc_alloc. The check follows reachable code, not
// lengths: a String short enough to stay inline is still rejected, for the
// heap branches of its constructor and destructor. If Wasm libraries gain a
// heap this fails, and the collections should then be run instead.
func TestWasmCollectionsUnavailable(t *testing.T) {
	const deque = "d := deque.Deque[u32].new()\n    "
	cases := []struct{ name, module, setup, call string }{
		{"deque_with_capacity", "deque", "", "deque.Deque[u32].with_capacity(4usize)"},
		{"deque_try_with_capacity", "deque", "", "deque.Deque[u32].try_with_capacity(4usize)"},
		{"deque_push_front", "deque", deque, "d.push_front(1u32)"},
		{"deque_push_back", "deque", deque, "d.push_back(1u32)"},
		{"bitset_new", "bitset", "", "bitset.BitSet.new(65usize)"},
		{"bitset_try_new", "bitset", "", "bitset.BitSet.try_new(65usize)"},
		{"string_from_inline", "str", "", `str.String.from("hi")`},
		{"path_join_inline", "path", "", `path.join("a", "b")`},
	}
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) {
			for _, tc := range cases {
				src := "module lib\nimport \"std/" + tc.module + "\"\n\nextern \"C\" func f() {\n    " + tc.setup + "made := " + tc.call + "\n}\n"
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					_, write, run := selfhostJSONProject(t)
					write("lib.kern", src)
					write("kern.mod", `{"entry":"lib.kern","target":"`+arch+`"}`)
					for _, opt := range []string{"debug", "release"} {
						found, freed := false, false
						for _, d := range run(2, new(any), "check", "--opt="+opt) {
							if d.Code != "WASM_UNAVAILABLE" || d.File != "lib.kern" || !strings.HasPrefix(d.Message, "operation requires kern_sysalloc") || !strings.Contains(d.Message, "unavailable on "+arch+"-") {
								t.Fatalf("%s: expected only kern_sysalloc unavailability, got %+v", opt, d)
							}
							found = found || src[d.Span.Start:d.Span.End] == tc.call && strings.HasPrefix(d.Message, "operation requires kern_sysalloc_alloc")
							freed = freed || strings.HasPrefix(d.Message, "operation requires kern_sysalloc_free")
						}
						if !found {
							t.Fatalf("%s: %s was not reported as allocating", opt, tc.call)
						}
						if !freed {
							t.Fatalf("%s: the cleanup after %s was not reported", opt, tc.call)
						}
					}
				})
			}
		})
	}
}
