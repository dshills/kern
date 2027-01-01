package tests

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Check only. Failed construction drops fields, but the object's own
// destructor runs only if one path built the complete value.
func TestSelfhostOutputPaths(t *testing.T) {
	const header = `module demo
thread_local n: u8 = 0u8
func set(x: edit[u8]) { x = 1u8 }
union Problem { Bad }
func status() -> Result[(), Problem] { return Err(Problem.Bad) }
struct Packet { %s }
impl Packet { destructor(edit self) { n = 2u8 } }
func build(o: out Packet, f: bool) -> Result[(), Problem] {
    %s
}
func loan() -> Result[Packet, Problem] {
    with s := thread.scope() {
        j := s.spawn(set, n)
        var x: Packet
        match build(out x, true) {
            Ok(u) => return Ok(x)
            Err(e) => return Err(e)
        }
    }
}
func main() {}
`
	verify := func(name, fields, body string, conflict bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			_, write, run := selfhostJSONProject(t)
			src := fmt.Sprintf(header, fields, body)
			write("main.kern", src)
			p := resolve.Resolve([]*source.File{{Name: "main.kern", Bytes: []byte(src)}})
			if len(p.Diags) != 0 {
				t.Fatal(p.Diags)
			}
			expected := check.Check(p)
			if conflict && (len(expected) != 1 || expected[0].Code != "ACC_CONFLICT") || !conflict && len(expected) != 0 {
				t.Fatalf("Go: %+v", expected)
			}
			status := 0
			if conflict {
				status = 2
			}
			for _, opt := range []string{"debug", "release"} {
				ds := run(status, &diag.CheckResult{}, "check", "--opt="+opt, "main.kern")
				if len(ds) != len(expected) || conflict && ds[0].Code != expected[0].Code {
					t.Fatalf("%s: %+v", opt, ds)
				}
			}
		})
	}
	const fields = "a: u8; b: u8; c: u8"
	const split = "if f { o.a=1u8 } else { o.b=1u8 }; o.c=1u8; "
	const complete = "if f { o.a=1u8; o.b=1u8 }; o.c=1u8; "
	const fail = "return Err(Problem.Bad)"
	verify("exclusive", fields, split+fail, false)
	verify("one_complete", fields, complete+fail, true)
	verify("later_completion", fields, split+"o.b=1u8; "+fail, true)
	verify("loop", fields, "o.a=1u8; for i in 0usize..2usize { o.b=1u8 }; o.c=1u8; "+fail, true)
	verify("success", fields, "o.a=1u8; o.b=1u8; o.c=1u8; return Ok(())", false)
	verify("dynamic", fields, "o.a=1u8; o.b=1u8; o.c=1u8; return status()", true)

	// Six independent choices fit exactly. The seventh forces a
	// conservative union, which must not lose any possible cleanup.
	var parts, choices strings.Builder
	for i := 1; i <= 7; i++ {
		fmt.Fprintf(&parts, "a%d: u8; b%d: u8; ", i, i)
		fmt.Fprintf(&choices, "if f { o.a%d=1u8 } else { o.b%d=1u8 }; ", i, i)
		if i >= 6 {
			verify(fmt.Sprint(i), parts.String()+"c: u8", choices.String()+"o.c=1u8; "+fail, i > 6)
		}
	}
}
