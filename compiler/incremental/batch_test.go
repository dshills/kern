package incremental

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func TestSessionBatchCheck(t *testing.T) {
	var s Session
	files := []*source.File{
		{Name: "main.kern", Bytes: []byte(`module app
import "lib"
func first() -> u64 { return lib.Value(1u64) }
func second(x: u64) -> u64 { return x + 2u64 }
func main() -> i32 { return i32(second(first())) }
`)},
		{Name: "lib/value.kern", Bytes: []byte("module lib\nfunc Value(n: u64) -> u64 { return n }\n")},
	}
	compare := func(want string) {
		t.Helper()
		ds, st, _, err := s.CheckEdits(files, Config{}, nil)
		fresh := resolve.Resolve(files)
		ref := fresh.Diags
		if len(ref) == 0 {
			ref = check.Check(fresh)
		}
		if err != nil || (len(ds)+len(ref) != 0 && !reflect.DeepEqual(ds, ref)) || !slices.Equal(st.Functions, strings.Fields(want)) || s.Program() != nil {
			t.Fatalf("want %q, got %+v, errors %v (%v) vs %v", want, st, ds, err, ref)
		}
		if len(st.Functions) == 3 && (st.Hits != 0 || !slices.Equal(st.Rechecked, []string{"app", "lib"})) {
			t.Fatal(st)
		}
	}
	change := func(i int, from, to string) {
		t.Helper()
		text := string(files[i].Bytes)
		if strings.Count(text, from) != 1 {
			t.Fatal(from)
		}
		files[i].Bytes = []byte(strings.Replace(text, from, to, 1))
	}
	compare("")
	change(0, "1u64", "1234u64")
	change(0, "2u64", "33u64")
	change(1, "return n", "return n + 1u64")
	compare("app.first app.second lib.Value")
	compare("")
	change(0, "1234u64", "missing")
	change(1, "n + 1u64", "missing")
	compare("") // both diagnostics must point into the current files
	change(0, "missing", "1u64")
	change(1, "missing", "n")
	compare("app.first lib.Value")
	change(0, "33u64", "44u64")
	change(1, "return n", "return n }\nfunc Extra() -> u64 { return 3u64")
	compare("") // declaration insertion cannot be hidden by another valid edit
	change(0, "44u64", "55u64")
	change(1, "3u64", "4u64")
	compare("app.second lib.Extra")
}

func TestSessionControlTransferEdits(t *testing.T) {
	var s Session
	for i, tc := range []struct{ body, want string }{
		{"return n", ""},
		{"while true { break }", "TYPE_MISMATCH"},
		{"while true { if n > 0 { return n }; continue }", ""},
		{"if n > 0 { return n }; continue", "TYPE_MISMATCH"},
		{"if n > 0 { return n } else { return 0 }", ""},
	} {
		src := "module app\nfunc f(n: u64) -> u64 { " + tc.body + " }\n"
		files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
		ds, _, name, err := s.CheckEdits(files, Config{}, nil)
		if err != nil || (i > 0 && name != "app.f") {
			t.Fatalf("edit %q: expected incremental check of app.f, got %q (%v)", tc.body, name, err)
		}
		fresh := resolve.Resolve(files)
		ref := fresh.Diags
		if len(ref) == 0 {
			ref = check.Check(fresh)
		}
		if len(ds)+len(ref) != 0 && !reflect.DeepEqual(ds, ref) {
			t.Fatalf("edit %q: incremental %v, fresh %v", tc.body, ds, ref)
		}
		if tc.want == "" && len(ds) != 0 || tc.want != "" && (len(ds) != 1 || string(ds[0].Code) != tc.want) {
			t.Fatalf("edit %q: got %v, want %q", tc.body, ds, tc.want)
		}
	}
}
