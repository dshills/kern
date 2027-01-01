struct Vertex {
  point: vec4f,
  normal: vec4f,
  joints: vec4u,
  weights: vec4f,
}
struct Result {
  point: vec4f,
  normal: vec4f,
}
@group(0) @binding(0) var<storage, read> vertices: array<Vertex>;
@group(0) @binding(1) var<storage, read> rows: array<vec4f>;
@group(0) @binding(2) var<storage, read_write> results: array<Result>;

fn transform(joint: u32, v: vec4f) -> vec3f {
  let i = 3u * joint;
  return vec3f(dot(rows[i], v), dot(rows[i+1u], v), dot(rows[i+2u], v));
}

@compute @workgroup_size(64)
fn deform(@builtin(global_invocation_id) id: vec3u) {
  if (id.x >= arrayLength(&vertices)) { return; }
  let v = vertices[id.x];
  var point = vec3f(0);
  var normal = vec3f(0);
  for (var lane = 0u; lane < 4u; lane++) {
    point += v.weights[lane] * transform(v.joints[lane], v.point);
    normal += v.weights[lane] * transform(v.joints[lane], v.normal);
  }
  if (length(normal) < 1e-6) {
    normal = transform(v.joints.x, v.normal);
  }
  results[id.x] = Result(vec4f(point, 1), vec4f(normalize(normal), 0));
}
