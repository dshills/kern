package iface

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

const constrained = `module lib
struct Plain { A: u64 }
struct Other { A: u64 }
interface Clock { func Now(view self) -> u64 }
interface Timer { func Now(view self) -> u64 }
interface Source[A, B] { func Get(view self) -> A }
struct Box2[C: Clock] { Clock: C }
struct Store[C: Clock] { Clock: C }
impl[C: Clock] Store[C] { func Read(view self) -> u64 { return self.Clock.Now() } }
capability Main: Source[Plain, Other]
func Tick[C: Clock + Send](c: view[C]) -> u64 { return c.Now() }
func Use() -> u64 needs { Main } { return Main.Get().A }
`

// Each resolution allocates new declarations, all live here, so an address
// in the output cannot repeat by chance.
func TestConstraintsRenderWithoutAddresses(t *testing.T) {
	var mods []*resolve.Module
	var want []byte
	for range 4 {
		m, srcs := resolveModule(t, constrained)
		mods = append(mods, m)
		got := CheckInterface(m, srcs)
		if want == nil {
			want = got
		} else if !bytes.Equal(got, want) {
			t.Fatalf("identical source, different interface: %s", firstDiff(want, got))
		}
	}
	if len(mods) != 4 {
		t.Fatal("resolutions were not kept alive")
	}
	for _, line := range []string{
		"interface Source [A] [B]\n",
		" [C:lib.Clock]\n",
		"capability Main edit=false:lib.Source[Plain, Other]\n",
		"func Tick [C:lib.Clock:Send] (",
		"func Use [$cap_Main:lib.Source[Plain, Other]] (",
	} {
		if !strings.Contains(string(want), line) {
			t.Errorf("interface is missing %q:\n%s", line, want)
		}
	}
}

func TestConstraintSensitivity(t *testing.T) {
	m, srcs := resolveModule(t, constrained)
	base := CheckInterface(m, srcs)
	for _, tc := range []struct{ name, old, new string }{
		{"function constraint", "Tick[C: Clock + Send]", "Tick[C: Timer + Send]"},
		{"added marker", "Tick[C: Clock + Send]", "Tick[C: Clock + Send + Share]"},
		{"type constraint", "Box2[C: Clock]", "Box2[C: Timer]"},
		{"interface parameter order", "Source[A, B]", "Source[B, A]"},
		{"interface parameter constraint", "Source[A, B]", "Source[A: Copy, B]"},
		{"capability arguments", "Source[Plain, Other]", "Source[Other, Plain]"},
		{"capability access", "Main: Source", "Main: edit Source"},
	} {
		src := strings.Replace(constrained, tc.old, tc.new, 1)
		if src == constrained {
			t.Fatalf("%s: no edit", tc.name)
		}
		m, srcs := resolveModule(t, src)
		if bytes.Equal(CheckInterface(m, srcs), base) {
			t.Errorf("%s did not change the interface", tc.name)
		}
	}
}

// The module is part of an interface's identity: the text of Use is the
// same whichever Clock its capability names.
func TestConstraintNamesItsModule(t *testing.T) {
	render := func(from string) string {
		var fs []*source.File
		srcs := map[string][]byte{}
		for _, f := range [][2]string{
			{"one/one.kern", "module one\ninterface Clock { func Now(view self) -> u64 }\n"},
			{"two/two.kern", "module two\ninterface Clock { func Now(view self) -> u64 }\n"},
			{"lib/lib.kern", "module lib\nimport \"one\"\nimport \"two\"\ncapability Main: " + from + ".Clock\nfunc Use() -> u64 needs { Main } { return Main.Now() }\n"},
		} {
			fs = append(fs, &source.File{Name: f[0], Bytes: []byte(f[1])})
			srcs[f[0]] = []byte(f[1])
		}
		prog := resolve.ResolveForTarget(fs, false, "")
		if len(prog.Diags) != 0 {
			t.Fatal(prog.Diags)
		}
		for _, line := range strings.Split(string(CheckInterface(prog.Modules["lib"], srcs)), "\n") {
			if strings.HasPrefix(line, "func Use") {
				return line
			}
		}
		t.Fatal("no Use")
		return ""
	}
	one, two := render("one"), render("two")
	if !strings.Contains(one, "one.Clock") || !strings.Contains(two, "two.Clock") {
		t.Errorf("capability interfaces are not told apart:\n%s\n%s", one, two)
	}
}

func firstDiff(a, b []byte) string {
	bs := strings.Split(string(b), "\n")
	for i, l := range strings.Split(string(a), "\n") {
		if i >= len(bs) || l != bs[i] {
			return l
		}
	}
	return "extra lines"
}
