package tests

import (
	"os"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/source"
)

func TestMeshlet(t *testing.T) {
	const name = "meshlet_test.kern"
	const want = "packed\nfull byte\nerrors\n"
	if got := string(interpretProgram(t, name, meshletProgram)); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	files := []*source.File{{Name: name, Bytes: []byte(meshletProgram)}}
	for _, level := range []string{"debug", "release"} {
		t.Run(level, func(t *testing.T) {
			nativeRunOpt(t, files, header{}, []byte(want), nil, 0, level)
		})
	}
}

func TestMeshletDocs(t *testing.T) {
	doc, err := os.ReadFile("../docs/meshlet.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "\n```kern\n")
	code, tail, closed := strings.Cut(rest, "\n```\n")
	if !ok || !closed || strings.Contains(tail, "```kern") {
		t.Fatal("expected one fenced Kern example")
	}
	interpretProgram(t, "meshlet_doc.kern", code+"\n")
}

const meshletProgram = `module t
import "std/meshlet"
import "std/scene"
import "std/geometry"

func require(ok: bool) { if !ok { trap() } }

func packed() {
    var vs: [6]scene.Vertex = zero()
    for i in 0usize..6usize {
        x := f32(i)
        vs[i].position = scene.xyz(x, -x, x*x)
    }
    // The repeated new corner fits exactly. Split first on vertex count,
    // then on triangle count despite all three vertices being reusable.
    ids := [3u32,1u32,2u32, 4u32,4u32,3u32, 2u32,0u32,5u32, 5u32,2u32,0u32, 0u32,5u32,2u32, 0u32,0u32,0u32]
    expected := [3u32,1u32,2u32,4u32, 2u32,0u32,5u32, 0u32]
    var clusters: [3]meshlet.Cluster = zero()
    var remap: [8]u32 = zero()
    var local: [18]u8 = zero()
    var work: [6]usize = zero()
    for i in 0usize..6usize { work[i] = 999usize }
    for repeat in 0usize..2usize {
        limits := meshlet.Limits { vertices: 4usize, triangles: 3usize }
        match meshlet.build(vs, ids, limits, clusters, remap, local, work) {
            Err(e) => trap()
            Ok(n) => {
                require(n.clusters == 3usize && n.vertices == 8usize)
                for j in 0usize..n.vertices { require(remap[j] == expected[j]) }
                offset := 0usize
                base := 0usize
                for k in 0usize..n.clusters {
                    c := clusters[k]
                    require(c.index_offset == offset && c.vertex_offset == base)
                    require(c.vertex_count <= limits.vertices && c.triangle_count <= limits.triangles)
                    require(c.bounds.valid())
                    for j in 0usize..(3usize*c.triangle_count) {
                        slot := usize(local[offset + j])
                        require(slot < c.vertex_count)
                        id := remap[base + slot]
                        require(id == ids[offset + j])
                        x := f64(id)
                        require(c.bounds.contains(geometry.vec3(x, -x, x*x)))
                    }
                    offset = offset + 3usize*c.triangle_count
                    base = base + c.vertex_count
                }
                require(offset == len(ids) && base == n.vertices)
                box := clusters[0usize].bounds
                require(box.min.x == 1.0f64 && box.max.x == 4.0f64)
                require(box.min.y == -4.0f64 && box.max.y == -1.0f64)
                require(box.min.z == 1.0f64 && box.max.z == 16.0f64)
                require(clusters[2usize].bounds.max.x == 0.0f64)
            }
        }
    }
}

func full_byte() {
    var vs: [257]scene.Vertex = zero()
    var ids: [258]u32 = zero()
    for i in 0usize..256usize { ids[i] = u32(i) }
    var cs: [2]meshlet.Cluster = zero()
    var remap: [258]u32 = zero()
    var local: [258]u8 = zero()
    var work: [257]usize = zero()
    limits := meshlet.Limits { vertices: 256usize, triangles: 99usize }
    match meshlet.build(vs, ids, limits, cs, remap, local, work) {
        Err(e) => trap()
        Ok(n) => {
            require(n.clusters == 1usize && n.vertices == 256usize)
            require(local[255usize] == 255u8 && local[256usize] == 0u8)
        }
    }
    ids[256usize] = 256u32
    match meshlet.build(vs, ids, limits, cs, remap, local, work) {
        Err(e) => trap()
        Ok(n) => require(n.clusters == 2usize && n.vertices == 258usize && cs[1usize].index_offset == 255usize)
    }
}

func errors() {
    var vs: [3]scene.Vertex = zero()
    ids := [0u32,1u32,2u32,2u32,1u32,0u32]
    var cs: [2]meshlet.Cluster = zero()
    var remap: [6]u32 = zero()
    var local: [6]u8 = zero()
    var work: [3]usize = zero()
    cs[0usize].vertex_count = 99usize
    remap[0usize] = 99u32
    local[0usize] = 99u8
    for k in 0usize..11usize {
        limits := meshlet.Limits { vertices: 3usize, triangles: 1usize }
        nc := 2usize
        nr := 6usize
        nl := 6usize
        nw := 3usize
        ni := 6usize
        if k == 0usize { nc = 1usize }
        if k == 1usize { nr = 5usize }
        if k == 2usize { nl = 5usize }
        if k == 3usize { nw = 2usize }
        if k == 4usize { limits.vertices = 2usize }
        if k == 5usize { limits.vertices = 257usize }
        if k == 6usize { limits.triangles = 0usize }
        if k == 7usize { ni = 5usize }
        if k == 8usize { ids[5usize] = 3u32 }
        if k == 9usize { ids[5usize] = 0u32; vs[2usize].position.y = 1.0f32 / 0.0f32 }
        if k == 10usize { vs[2usize].position.y = 0.0f32 / 0.0f32 }
        match meshlet.build(vs, ids[0usize:ni], limits, cs[0usize:nc], remap[0usize:nr], local[0usize:nl], work[0usize:nw]) {
            Ok(n) => trap()
            Err(e) => {
                match e {
                    Capacity => require(k < 4usize)
                    InvalidLimits => require(k >= 4usize && k <= 6usize)
                    Length => require(k == 7usize)
                    Index => require(k == 8usize)
                    NonFinite => require(k >= 9usize)
                }
            }
        }
        require(cs[0usize].vertex_count == 99usize && remap[0usize] == 99u32 && local[0usize] == 99u8)
    }
    limits := meshlet.Limits { vertices: 3usize, triangles: 1usize }
    match meshlet.build(vs[0usize:0usize], ids[0usize:0usize], limits, cs, remap, local, work) {
        Err(e) => trap()
        Ok(n) => require(n.clusters == 0usize && n.vertices == 0usize)
    }
}

func main() -> i32 {
    packed()
    print_str("packed"); println()
    full_byte()
    print_str("full byte"); println()
    errors()
    print_str("errors"); println()
    return 0i32
}
`
