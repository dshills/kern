package format_test

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/format"
	"github.com/dshills/kern/compiler/source"
)

func formatText(t *testing.T, src string) string {
	t.Helper()
	out, ds := format.Format(&source.File{Name: "t.kern", Bytes: []byte(src)})
	if len(ds) > 0 {
		t.Fatalf("format diagnostics: %v", ds)
	}
	// Idempotence check
	again, ds2 := format.Format(&source.File{Name: "t.kern", Bytes: out})
	if len(ds2) > 0 {
		t.Fatalf("second format diagnostics: %v", ds2)
	}
	if string(again) != string(out) {
		t.Fatalf("format not idempotent:\n---first---\n%s\n---second---\n%s", out, again)
	}
	return string(out)
}

func TestFormatExportedExternPreservesBody(t *testing.T) {
	src := `module main

extern "C" func add(a: i32, b: i32) -> i32 {
    return a + b
}

extern "C" func c_puts(s: RawPtr[u8]) -> i32
`
	got := formatText(t, src)
	if !strings.Contains(got, "return a + b") {
		t.Fatalf("formatter dropped exported extern function body:\n%s", got)
	}
	if !strings.Contains(got, `extern "C" func c_puts(s: RawPtr[u8]) -> i32`) {
		t.Fatalf("formatter mangled bodyless extern decl:\n%s", got)
	}
}

func TestFormatClosureAndStructLitCommentsStayInPlace(t *testing.T) {
	closureSrc := `module main

func f(xs: view[]u64, run: closure(u64)) {
    run(1u64)
}

func g() {
    f([1u64], |k| {
        // handle entry
        print_u64(k) // print key
    })
}
`
	got := formatText(t, closureSrc)
	idxCall := strings.Index(got, "f([1u64]")
	idxComment := strings.Index(got, "// handle entry")
	idxPrint := strings.Index(got, "print_u64(k)")
	idxKey := strings.Index(got, "// print key")
	if idxCall < 0 || idxComment < idxCall || idxPrint < idxComment || idxKey < idxPrint {
		t.Fatalf("closure comments were hoisted or reordered:\n%s", got)
	}

	structSrc := `module main

struct S {
    a: u64
    b: u64
}

func mk() -> S {
    return S {
        // first field
        a: 1u64, // trailing a
        b: 2u64,
    }
}
`
	sgot := formatText(t, structSrc)
	if strings.Index(sgot, "// first field") < strings.Index(sgot, "return S {") {
		t.Fatalf("struct literal comment was hoisted above return:\n%s", sgot)
	}
	if strings.Index(sgot, "// trailing a") < strings.Index(sgot, "a: 1u64,") {
		t.Fatalf("struct literal trailing comment moved before field:\n%s", sgot)
	}
}
