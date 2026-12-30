package edit

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

func intPtr(n int) *int { return &n }

func TestRenameQualifiedGenericCall(t *testing.T) {
	const lib = "module lib\nfunc Width[T]() -> usize { return size_of[T]() }\n"
	const app = "module app\nimport \"lib\"\nfunc f() -> usize { cb := lib.Width[u8]; return lib.Width[u32]() + cb() }\n"
	start := strings.Index(lib, "Width")
	got, fail := Apply([]*source.File{
		{Name: "lib/lib.kern", Bytes: []byte(lib)},
		{Name: "app.kern", Bytes: []byte(app)},
	}, []diag.StructuredEditOp{{
		Op: diag.OpRenameSymbol, File: "lib/lib.kern",
		Span: &diag.Span{Start: start, End: start + len("Width")}, NewName: "Size",
	}})
	if fail != nil {
		t.Fatal(fail)
	}
	if want := strings.ReplaceAll(app, "Width", "Size"); string(got["app.kern"]) != want {
		t.Fatalf("got %q, want %q", got["app.kern"], want)
	}
}

func TestApplyOrderAndBoundaries(t *testing.T) {
	src := &source.File{Name: "a.kern", Bytes: []byte("abcdef")}
	// Multiple inserts at offset 0 keep request order; insert at a replacement's
	// start precedes the replacement; insert at its end follows it; abutting
	// replacements do not conflict.
	ops := []diag.StructuredEditOp{
		diag.InsertAt("a.kern", 0, "["),
		diag.InsertAt("a.kern", 0, "1:"),
		diag.Replace("a.kern", diag.Span{Start: 1, End: 3}, "BC"),
		diag.InsertAt("a.kern", 1, "<"),
		diag.InsertAt("a.kern", 3, ">"),
		{Op: diag.OpDeleteSpan, File: "a.kern", Span: &diag.Span{Start: 3, End: 5}},
		diag.InsertAt("a.kern", 6, "]"),
	}
	got, fail := Apply([]*source.File{src}, ops)
	if fail != nil {
		t.Fatalf("unexpected failure: %+v", fail)
	}
	if string(got["a.kern"]) != "[1:a<BC>f]" {
		t.Fatalf("got %q, want %q", got["a.kern"], "[1:a<BC>f]")
	}
}

