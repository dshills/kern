package check

import (
	"github.com/dshills/kern/compiler/resolve"
	"testing"
)

func sharedFields(depth int) *resolve.Named {
	n := &resolve.Named{Decl: &resolve.TypeDecl{}}
	for range depth {
		n = &resolve.Named{Decl: &resolve.TypeDecl{Fields: []*resolve.FieldDecl{{Name: "left", Type: n}, {Name: "right", Type: n}}}}
	}
	return n
}

func BenchmarkHandleFields(b *testing.B) {
	n := sharedFields(14)
	b.ReportAllocs()
	for b.Loop() {
		eachNamed(n, func(*resolve.Named) {})
	}
}

func TestSharedHandleFields(t *testing.T) {
	count := 0
	eachNamed(sharedFields(14), func(*resolve.Named) { count++ })
	if count != 15 {
		t.Fatalf("visited %d named types, want 15", count)
	}
}
