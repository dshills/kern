package tests

import "testing"

func TestRefineWeldSeam(t *testing.T) {
	if got := interpretProgram(t, "refine_weld.kern", refineWeldDriver); len(got) != 0 {
		t.Fatalf("seam checks failed:\n%s", got)
	}
}

const refineWeldDriver = `module t
import "std/mesh"
import "std/refine"
import "std/scene"

func check(label: view[]u8, ok: bool) {
    if !ok { print_str(label); println() }
}

func split(join: bool) -> Result[usize, mesh.Error] {
    a := scene.xyz(0.0f32, 0.0f32, 0.0f32)
    b := scene.xyz(2.0f32, 0.0f32, 0.0f32)
    front := scene.xyz(0.0f32, 0.0f32, 1.0f32)
    top := scene.xyz(0.0f32, 1.0f32, 0.0f32)
    vertices := [
        scene.vertex(a, front), scene.vertex(b, front), scene.vertex(top, front),
        scene.vertex(b, top), scene.vertex(a, top), scene.vertex(front, top)
    ]
    var uvs: [6]scene.Vec2 = zero()
    uvs[1usize].x = 1.0f32
    uvs[3usize] = scene.Vec2 { x: 1.0f32, y: 1.0f32 }
    uvs[4usize].y = 1.0f32
    indices := [0u32, 1u32, 2u32, 3u32, 4u32, 5u32]
    if join {
        var groups: [6]u32 = zero()
        var keys: [6]mesh.Key = zero()
        count := mesh.weld(vertices, groups, keys)?
        check("weld positions", count == 4usize)
        for k in 0usize..6usize { indices[k] = groups[usize(indices[k])] }
    }

    var work: [6]refine.Side = zero()
    var fine: [12]scene.Vertex = zero()
    var faces: [24]u32 = zero()
    var texture: [12]scene.Vec2 = zero()
    r := refine.subdivide(vertices, indices, fine, faces, work)?
    refine.subdivide_uvs(uvs, work[0usize:r.size.midpoints], texture)?

    // The seam is the first edge of each triangle, traversed in opposite directions.
    p := usize(faces[1usize])
    q := usize(faces[13usize])
    check("midpoint positions", fine[p].position == scene.xyz(1.0f32, 0.0f32, 0.0f32) && fine[q].position == fine[p].position)
    check("first normal", fine[p].normal == front)
    check("first UV", texture[p] == scene.Vec2 { x: 0.5f32, y: 0.0f32 })
    if join {
        check("shared midpoint", p == q)
        check("first attributes retained", fine[0usize] == vertices[0usize] && fine[1usize] == vertices[1usize])
        check("first UVs retained", texture[0usize] == uvs[0usize] && texture[1usize] == uvs[1usize])
        check("first corners", faces[12usize] == 1u32 && faces[16usize] == 0u32)
        for k in 3usize..5usize {
            check("unused copy retained", fine[k] == vertices[k] && texture[k] == uvs[k])
        }
        for i in faces { check("unused copies referenced", i != 3u32 && i != 4u32) }
    } else {
        check("separate midpoints", p != q)
        check("second normal", fine[q].normal == top)
        check("second UV", texture[q] == scene.Vec2 { x: 0.5f32, y: 1.0f32 })
    }
    return Ok(r.size.vertices)
}

func main() -> i32 {
    for join in [false, true] {
        match split(join) {
            Ok(n) => check("vertex count", (join && n == 11usize) || (!join && n == 12usize))
            Err(e) => return 1i32
        }
    }
    return 0i32
}
`
