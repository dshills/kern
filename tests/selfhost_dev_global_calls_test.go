package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Only the leaf changes. Both the borrower and its immediate callee
// survive the edit, so a body cache must revisit the untouched caller
// when a transitive global access changes. Never run the racing function.
func TestSelfhostDevGlobalCallLoans(t *testing.T) {
	for _, action := range []string{"check", "test"} {
		t.Run(action, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			write("caller.kern", `module app
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func set(x: edit[u8]) { x = 1u8 }
func relay() { touch() }
func borrower() { n = 0u8; with s := thread.scope() { j := s.spawn(set, n); relay() } }
func main() {}
`)
			write("ok_test.kern", "module app\nfunc test_ok() { expect(true) }\n")
			args := []string{"caller.kern", "write.kern"}
			edit := func(body string) { write("write.kern", "module app\nfunc touch() { "+body+" }\n") }
			edit("other = 2u8")
			dev := nativeDev(t, dir, append([]string{"--stdio"}, args...)...)
			for _, tc := range []struct {
				body     string
				conflict bool
			}{
				{"other = 2u8", false},
				{"n = 2u8", true},
				{"other = 3u8", false},
				{"other = n", true},
				{"other = 4u8", false},
			} {
				edit(tc.body)
				got := dev(action)
				if !tc.conflict {
					if !got.OK || len(got.Diagnostics) != 0 {
						t.Fatalf("%s: %+v", tc.body, got.Diagnostics)
					}
					continue
				}
				if got.OK || len(got.Diagnostics) != 1 || got.Diagnostics[0].Code != "ACC_CONFLICT" {
					t.Fatalf("%s: expected conflict, got %+v", tc.body, got.Diagnostics)
				}
				var result any
				if action == "check" {
					result = &struct{ Files []string }{}
				}
				want := clean(2, result, append([]string{action}, args...)...)
				if !reflect.DeepEqual(got.Diagnostics, want) {
					t.Fatalf("%s: warm %+v, clean %+v", tc.body, got.Diagnostics, want)
				}
			}
		})
	}
}

// Only the imported function's index changes. The access constant and
// signature are unchanged. The worker still owns the first four bytes
// after the local binding ends, until the enclosing scope joins.
func TestSelfhostDevImportedCallLoans(t *testing.T) {
	dir, write, clean := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0755); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", `module app
import "lib"
func main() {
    with q := thread.scope() {
        with w := lib.Head { j := q.spawn(lib.Fill, w) }
        lib.Touch()
    }
}
`)
	edit := func(index string) {
		write("lib/data.kern", `module lib
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
func Fill(x: edit[]u8) { x[0usize] = 2u8 }
func Touch() { data[`+index+`usize] = 3u8 }
`)
	}
	edit("6")
	dev := nativeDev(t, dir, "--stdio")
	for _, index := range []string{"6", "1", "4", "3", "7"} {
		edit(index)
		got := dev("check")
		if index >= "4" {
			if !got.OK || len(got.Diagnostics) != 0 {
				t.Fatalf("index %s: %+v", index, got.Diagnostics)
			}
			continue
		}
		var result struct{ Files []string }
		want := clean(2, &result, "check")
		if got.OK || len(want) != 1 || want[0].Code != "ACC_CONFLICT" || !reflect.DeepEqual(got.Diagnostics, want) {
			t.Fatalf("index %s: warm %+v, clean %+v", index, got.Diagnostics, want)
		}
	}
}
