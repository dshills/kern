package incremental

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/source"
)

func TestSessionBodyEdits(t *testing.T) {
	var s Session
	cfg := Config{Opt: "debug"}
	fs := files(utilSrc, geoSrc, appSrc)
	compare := func(label, wantFunc string) {
		t.Helper()
		ds, st, fn, err := s.CheckEdits(fs, cfg, nil)
		if want := full(fs); err != nil || fn != wantFunc || !same(t, ds, want) || s.Program() != nil {
			t.Fatalf("%s: %v function %q, want %q, got %v want %v", label, err, fn, wantFunc, ds, want)
		}
		if fn != "" && (st.Hits != 2 || len(st.Rechecked) != 1 || !strings.HasPrefix(fn, st.Rechecked[0]+".")) {
			t.Fatalf("%s: %+v", label, st)
		}
	}
	compare("first", "")
	fs[0].Bytes[strings.Index(utilSrc, "x + x")+2] = '*'
	compare("in place", "util.Twice")
	compare("repeat", "")
	change := func(body string) { fs[0].Bytes = []byte(strings.Replace(utilSrc, "x + x", body, 1)) }
	change("x + Scale + x")
	compare("length", "util.Twice")
	fs[0].Bytes = []byte(strings.Replace(string(fs[0].Bytes), "return b", "return missing", 1))
	compare("shifted generic", "util.Pick")
	change("true")
	compare("type error", "util.Twice")
	change("x +")
	compare("syntax error", "")
	change("x }\nfunc Injected() -> u64 { return missing")
	compare("escaped braces", "")
	change("x * x")
	compare("recovery", "util.Twice")
	fs[2].Bytes = []byte(strings.Replace(appSrc, "v.push(n)", "other := v; v.push(n)", 1))
	compare("ownership", "app.main")
	fs[2].Bytes = []byte(appSrc)
	change("x + x + 1u64")
	cfg.Opt = "release"
	compare("mode", "")
	change("x + x + 2u64")
	fs[1].Bytes = []byte(strings.Replace(geoSrc, "p.Y", "p.X", 1))
	compare("two files", "")
	fs[0].Bytes = []byte(strings.Replace(utilSrc, "Twice", "Doubled", 1))
	compare("signature", "")
}

func TestSessionDirtyBodyNeverSeedsEdits(t *testing.T) {
	var s Session
	fs := []*source.File{{Name: "app.kern"}}
	for _, n := range []string{"1", "2"} {
		fs[0].Bytes = []byte("module app\nfunc bad() { v := Vec[u64].new(); other := v; v.push(1u64) }\nfunc f() -> u64 { return " + n + "u64 }\n")
		ds, _, fn, err := s.CheckEdits(fs, Config{}, nil)
		if err != nil || fn != "" || len(ds) == 0 || ds[0].Code != "OWN_USE_AFTER_MOVE" || !same(t, ds, full(fs)) {
			t.Fatalf("dirty snapshot: %v %q %v", err, fn, ds)
		}
	}
}

func TestSessionInitializerChecks(t *testing.T) {
	const base = `module app
const Base: u64 = 4u64
thread_local total: i32 = -2i32
func value() -> u64 { return Base }
`
	var s Session
	fs := []*source.File{{Name: "app.kern"}}
	check := func(text, names string, valid bool) {
		t.Helper()
		fs[0].Bytes = []byte(text)
		ds, st, _, err := s.CheckEdits(fs, Config{}, nil)
		if err != nil || !same(t, ds, full(fs)) || (len(ds) == 0) != valid || strings.Join(st.Initializers, " ") != names || s.Program() != nil {
			t.Fatalf("want %q, valid %t, got %+v %v %v", names, valid, st, ds, err)
		}
	}
	check(base, "", true)
	change := func(value, init string) string {
		return strings.NewReplacer("4u64", value, "-2i32", init).Replace(base)
	}
	check(change("1u64 + 3u64", "zero()"), "app.Base app.total", true)
	check(change("false", "0i32"), "", false)
	check(change("3u64", "missing"), "", false)
	check(change("4u64\nconst Bad: bool = 3u64", "1i32"), "", false)
	check(change("5u64", "-6i32"), "app.Base app.total", true)
	check(change("5u64", "-6i32"), "", true)
	check(strings.ReplaceAll(base, "Base", "Other"), "", true)
	check(strings.Replace(base, "i32 = -2i32", "u64 = 4u64", 1), "", true)
}
