package testrun

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/interp"
)

func TestGuideReachesNestedBranches(t *testing.T) {
	mod, tests := lowerTests(t, map[string]string{"a_test.kern": `module m
//! prop:
func test_nested(a: u8, b: u8, c: u8, d: u8) {
    if a == 1u8 {
        if b == 2u8 {
            if c == 3u8 {
                expect(d != 4u8)
            }
        }
    }
}
`}, "debug")
	test := tests[0]
	const seed = 42
	const trials = 500
	run := func(tape []uint64, c *interp.Coverage) bool {
		it := interp.New(mod, test.File, io.Discard, io.Discard)
		it.SetCoverage(c)
		return it.RunTestEntries([]string{test.Name}, test.Name, tape) != 0
	}
	search := func() ([]uint64, GuideStats) {
		g := newGuide(seed)
		for k := uint64(0); k < trials; k++ {
			tape := g.next(test, k)
			var c interp.Coverage
			failed := run(tape, &c)
			g.observe(tape, &c)
			if failed {
				t.Log("failure", k, tape, g.stats())
				return tape, *g.stats()
			}
		}
		t.Fatalf("did not reach nested failure: %+v, corpus %v", g.stats(), g.corpus)
		return nil, GuideStats{}
	}
	got, stats := search()
	if !slices.Equal(got, []uint64{1, 2, 3, 4}) || !run(got, nil) || stats.Mutations == 0 || stats.Corpus < 3 || stats.Edges < stats.Corpus {
		t.Fatalf("%v %+v", got, stats)
	}
	again, other := search()
	if !slices.Equal(got, again) || other != stats {
		t.Fatalf("different rerun: %v %+v", again, other)
	}
	for k := uint64(0); k < trials; k++ {
		if run(test.trial(seed, k), nil) {
			t.Fatalf("ordinary trial %d reached the same failure", k)
		}
	}
}

func TestGuideRetainsOnlyNewEdges(t *testing.T) {
	var src strings.Builder
	src.WriteString("module m\n")
	for i := range maxGuideSeeds + 2 {
		fmt.Fprintf(&src, "func test_%d() {}\n", i)
	}
	mod, tests := lowerTests(t, map[string]string{"a_test.kern": src.String()}, "debug")
	g := newGuide(42)
	for i, test := range tests {
		it := interp.New(mod, test.File, io.Discard, io.Discard)
		var c interp.Coverage
		it.SetCoverage(&c)
		if it.RunEntry(test.Name) != 0 {
			t.Fatal(test.Name)
		}
		if i == 0 {
			g.observe(make([]uint64, maxGuideWords+1), &c)
			if len(g.corpus) != 0 {
				t.Fatal("oversized seed retained")
			}
			continue
		}
		tape := []uint64{uint64(i)}
		g.observe(tape, &c)
		tape[0] = 0
		g.observe(tape, &c)
		if len(g.corpus) != min(i, maxGuideSeeds) || g.corpus[len(g.corpus)-1][0] != uint64(i) {
			t.Fatal(i, g.corpus)
		}
	}
	if g.corpus[0][0] != 2 {
		t.Fatal("oldest seed not evicted")
	}
}

func TestGuideMutationDomains(t *testing.T) {
	tests, ds := find(t, map[string]string{"a_test.kern": `module m
//! prop: range.x=-17..=-9 range.y=10..=10
func test_ranges(x: i8, y: u64, z: bool) {}
`})
	if len(ds) > 0 || len(tests) != 1 {
		t.Fatal(ds)
	}
	test := tests[0]
	g := newGuide(9)
	// A saved regression can omit trailing zero arguments.
	g.corpus = [][]uint64{{247, 10}}
	for k := uint64(0); k < 500; k++ {
		tape := g.next(test, k)
		if len(tape) != 3 || test.outsideRange(tape) != "" || tape[2] > 1 {
			t.Fatal(k, tape)
		}
		if (k < 7 || k%4 == 0) && !slices.Equal(tape, test.trial(g.seed, k)) {
			t.Fatalf("expected fresh trial %d", k)
		}
	}
	g = newGuide(9)
	g.corpus = [][]uint64{nil}
	for k := uint64(7); k < 500; k++ {
		tape := g.next(Test{}, k)
		want := 128
		if k%16 == 8 {
			want = 240
		}
		if len(tape) != want {
			t.Fatal(k, len(tape))
		}
		if k%4 != 0 {
			changes := 0
			for _, v := range tape {
				if v != 0 {
					changes++
				}
			}
			if changes != 1 {
				t.Fatalf("mutation changed %d words", changes)
			}
		}
	}
}