func TestApplyErrorsAndPrecedence(t *testing.T) {
	// Multi-byte UTF-8 rune "é" occupies bytes [1, 3).
	src := &source.File{Name: "a.kern", Bytes: []byte("aéb")}

	cases := []struct {
		name      string
		ops       []diag.StructuredEditOp
		wantCode  diag.Code
		wantIndex int
	}{
		{
			name:      "unknown file",
			ops:       []diag.StructuredEditOp{diag.InsertAt("missing.kern", 0, "x")},
			wantCode:  "EDIT_INVALID_SPAN",
			wantIndex: 0,
		},
		{
			name:      "mid-rune insert offset",
			ops:       []diag.StructuredEditOp{diag.InsertAt("a.kern", 2, "x")},
			wantCode:  "EDIT_INVALID_SPAN",
			wantIndex: 0,
		},
		{
			name:      "mid-rune replace span",
			ops:       []diag.StructuredEditOp{diag.Replace("a.kern", diag.Span{Start: 0, End: 2}, "x")},
			wantCode:  "EDIT_INVALID_SPAN",
			wantIndex: 0,
		},
		{
			name:      "empty replace span",
			ops:       []diag.StructuredEditOp{diag.Replace("a.kern", diag.Span{Start: 1, End: 1}, "x")},
			wantCode:  "EDIT_INVALID_SPAN",
			wantIndex: 0,
		},
		{
			name:      "unknown op kind",
			ops:       []diag.StructuredEditOp{{Op: "bogus", File: "a.kern", At: intPtr(0)}},
			wantCode:  "EDIT_INVALID_SPAN",
			wantIndex: 0,
		},
		{
			name: "overlapping replacements report lower index",
			ops: []diag.StructuredEditOp{
				diag.Replace("a.kern", diag.Span{Start: 0, End: 3}, "X"),
				diag.Replace("a.kern", diag.Span{Start: 1, End: 4}, "Y"),
			},
			wantCode:  "EDIT_OVERLAP",
			wantIndex: 0,
		},
		{
			name: "insert strictly inside replacement conflicts",
			ops: []diag.StructuredEditOp{
				diag.Replace("a.kern", diag.Span{Start: 0, End: 4}, "X"),
				diag.InsertAt("a.kern", 3, "!"),
			},
			wantCode:  "EDIT_OVERLAP",
			wantIndex: 0,
		},
		{
			name: "invalid op at index 1 beats overlap at index 2",
			ops: []diag.StructuredEditOp{
				diag.InsertAt("a.kern", 0, "ok"),
				diag.InsertAt("a.kern", 99, "bad"),
				diag.Replace("a.kern", diag.Span{Start: 0, End: 3}, "X"),
				diag.Replace("a.kern", diag.Span{Start: 1, End: 4}, "Y"),
			},
			wantCode:  "EDIT_INVALID_SPAN",
			wantIndex: 1,
		},
		{
			name: "unresolved rename symbol",
			ops: []diag.StructuredEditOp{
				{Op: diag.OpRenameSymbol, File: "a.kern", Span: &diag.Span{Start: 0, End: 1}, NewName: "z"},
			},
			wantCode:  "EDIT_UNRESOLVED_SYMBOL",
			wantIndex: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, fail := Apply([]*source.File{src}, tc.ops)
			if fail == nil || got != nil {
				t.Fatalf("expected failure, got map=%v fail=%+v", got, fail)
			}
			if fail.Code != tc.wantCode || fail.Index != tc.wantIndex {
				t.Fatalf("got (%s, idx=%d, %q), want (%s, idx=%d)", fail.Code, fail.Index, fail.Message, tc.wantCode, tc.wantIndex)
			}
		})
	}
}

func TestRenameSymbolLocalAndCrossModuleType(t *testing.T) {
	libSrc := "module lib\nstruct Pair { A: u64; B: u64 }\nfunc Make(v: u64) -> Pair {\n    item := v + 1u64\n    return Pair { A: item, B: item }\n}\n"
	appSrc := "module app\nimport \"lib\"\nfunc main() -> i32 {\n    p: lib.Pair = lib.Make(1u64)\n    if p.A == 0u64 { return 1i32 }\n    return 0i32\n}\n"
	// Use valid Kern syntax for local declaration in appSrc.
	appSrc = strings.Replace(appSrc, "p: lib.Pair = lib.Make(1u64)", "var p: lib.Pair = lib.Make(1u64)", 1)

	srcs := []*source.File{
		{Name: "lib/lib.kern", Bytes: []byte(libSrc)},
		{Name: "app.kern", Bytes: []byte(appSrc)},
	}

	// Rename local `item` -> `val` and cross-module type `Pair` -> `Duo` in one edit.
	itemAt := strings.Index(libSrc, "item := ")
	pairAt := strings.Index(libSrc, "Pair { A:")
	got, fail := Apply(srcs, []diag.StructuredEditOp{
		{Op: diag.OpRenameSymbol, File: "lib/lib.kern", Span: &diag.Span{Start: itemAt, End: itemAt + len("item")}, NewName: "val"},
		{Op: diag.OpRenameSymbol, File: "lib/lib.kern", Span: &diag.Span{Start: pairAt, End: pairAt + len("Pair")}, NewName: "Duo"},
	})
	if fail != nil {
		t.Fatalf("rename failed: %+v", fail)
	}
	if strings.Contains(string(got["lib/lib.kern"]), "item") || strings.Contains(string(got["lib/lib.kern"]), "Pair") {
		t.Fatalf("old names remain in lib.kern:\n%s", got["lib/lib.kern"])
	}
	if !strings.Contains(string(got["app.kern"]), "var p: lib.Duo = lib.Make(1u64)") {
		t.Fatalf("cross-module type use not renamed in app.kern:\n%s", got["app.kern"])
	}
}
