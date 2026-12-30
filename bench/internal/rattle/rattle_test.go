package rattle

import (
	"slices"
	"testing"
)

func TestBuildArgs(t *testing.T) {
	libs := []string{"--library-crates", "core,std", "core=core.rti", "std=std.rti"}
	for _, release := range []bool{false, true} {
		want := []string{"build", "--unproved"}
		if release {
			want = append(want, "-O3")
		}
		want = append(want, "--crate-name", "example", "--output", "out", "--library-crates", "core,std",
			"core=core.rti", "std=std.rti", "example=main.rt,core,std")
		if got := BuildArgs("example", "main.rt", "out", libs, release); !slices.Equal(got, want) {
			t.Errorf("release=%v: got %q, want %q", release, got, want)
		}
	}
}
