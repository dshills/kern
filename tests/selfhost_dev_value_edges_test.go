package tests

import (
	"fmt"
	"slices"
	"testing"
)

// A function edit reaches an initializer through emitted calls. In a mixed
// edit, also recover the reads of folded constants that left no instructions.
func TestSelfhostDevAffectedMixedInitializers(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	edit := func(seed, step int) {
		write("app.kern", fmt.Sprintf(`module app
func seed() -> u64 { return %du64 }
const Dynamic: u64 = seed()
const Step: u64 = %du64
const Alias: u64 = Step
func folded() -> u64 { return Alias }
`, seed, step))
	}
	edit(3, 4)
	write("app_test.kern", `module app
func test_dynamic() { expect(Dynamic == 3u64) }
func test_folded() { expect(folded() == 4u64) }
func test_other() {}
`)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "app.kern")
	expectSelection(t, dev("test"), "full_compile", 3, 0, 0)
	edit(5, 4)
	expectSelection(t, dev("test"), "affected", 0, 1, 2, "dynamic")
	edit(3, 4)
	expectSelection(t, dev("test"), "affected", 1, 0, 2, "dynamic")
	edit(5, 6)
	r := dev("test")
	expectSelection(t, r, "affected", 0, 2, 1, "dynamic", "folded")
	if path := r.Result.Selection.Reasons["app.test_folded"].Path; !slices.Equal(path, []string{"app.test_folded", "app.folded", "app.Alias", "app.Step"}) {
		t.Fatalf("lost folded dependency: %v", path)
	}
}
