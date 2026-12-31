package tests

import (
	"strings"
	"testing"
)

// A parameter that only changes the type of the next node does not
// change storage. Both explicit constructions and field projections
// must use the same layout while functions keep their own type arguments.
func TestSelfhostRecursiveLayout(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	sourceCommand(t, ".", nil, 0, "check", "--env=freestanding", "positive/expanding_generic.kern")
	const program = `module m
struct Nest[T] { inner: Option[Box[Nest[Option[T]]]]; v: u64 }
func read[T: Copy](x: view[Nest[T]]) -> u64 { return x.v + u64(size_of[T]()) }
func main() {
    leaf := Nest[Option[u64]] { inner: None, v: 40u64 }
    root := Nest[u64] { inner: Some(Box.new(leaf)), v: 2u64 }
    other := read(root)
    match root.inner {
        Some(child) => print_u64(read(child.get()) + other)
        None => trap()
    }
    println()
}`
	write("main.kern", program)
	for _, level := range []string{"debug", "release"} {
		got := sourceCommand(t, dir, nil, 0, "run", "--human", "--opt="+level, "main.kern")
		if string(got) != "66\n" {
			t.Fatalf("%s: %q", level, got)
		}
	}
	// Sharing the concrete layout of a field of type T would silently
	// change its size. A destructor may also depend on T.
	for _, src := range []string{
		`module m
struct Nest[T] { inner: Option[Box[Nest[Option[T]]]]; v: T }
func f(x: own Nest[u64]) -> u64 { return x.v }
func main() {}
`,
		`module m
struct Nest[T] nocopy { inner: Option[Box[Nest[Option[T]]]]; v: u64 }
impl Nest[T] {
    destructor(edit self) { print_u64(self.v) }
}
func f(x: own Nest[u64]) -> u64 { return x.v }
func main() {}
`,
	} {
		write("main.kern", src)
		got := sourceCommand(t, dir, nil, 1, "build", "--human", "-o", "app", "main.kern")
		if !strings.Contains(string(got), "IR_UNSUPPORTED") {
			t.Fatalf("expected bounded expansion, got %s", got)
		}
	}
}
