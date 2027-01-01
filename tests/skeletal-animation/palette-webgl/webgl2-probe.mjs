// Isolated WebGL 2 P7 feasibility probe for PAL1 skeletal palette skinning.
//
// Uploads PAL1 palettes (3 consecutive f32 vec4 rows per joint) verbatim into
// 3 x J RGBA32F textures, samples them via vertex-stage texelFetch(), and
// captures model- and world-space deformed positions, normals, and tangents
// through WebGL 2 transform feedback for exact comparison against CPU truth.
//
// Runs directly in Chrome as a plain ES module with zero build dependencies.

import {collectSkinnedDraws} from './reference.mjs';

const FLOATS_PER_OUTPUT = 20; // modelPos(3), modelNormal(3), worldPos(3), worldNormal(3), modelTangent(4), worldTangent(4)
const TF_VARYINGS = [
  'vModelPos',
  'vModelNormal',
  'vWorldPos',
  'vWorldNormal',
  'vModelTangent',
  'vWorldTangent',
];

const VERTEX_SOURCE = `#version 300 es
precision highp float;
precision highp int;

layout(location = 0) in vec3 aPosition;
layout(location = 1) in vec3 aNormal;
layout(location = 2) in vec4 aTangent;
layout(location = 3) in uvec4 aJoints;
layout(location = 4) in vec4 aWeights;

uniform highp sampler2D uPalette;
uniform mat4 uWorld;
uniform mat3 uWorldNormal;

out vec3 vModelPos;
out vec3 vModelNormal;
out vec3 vWorldPos;
out vec3 vWorldNormal;
out vec4 vModelTangent;
out vec4 vWorldTangent;

const float CANCELLED = 1e-6;

vec3 anyPerpendicular(vec3 n) {
  vec3 a = abs(n);
  vec3 axis = (a.x <= a.y && a.x <= a.z) ? vec3(1.0, 0.0, 0.0)
            : (a.y <= a.z)               ? vec3(0.0, 1.0, 0.0)
                                         : vec3(0.0, 0.0, 1.0);
  return normalize(axis - n * dot(axis, n));
}

void main() {
  float wSum = aWeights.x + aWeights.y + aWeights.z + aWeights.w;
  vec4 w = aWeights / wSum;

  // PAL1 canonical ordering puts the dominant (highest-weight, lowest-index on
  // tie) active joint in lane 0. Keep its rows for R3 cancellation fallback.
  int j0 = int(aJoints.x);
  vec4 d0 = texelFetch(uPalette, ivec2(0, j0), 0);
  vec4 d1 = texelFetch(uPalette, ivec2(1, j0), 0);
  vec4 d2 = texelFetch(uPalette, ivec2(2, j0), 0);

  vec4 b0 = w.x * d0;
  vec4 b1 = w.x * d1;
  vec4 b2 = w.x * d2;

  if (w.y > 0.0) {
    int j1 = int(aJoints.y);
    b0 += w.y * texelFetch(uPalette, ivec2(0, j1), 0);
    b1 += w.y * texelFetch(uPalette, ivec2(1, j1), 0);
    b2 += w.y * texelFetch(uPalette, ivec2(2, j1), 0);
  }
  if (w.z > 0.0) {
    int j2 = int(aJoints.z);
    b0 += w.z * texelFetch(uPalette, ivec2(0, j2), 0);
    b1 += w.z * texelFetch(uPalette, ivec2(1, j2), 0);
    b2 += w.z * texelFetch(uPalette, ivec2(2, j2), 0);
  }
  if (w.w > 0.0) {
    int j3 = int(aJoints.w);
    b0 += w.w * texelFetch(uPalette, ivec2(0, j3), 0);
    b1 += w.w * texelFetch(uPalette, ivec2(1, j3), 0);
    b2 += w.w * texelFetch(uPalette, ivec2(2, j3), 0);
  }

  vec4 p4 = vec4(aPosition, 1.0);
  vModelPos = vec3(dot(b0, p4), dot(b1, p4), dot(b2, p4));

  vec3 rawN = vec3(dot(b0.xyz, aNormal), dot(b1.xyz, aNormal), dot(b2.xyz, aNormal));
  float nLen = length(rawN);
  if (nLen >= CANCELLED) {
    vModelNormal = rawN / nLen;
  } else {
    vec3 domN = vec3(dot(d0.xyz, aNormal), dot(d1.xyz, aNormal), dot(d2.xyz, aNormal));
    vModelNormal = normalize(domN);
  }

  vec3 bindT = aTangent.xyz;
  vec3 rawT = vec3(dot(b0.xyz, bindT), dot(b1.xyz, bindT), dot(b2.xyz, bindT));
  vec3 turnedT = length(rawT) >= CANCELLED
    ? rawT
    : vec3(dot(d0.xyz, bindT), dot(d1.xyz, bindT), dot(d2.xyz, bindT));
  vec3 flatT = turnedT - vModelNormal * dot(turnedT, vModelNormal);
  float fLen = length(flatT);
  vec3 modelTxyz = fLen >= CANCELLED ? (flatT / fLen) : anyPerpendicular(vModelNormal);
  vModelTangent = vec4(modelTxyz, aTangent.w);

  // Apply actor world and normal transforms separately, once.
  vWorldPos = (uWorld * vec4(vModelPos, 1.0)).xyz;
  vWorldNormal = normalize(uWorldNormal * vModelNormal);

  vec3 worldTdir = mat3(uWorld) * modelTxyz;
  vec3 worldTflat = worldTdir - vWorldNormal * dot(worldTdir, vWorldNormal);
  float wtLen = length(worldTflat);
  vec3 worldTxyz = wtLen >= CANCELLED ? (worldTflat / wtLen) : anyPerpendicular(vWorldNormal);
  vWorldTangent = vec4(worldTxyz, aTangent.w);
}
`;

