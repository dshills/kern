package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/diag"
)

// Check the full hint strings, including guard positions and synthetic
// byte offsets. Keep the functions reachable through release inlining.
func TestSelfhostReasons(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("reasons.kern", `module app
struct Cursor { data: [20]u8; pos: usize }
impl Cursor {
    func read(view self) -> u8 {
        if self.pos < len(self . data) { return 0u8 }
        return self.data[self.pos]
    }
}
func run(f: closure(usize) -> u8, i: usize) -> u8 { return f(i) }
func nested(xs: view[]u8, i: usize) -> u8 {
    if i < len(xs) { return 0u8 }
    return run(|k| { return xs[i] }, i)
}
func scan(xs: view[]u8, ys: view[]u8) -> u8 {
    for i in 0usize..len(ys) { return xs[i] }
    return 0u8
}
func width(buf: view[]u8, i: usize) -> u64 {
    if i + 7usize < len(buf) { return load_be[u64](buf, i + 1usize) }
    return 0u64
}
func index(xs: view[]u8, table: view[[256]u8], b: u8, i: usize, j: usize) -> u8 {
    return table[usize(b)] + xs[i % len(xs)] + xs[i + j]
}
func slices(xs: view[]u8, i: usize, j: usize, end: usize) {
    print_str(xs[0usize:end])
    if j <= len(xs) { print_str(xs[i:j]) }
}
func use(c: view[Cursor]) -> u8 { return c.read() }
func main() {
    a := use; b := nested; c := scan; d := width; e := index; f := slices
}
`)
	const cmd = "show-bounds-checks"
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			want := referenceSites(t, dir, []string{"reasons.kern"}, mode, native.HostTriple())[cmd].(diag.ShowBoundsChecksResult)
			seen := map[string]bool{}
			for _, check := range want.Checks {
				if check.Reason != nil {
					seen[*check.Reason] = true
				}
			}
			for _, code := range analysis.ReasonCodes {
				if !seen[code] {
					t.Errorf("fixture no longer exercises %s", code)
				}
			}
			compareSiteReport(t, dir, nil, diag.SchemaVersion, want, cmd, "--opt="+mode, "reasons.kern")
		})
	}
}
