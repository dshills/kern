package testrun

import (
	"slices"
	"testing"
)

func TestIndependentTrialStreams(t *testing.T) {
	for _, seed := range []uint64{0, 1, 2, 9, 42, ^uint64(0)} {
		for k := uint64(5); k < 100; k++ {
			a := generateTape(seed, k)
			if !slices.Equal(a, generateTape(seed, k)) {
				t.Fatal("unstable trial", seed, k)
			}
			for d := uint64(1); d <= 4; d++ {
				b := generateTape(seed, k+d)
				for shift := 1; shift <= 4; shift++ {
					if slices.Equal(a[shift:128], b[:128-shift]) {
						t.Fatalf("seed %d: trials %d and %d share a stream shifted by %d", seed, k, k+d, shift)
					}
				}
			}
		}
	}
}

func TestManualBoundaries(t *testing.T) {
	maxWord := ^uint64(0)
	for k, want := range [][]uint64{{0, 0}, {1, 1}, {maxWord, maxWord}, {0, maxWord}, {maxWord, 0}} {
		tape := generateTape(1, uint64(k))
		if !slices.Equal(tape[:2], want) {
			t.Fatal(k, tape[:2])
		}
	}
	deep := generateTape(1, 8)
	if len(deep) != 240 || deep[239] == 0 {
		t.Fatal("missing deep choices")
	}
	for i := range deep {
		deep[i] = maxWord
	}
	if len(FormatTape(deep))+1 >= 4096 {
		t.Fatal("tape exceeds series frame")
	}
}

func TestShrinkModuloChoices(t *testing.T) {
	calls := 0
	fails := func(tape []uint64) bool {
		calls++
		if len(tape) != 4 {
			return false
		}
		for i, v := range tape {
			if v == 0 || (v-1)%6 != uint64(i) {
				return false
			}
		}
		return true
	}
	got, _ := shrinkTape([]uint64{0x13, 0x8, 0x39, 0x4c}, fails, 256)
	if !slices.Equal(got, []uint64{1, 2, 3, 4}) || calls > 256 {
		t.Fatalf("got %v after %d probes", got, calls)
	}
}