const FRAGMENT_SOURCE = `#version 300 es
precision highp float;
void main() {}
`;

export function inspectBackend(gl) {
  const debugExt = gl.getExtension('WEBGL_debug_renderer_info');
  const floatLinearExt = gl.getExtension('OES_texture_float_linear');
  const colorBufferFloatExt = gl.getExtension('EXT_color_buffer_float');
  return {
    backend: 'webgl2',
    version: gl.getParameter(gl.VERSION),
    shadingLanguageVersion: gl.getParameter(gl.SHADING_LANGUAGE_VERSION),
    vendor: gl.getParameter(gl.VENDOR),
    renderer: gl.getParameter(gl.RENDERER),
    unmaskedVendor: debugExt ? gl.getParameter(debugExt.UNMASKED_VENDOR_WEBGL) : null,
    unmaskedRenderer: debugExt ? gl.getParameter(debugExt.UNMASKED_RENDERER_WEBGL) : null,
    extensions: {
      debugRendererInfo: Boolean(debugExt),
      textureFloatLinear: Boolean(floatLinearExt),
      colorBufferFloat: Boolean(colorBufferFloatExt),
    },
    limits: {
      maxVertexTextureImageUnits: gl.getParameter(gl.MAX_VERTEX_TEXTURE_IMAGE_UNITS),
      maxCombinedTextureImageUnits: gl.getParameter(gl.MAX_COMBINED_TEXTURE_IMAGE_UNITS),
      maxTextureSize: gl.getParameter(gl.MAX_TEXTURE_SIZE),
      maxVertexAttribs: gl.getParameter(gl.MAX_VERTEX_ATTRIBS),
      maxVertexUniformVectors: gl.getParameter(gl.MAX_VERTEX_UNIFORM_VECTORS),
      maxUniformBlockSize: gl.getParameter(gl.MAX_UNIFORM_BLOCK_SIZE),
      maxTransformFeedbackInterleavedComponents: gl.getParameter(gl.MAX_TRANSFORM_FEEDBACK_INTERLEAVED_COMPONENTS),
      maxTransformFeedbackSeparateAttribs: gl.getParameter(gl.MAX_TRANSFORM_FEEDBACK_SEPARATE_ATTRIBS),
      maxTransformFeedbackSeparateComponents: gl.getParameter(gl.MAX_TRANSFORM_FEEDBACK_SEPARATE_COMPONENTS),
    },
  };
}

