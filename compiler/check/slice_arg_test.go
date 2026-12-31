package check_test

import "testing"

func TestSliceArgumentAccess(t *testing.T) {
	const prefix = `module app
func read(a: view[]usize, b: view[]usize) -> usize { return len(a) + len(b) }
func update(a: view[]usize, b: edit[]usize) { b[0usize] = a[0usize] }
func bump(a: edit[usize]) -> usize { a = a + 1usize; return 0usize }
func main() {
    xs := [1usize, 2usize]
    `
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"n := read(xs, xs[0usize:1usize])", false},
		{"n := read(xs[0usize:2usize], (xs[0usize:1usize]))", false},
		{"n := read(xs[0usize:1usize], xs)", false},
		{"n := read(xs, xs[:][0usize:1usize])", false},
		{"update(xs[0usize:1usize], xs[1usize:2usize])", false},
		{"update(xs, xs[0usize:1usize])", true},
		{"update(xs[0usize:2usize], xs[0usize:1usize])", true},
		{"n := read(xs, xs[bump(xs[0usize]):1usize])", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			ds := checkProgram(t, prefix+tc.body+"\n}\n")
			if hasCode(ds, "ACC_CONFLICT") != tc.conflict || (!tc.conflict && len(ds) != 0) {
				t.Fatalf("want conflict %v, got %s", tc.conflict, diagSummary(ds))
			}
		})
	}
}
