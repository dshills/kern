package iface

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func resolveModule(t *testing.T, src string) (*resolve.Module, map[string][]byte) {
	t.Helper()
	f := &source.File{Name: "lib.kern", Bytes: []byte(src)}
	prog := resolve.Resolve([]*source.File{f})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve failed: %v", prog.Diags)
	}
	return prog.Main, map[string][]byte{"lib.kern": []byte(src)}
}

func TestInterfaceContentAndDeterminism(t *testing.T) {
	src := `module lib
const Limit: u64 = 16u64
thread_local Counter: u64 = 0u64

struct hidden { x: u64 }
struct Point { X: u64; Y: u32 }
struct Boxed[T] { Item: T }
union Choice { Left(u64); Right(bool) }

interface Measurable {
    func Len(view self) -> u64
}

impl Point {
    func Sum(view self) -> u64 { return self.X + u64(self.Y) }
}

contract { requires "x > 0" }
func Checked(x: u64) -> u64 { return x }

func Id[T: Copy](x: T) -> T { return x }
`
	m, srcs := resolveModule(t, src)
	a := Interface(m, srcs)
	b := Interface(m, srcs)
	if !bytes.Equal(a, b) {
		t.Fatalf("Interface is non-deterministic:\n%s\n---\n%s", a, b)
	}
	s := string(a)
	for _, want := range []string{
		"iface " + Version + " module lib",
		"type Point ",
		"layout size=16 align=8 copy=true send=true share=true",
		"type Boxed ",
		"body \"struct Boxed[T] { Item: T }\"",
		"type Choice ",
		"interface Measurable",
		"const Limit: u64 = \"16u64\"",
		"thread_local Counter: u64 = 0",
		"func Checked ",
		"contract ",
		"func Id [T:",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("interface missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "type hidden ") {
		t.Errorf("unexported type leaked into interface:\n%s", s)
	}
}

func TestInterfaceSensitivity(t *testing.T) {
	base := `module lib
const Scale: u64 = 3u64
struct Pair { A: u64; B: u64 }
func Twice(x: u64) -> u64 { return x + x }
func Pick[T: Copy](a: T, b: T) -> T { return a }
`
	mBase, srcBase := resolveModule(t, base)
	wantBase := Interface(mBase, srcBase)

	// non-generic body edit with unchanged effect summary must not change interface
	bodyOnly := strings.Replace(base, "return x + x", "return x * 2u64", 1)
	mBody, srcBody := resolveModule(t, bodyOnly)
	if got := Interface(mBody, srcBody); !bytes.Equal(got, wantBase) {
		t.Errorf("effect-preserving non-generic body edit changed interface:\n%s\n---\n%s", wantBase, got)
	}

	// interface-affecting edits must each change the serialized interface
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"constant value", strings.Replace(base, "3u64", "4u64", 1)},
		{"struct layout", strings.Replace(base, "A: u64", "A: u8", 1)},
		{"struct nocopy marker", strings.Replace(base, "struct Pair {", "struct Pair nocopy {", 1)},
		{"generic body", strings.Replace(base, "return a", "return b", 1)},
		{"added call effect", strings.Replace(base, "return x + x", "return Pick(x, x)", 1)},
	} {
		m, srcs := resolveModule(t, tc.src)
		if bytes.Equal(Interface(m, srcs), wantBase) {
			t.Errorf("%s did not change interface", tc.name)
		}
	}
}

func TestPrivateTypeInCheckInterface(t *testing.T) {
	src := "module lib\nstruct hidden { A: u64 }\nfunc Make() -> hidden { trap() }\n"
	a, as := resolveModule(t, src)
	b, bs := resolveModule(t, strings.Replace(src, "struct hidden", "struct hidden nocopy", 1))
	if !bytes.Equal(Interface(a, as), Interface(b, bs)) {
		t.Fatal("private declarations changed the public interface")
	}
	if bytes.Equal(CheckInterface(a, as), CheckInterface(b, bs)) {
		t.Fatal("checker missed a change in the returned type's ownership")
	}
}