export function createPaletteProbe(canvas) {
  const gl = canvas.getContext('webgl2', {alpha: false, antialias: false});
  if (!gl) throw Error('WebGL 2 is unavailable');
  while (gl.getError() !== gl.NO_ERROR);

  const info = inspectBackend(gl);
  const live = {
    buffers: new Set(),
    textures: new Set(),
    vaos: new Set(),
    transformFeedbacks: new Set(),
    programs: new Set(),
  };

  function checkError(step) {
    const err = gl.getError();
    if (err !== gl.NO_ERROR) throw Error(`WebGL 2 error 0x${err.toString(16)} during ${step}`);
  }

  function alive(obj, label) {
    if (!obj) throw Error(`WebGL 2 failed to create ${label}`);
    return obj;
  }

  function createBuffer() {
    const b = alive(gl.createBuffer(), 'buffer');
    live.buffers.add(b);
    return b;
  }
  function deleteBuffer(b) {
    if (!b) return;
    live.buffers.delete(b);
    gl.deleteBuffer(b);
  }
  function createTexture() {
    const t = alive(gl.createTexture(), 'texture');
    live.textures.add(t);
    return t;
  }
  function deleteTexture(t) {
    if (!t) return;
    live.textures.delete(t);
    gl.deleteTexture(t);
  }
  function createVAO() {
    const v = alive(gl.createVertexArray(), 'vertex array');
    live.vaos.add(v);
    return v;
  }
  function deleteVAO(v) {
    if (!v) return;
    live.vaos.delete(v);
    gl.deleteVertexArray(v);
  }

  function buildProgram() {
    const program = alive(gl.createProgram(), 'program');
    live.programs.add(program);
    const shaders = [];
    try {
      for (const [type, source] of [[gl.VERTEX_SHADER, VERTEX_SOURCE], [gl.FRAGMENT_SHADER, FRAGMENT_SOURCE]]) {
        const shader = alive(gl.createShader(type), 'shader');
        shaders.push(shader);
        gl.shaderSource(shader, source);
        gl.compileShader(shader);
        if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
          throw Error('WebGL 2 shader compile failed:\n' + gl.getShaderInfoLog(shader));
        }
        gl.attachShader(program, shader);
      }
      gl.transformFeedbackVaryings(program, TF_VARYINGS, gl.INTERLEAVED_ATTRIBS);
      gl.linkProgram(program);
      if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
        throw Error('WebGL 2 program link failed:\n' + gl.getProgramInfoLog(program));
      }
    } finally {
      for (const shader of shaders) gl.deleteShader(shader);
    }
    return {
      program,
      uPalette: gl.getUniformLocation(program, 'uPalette'),
      uWorld: gl.getUniformLocation(program, 'uWorld'),
      uWorldNormal: gl.getUniformLocation(program, 'uWorldNormal'),
    };
  }

  const prog = buildProgram();
  // Default generic tangent when a geometry lacks tangent attributes (stride 6 or 8).
  gl.vertexAttrib4f(2, 1, 0, 0, 1);
  const tf = alive(gl.createTransformFeedback(), 'transform feedback');
  live.transformFeedbacks.add(tf);
  const tfBuffer = createBuffer();
  let tfCapacityBytes = 0;

  const geometries = new Map();
  const skins = new Map();
  const palettes = new Map();
  const leaves = new Map();
  let tick = 0;
  let disposed = false;

  function syncGeometry(record, uploads) {
    let item = geometries.get(record.id);
    if (!item) {
      item = {buffer: createBuffer()};
      geometries.set(record.id, item);
    }
    item.tick = tick;
    if (item.record !== record) {
      gl.bindVertexArray(null);
      gl.bindBuffer(gl.ARRAY_BUFFER, item.buffer);
      gl.bufferData(gl.ARRAY_BUFFER, record.vertices, gl.STATIC_DRAW);
      gl.bindBuffer(gl.ARRAY_BUFFER, null);
      item.record = record;
      uploads.geometryUploads++;
    }
    return item;
  }

  function syncSkin(record, uploads) {
    let item = skins.get(record.id);
    if (!item) {
      item = {jointsBuffer: createBuffer(), weightsBuffer: createBuffer()};
      skins.set(record.id, item);
    }
    item.tick = tick;
    if (item.record !== record) {
      gl.bindVertexArray(null);
      gl.bindBuffer(gl.ARRAY_BUFFER, item.jointsBuffer);
      gl.bufferData(gl.ARRAY_BUFFER, record.joints, gl.STATIC_DRAW);
      gl.bindBuffer(gl.ARRAY_BUFFER, item.weightsBuffer);
      gl.bufferData(gl.ARRAY_BUFFER, record.weights, gl.STATIC_DRAW);
      gl.bindBuffer(gl.ARRAY_BUFFER, null);
      item.record = record;
      uploads.skinUploads++;
    }
    return item;
  }

  function syncPalette(record, uploads) {
    let item = palettes.get(record.id);
    if (!item) {
      const texture = createTexture();
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, texture);
      // RGBA32F is not linear-filterable in core WebGL 2. NEAREST + CLAMP_TO_EDGE
      // with immutable single-level storage guarantees texture completeness for texelFetch.
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA32F, 3, record.jointCount);
      gl.bindTexture(gl.TEXTURE_2D, null);
      item = {texture, jointCount: record.jointCount, revision: null};
      palettes.set(record.id, item);
    }
    if (item.jointCount !== record.jointCount) {
      throw Error(`Palette ${record.id} joint count changed from ${item.jointCount} to ${record.jointCount}`);
    }
    item.tick = tick;
    if (item.revision !== record.revision) {
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, item.texture);
      gl.pixelStorei(gl.UNPACK_ALIGNMENT, 4);
      gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, 3, record.jointCount, gl.RGBA, gl.FLOAT, record.rows);
      gl.bindTexture(gl.TEXTURE_2D, null);
      item.revision = record.revision;
      uploads.paletteUploads++;
      uploads.paletteBytesUploaded += record.rows.byteLength;
    }
    return item;
  }

  function syncLeaf(node, geomItem, skinItem) {
    let item = leaves.get(node.id);
    if (!item) {
      item = {vao: createVAO()};
      leaves.set(node.id, item);
    }
    item.tick = tick;
    const stride = geomItem.record.stride;
    if (item.geometry !== geomItem.record || item.skin !== skinItem.record) {
      gl.bindVertexArray(item.vao);
      gl.bindBuffer(gl.ARRAY_BUFFER, geomItem.buffer);
      gl.enableVertexAttribArray(0);
      gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 4 * stride, 0);
      gl.enableVertexAttribArray(1);
      gl.vertexAttribPointer(1, 3, gl.FLOAT, false, 4 * stride, 12);
      if (stride === 12) {
        gl.enableVertexAttribArray(2);
        gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 4 * stride, 32);
      } else {
        gl.disableVertexAttribArray(2);
      }

      gl.bindBuffer(gl.ARRAY_BUFFER, skinItem.jointsBuffer);
      gl.enableVertexAttribArray(3);
      gl.vertexAttribIPointer(3, 4, gl.UNSIGNED_SHORT, 0, 0);

      gl.bindBuffer(gl.ARRAY_BUFFER, skinItem.weightsBuffer);
      gl.enableVertexAttribArray(4);
      gl.vertexAttribPointer(4, 4, gl.FLOAT, false, 0, 0);

      gl.bindVertexArray(null);
      gl.bindBuffer(gl.ARRAY_BUFFER, null);
      item.geometry = geomItem.record;
      item.skin = skinItem.record;
    }
    return item;
  }

  function ensureTFBuffer(byteLength) {
    if (byteLength <= tfCapacityBytes) return;
    gl.bindBuffer(gl.TRANSFORM_FEEDBACK_BUFFER, tfBuffer);
    gl.bufferData(gl.TRANSFORM_FEEDBACK_BUFFER, byteLength, gl.STREAM_READ);
    gl.bindBuffer(gl.TRANSFORM_FEEDBACK_BUFFER, null);
    tfCapacityBytes = byteLength;
  }

  function sweep(all) {
    for (const [id, item] of leaves) {
      if (all || item.tick !== tick) {
        deleteVAO(item.vao);
        leaves.delete(id);
      }
    }
    for (const [id, item] of skins) {
      if (all || item.tick !== tick) {
        deleteBuffer(item.jointsBuffer);
        deleteBuffer(item.weightsBuffer);
        skins.delete(id);
      }
    }
    for (const [id, item] of geometries) {
      if (all || item.tick !== tick) {
        deleteBuffer(item.buffer);
        geometries.delete(id);
      }
    }
    for (const [id, item] of palettes) {
      if (all || item.tick !== tick) {
        deleteTexture(item.texture);
        palettes.delete(id);
      }
    }
  }

  function liveCounts() {
    return {
      buffers: live.buffers.size,
      textures: live.textures.size,
      vaos: live.vaos.size,
      transformFeedbacks: live.transformFeedbacks.size,
      programs: live.programs.size,
    };
  }

  function deformScene(objects) {
    if (disposed) throw Error('WebGL 2 palette probe is disposed');
    tick++;
    const uploads = {
      geometryUploads: 0,
      skinUploads: 0,
      paletteUploads: 0,
      paletteBytesUploaded: 0,
    };
    const draws = collectSkinnedDraws(objects);
    const results = [];

    gl.useProgram(prog.program);
    gl.uniform1i(prog.uPalette, 0);

    for (const draw of draws) {
      const {node, skin, palette, geometry, world, worldNormal} = draw;
      const geomItem = syncGeometry(geometry, uploads);
      const skinItem = syncSkin(skin, uploads);
      const palItem = syncPalette(palette, uploads);
      const leafItem = syncLeaf(node, geomItem, skinItem);

      const vertexCount = skin.vertexCount;
      const outFloats = vertexCount * FLOATS_PER_OUTPUT;
      const outBytes = outFloats * 4;
      ensureTFBuffer(outBytes);

      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, palItem.texture);
      gl.uniformMatrix4fv(prog.uWorld, false, world);
      gl.uniformMatrix3fv(prog.uWorldNormal, false, worldNormal);

      gl.bindVertexArray(leafItem.vao);
      gl.bindTransformFeedback(gl.TRANSFORM_FEEDBACK, tf);
      gl.bindBufferRange(gl.TRANSFORM_FEEDBACK_BUFFER, 0, tfBuffer, 0, outBytes);

      gl.enable(gl.RASTERIZER_DISCARD);
      gl.beginTransformFeedback(gl.POINTS);
      gl.drawArrays(gl.POINTS, 0, vertexCount);
      gl.endTransformFeedback();
      gl.disable(gl.RASTERIZER_DISCARD);

      gl.bindBufferBase(gl.TRANSFORM_FEEDBACK_BUFFER, 0, null);
      gl.bindTransformFeedback(gl.TRANSFORM_FEEDBACK, null);
      gl.bindVertexArray(null);
      gl.bindTexture(gl.TEXTURE_2D, null);

      const readback = new Float32Array(outFloats);
      gl.bindBuffer(gl.COPY_READ_BUFFER, tfBuffer);
      gl.getBufferSubData(gl.COPY_READ_BUFFER, 0, readback);
      gl.bindBuffer(gl.COPY_READ_BUFFER, null);
      checkError(`deform leaf ${node.id}`);

      const hasTangent = geometry.stride === 12;
      const vertices = new Array(vertexCount);
      for (let i = 0; i < vertexCount; i++) {
        const o = i * FLOATS_PER_OUTPUT;
        vertices[i] = {
          modelPos: [readback[o], readback[o + 1], readback[o + 2]],
          modelNormal: [readback[o + 3], readback[o + 4], readback[o + 5]],
          worldPos: [readback[o + 6], readback[o + 7], readback[o + 8]],
          worldNormal: [readback[o + 9], readback[o + 10], readback[o + 11]],
          modelTangent: hasTangent
            ? [readback[o + 12], readback[o + 13], readback[o + 14], readback[o + 15]]
            : null,
          worldTangent: hasTangent
            ? [readback[o + 16], readback[o + 17], readback[o + 18], readback[o + 19]]
            : null,
        };
      }
      results.push({
        id: node.id,
        vertexCount,
        stride: geometry.stride,
        hasTangent,
        vertices,
      });
    }

    gl.useProgram(null);
    sweep(false);
    checkError('sweep');

    return {
      draws: results,
      uploads,
      liveResources: liveCounts(),
    };
  }

  function dispose() {
    if (disposed) return liveCounts();
    disposed = true;
    sweep(true);
    gl.useProgram(null);
    gl.bindVertexArray(null);
    gl.bindTransformFeedback(gl.TRANSFORM_FEEDBACK, null);
    gl.deleteTransformFeedback(tf);
    live.transformFeedbacks.delete(tf);
    deleteBuffer(tfBuffer);
    gl.deleteProgram(prog.program);
    live.programs.delete(prog.program);
    checkError('dispose');
    return liveCounts();
  }

  checkError('init');
  return {
    info,
    deformScene,
    liveCounts,
    dispose,
  };
}
