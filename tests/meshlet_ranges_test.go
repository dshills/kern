package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/source"
)

func TestMeshletRanges(t *testing.T) {
	const name = "meshlet_ranges_test.kern"
	const want = "ranges\n"
	if got := string(interpretProgram(t, name, meshletRangesProgram)); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	files := []*source.File{{Name: name, Bytes: []byte(meshletRangesProgram)}}
	for _, level := range []string{"debug", "release"} {
		t.Run(level, func(t *testing.T) {
			nativeRunOpt(t, files, header{}, []byte(want), nil, 0, level)
		})
	}
}

const meshletRangesProgram = `module t
import "std/frustum"
import "std/linalg"
import "std/meshlet"

func require(ok: bool) { if !ok { trap() } }

func patterns(f: frustum.Frustum) {
    var cs: [5]meshlet.Cluster = zero()
    var ranges: [3]meshlet.IndexRange = zero()
    match meshlet.visible_ranges(cs[0usize:0usize], 0usize, f, ranges[0usize:0usize]) {
        Ok(n) => require(n == 0usize)
        Err(e) => trap()
    }
    // All masks, including boundary contact, unequal spans and a trailing run.
    for mask in 0usize..32usize {
        for i in 0usize..5usize {
            cs[i].index_offset = 3usize * i * (i + 1usize) / 2usize
            cs[i].triangle_count = i + 1usize
            cs[i].bounds.min.x = 2.0f64
            cs[i].bounds.max.x = 3.0f64
            if (mask & (1usize << u32(i))) != 0usize { cs[i].bounds.min.x = 1.0f64 }
        }
        var covered: [45]bool = zero()
        match meshlet.visible_ranges(cs, 45usize, f, ranges) {
            Err(e) => trap()
            Ok(n) => {
                end := 0usize
                for j in 0usize..n {
                    r := ranges[j]
                    require(r.count > 0usize && (j == 0usize || r.first > end))
                    end = r.first + r.count
                    for k in r.first..end { covered[k] = true }
                }
                for c in cs {
                    visible := f.intersects_aabb(c.bounds)
                    for k in c.index_offset..(c.index_offset + 3usize * c.triangle_count) {
                        require(covered[k] == visible)
                    }
                }
                if mask == 0usize { require(n == 0usize) }
                if mask == 31usize { require(n == 1usize && ranges[0usize].count == 45usize) }
                // Exact capacity must also work, including zero.
                match meshlet.visible_ranges(cs, 45usize, f, ranges[0usize:n]) {
                    Err(e) => trap()
                    Ok(m) => require(m == n)
                }
            }
        }
    }
}

func errors(f: frustum.Frustum) {
    for k in 0usize..8usize {
        var cs: [3]meshlet.Cluster = zero()
        for i in 0usize..3usize {
            cs[i].index_offset = 3usize * i
            cs[i].triangle_count = 1usize
        }
        cs[1usize].bounds.min.x = 2.0f64
        cs[1usize].bounds.max.x = 2.0f64
        camera := f
        size := 9usize
        if k == 0usize { camera = zero() }
        if k == 1usize { cs[2usize].bounds.min.x = 1.0f64 }
        if k == 2usize { cs[2usize].index_offset = 3usize }
        if k == 3usize { cs[2usize].index_offset = 9usize }
        if k == 4usize { cs[2usize].triangle_count = 0usize }
        if k == 5usize { cs[2usize].triangle_count = truncate[usize](18446744073709551615u64) }
        if k == 6usize { size = 12usize }
        var ranges: [1]meshlet.IndexRange = zero()
        ranges[0usize].first = 99usize
        match meshlet.visible_ranges(cs, size, camera, ranges) {
            Ok(n) => trap()
            Err(e) => {
                match e {
                    InvalidFrustum => require(k == 0usize)
                    InvalidBounds => require(k == 1usize)
                    InvalidPartition => require(k >= 2usize && k <= 6usize)
                    Capacity => require(k == 7usize)
                }
            }
        }
        require(ranges[0usize].first == 99usize && ranges[0usize].count == 0usize)
    }
}

func main() -> i32 {
    match frustum.Frustum.from_matrix_webgl(linalg.Mat4.identity()) {
        Err(e) => trap()
        Ok(f) => {
            patterns(f)
            errors(f)
        }
    }
    print_str("ranges"); println()
    return 0i32
}
`
