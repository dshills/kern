package edit_test

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/edit"
	"github.com/dshills/kern/compiler/source"
)

func TestWave4EditFixes(t *testing.T) {
	// 1. Renaming lib.Node must not corrupt type arg MyNode in `lib.Node[MyNode]`,
	//    and renaming lib.Helper must also rename cross-module call `lib.Helper(...)`.
	libSrc := "module lib\nstruct Node[T] { val: T }\nfunc Helper(x: u64) -> u64 { return x }\n"
	appSrc := "module app\nimport \"lib\"\nstruct MyNode { x: u64 }\nfunc f(n: view[lib.Node[MyNode]]) -> u64 { return lib.Helper(n.val.x) }\n"
	srcs := []*source.File{
		{Name: "lib/lib.kern", Bytes: []byte(libSrc)},
		{Name: "app.kern", Bytes: []byte(appSrc)},
	}

	nodeAt := strings.Index(libSrc, "Node")
	changed, fail := edit.Apply(srcs, []diag.StructuredEditOp{{
		Op:   diag.OpRenameSymbol,
		File: "lib/lib.kern",
		Span: &diag.Span{Start: nodeAt, End: nodeAt + len("Node")},
		NewName: "Item",
	}})
	if fail != nil {
		t.Fatalf("rename Node failed: %+v", fail)
	}
	gotApp := string(changed["app.kern"])
	if !strings.Contains(gotApp, "lib.Item[MyNode]") {
		t.Fatalf("expected lib.Item[MyNode], got:\n%s", gotApp)
	}

	helperAt := strings.Index(libSrc, "Helper")
	changed2, fail2 := edit.Apply(srcs, []diag.StructuredEditOp{{
		Op:   diag.OpRenameSymbol,
		File: "lib/lib.kern",
		Span: &diag.Span{Start: helperAt, End: helperAt + len("Helper")},
		NewName: "Double",
	}})
	if fail2 != nil {
		t.Fatalf("rename Helper failed: %+v", fail2)
	}
	gotApp2 := string(changed2["app.kern"])
	if !strings.Contains(gotApp2, "lib.Double(n.val.x)") {
		t.Fatalf("expected cross-module call lib.Double, got:\n%s", gotApp2)
	}

	// 2. delete_span must delete even if op.Text is non-empty.
	plain := []*source.File{{Name: "p.kern", Bytes: []byte("module p\nfunc f() -> i32 { return 1i32 + 2i32 }\n")}}
	at := strings.Index(string(plain[0].Bytes), " + 2i32")
	delChanged, delFail := edit.Apply(plain, []diag.StructuredEditOp{{
		Op:   diag.OpDeleteSpan,
		File: "p.kern",
		Span: &diag.Span{Start: at, End: at + len(" + 2i32")},
		Text: "SHOULD_NOT_APPEAR",
	}})
	if delFail != nil {
		t.Fatalf("delete_span failed: %+v", delFail)
	}
	gotPlain := string(delChanged["p.kern"])
	if strings.Contains(gotPlain, "SHOULD_NOT_APPEAR") || !strings.Contains(gotPlain, "return 1i32 }") {
		t.Fatalf("delete_span injected op.Text:\n%s", gotPlain)
	}
}
