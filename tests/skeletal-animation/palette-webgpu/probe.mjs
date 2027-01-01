// Run with node --test tests/skeletal-animation/palette-webgpu/probe.mjs
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import test from 'node:test';
import {SceneRegistry} from '../../../examples/web-graphics/scene-protocol.mjs';

const {chromium} = createRequire(new URL('../../../examples/web-graphics/package.json', import.meta.url))('playwright');
const golden = name => readFileSync(new URL(
  '../../../specs/skeletal-animation/palette/golden/' + name + '.bin', import.meta.url));

// Scalar f64 oracle over the decoded source arrays. Blend affine coefficients
// first, independently of the shader's per-influence point and direction dots.
function reference({vertices, stride}, skin, {rows}, i) {
  const first = skin.joints[4*i] * 12;
  const matrix = Array(12).fill(0);
  for (let k = 4*i; k < 4*i+4; k++) {
    for (let j = 0; j < 12; j++) matrix[j] += skin.weights[k] * rows[12*skin.joints[k]+j];
  }
  const [x,y,z,nx,ny,nz] = vertices.subarray(i*stride, i*stride+6);
  const position = [0,4,8].map(j => matrix[j]*x + matrix[j+1]*y + matrix[j+2]*z + matrix[j+3]);
  const rotate = m => [0,4,8].map(j => m[j]*nx + m[j+1]*ny + m[j+2]*nz);
  let normal = rotate(matrix);
  if (Math.hypot(...normal) < 1e-6) normal = rotate(rows.subarray(first));
  const length = Math.hypot(...normal);
  return {position, normal: normal.map(v => v/length)};
}

function pack({vertices, stride}, {vertexCount, joints, weights}) {
  const data = new Float32Array(16*vertexCount);
  const words = new Uint32Array(data.buffer);
  for (let i = 0; i < vertexCount; i++) {
    const v = vertices.subarray(i*stride, i*stride+6);
    data.set([...v.subarray(0,3), 1, ...v.subarray(3), 0], i*16);
    words.set(joints.subarray(i*4, i*4+4), i*16+8);
    data.set(weights.subarray(i*4, i*4+4), i*16+12);
  }
  return [...words];
}

function cases() {
  const buffers = new Map(), draws = [];
  function buffer(object, encode) {
    if (!buffers.has(object)) buffers.set(object, encode());
    return [...buffers.keys()].indexOf(object);
  }
  for (const sequence of [['lit','lit-pose','blend','cancel'], ['setup','share','single','swap']]) {
    const registry = new SceneRegistry({profile:'PAL1'});
    for (const name of sequence) {
      const derived = name === 'blend' || name === 'cancel';
      const frame = golden(derived ? 'lit-pose' : name);
      if (derived) {
        // Op 21 starts after the frame header. Set joint 1 to identity
        // or a half turn about Y relative to the tilt of joint 0.
        const second = name === 'blend' ? [1,0,0,0, 0,1,0,0, 0,0,1,0]
          : [-.6,0,-.8,3, 0,1,0,0, .8,0,-.6,0];
        second.forEach((v,j) => frame.writeFloatLE(v, 16+20+48+j*4));
      }
      registry.stage(frame).commit();
      const objects = registry.objects;
      for (const leaf of objects.values()) {
        if (leaf.op !== 20) continue;
        const skin = objects.get(leaf.skin), palette = objects.get(leaf.palette);
        const geometry = objects.get(skin.geometry);
        draws.push({
          label: name + '/' + leaf.id,
          vertex: buffer(skin, () => pack(geometry, skin)),
          palette: buffer(palette, () => [...new Uint32Array(palette.rows.buffer,
            palette.rows.byteOffset, palette.rows.length)]),
          expected: Array.from({length:skin.vertexCount}, (_,i) => reference(geometry, skin, palette, i)),
        });
      }
    }
  }
  assert.equal(draws.length, 15);
  return {buffers:[...buffers.values()], draws};
}

async function compute({code, buffers, jobs}) {
  const adapter = await navigator.gpu?.requestAdapter();
  if (!adapter || adapter.info.isFallbackAdapter) throw Error('Hardware WebGPU adapter required');
  const device = await adapter.requestDevice();
  try {
    const keys = ['maxStorageBuffersPerShaderStage','maxStorageBufferBindingSize','maxBufferSize',
      'maxComputeWorkgroupSizeX','maxComputeInvocationsPerWorkgroup','maxComputeWorkgroupsPerDimension'];
    const limits = gpu => Object.fromEntries(keys.map(k => [k,gpu.limits[k]]));
    const {vendor, architecture, device: model, description, isFallbackAdapter} = adapter.info;
    const info = {vendor, architecture, model, description, isFallbackAdapter,
      adapter:limits(adapter), device:limits(device)};
    const size = Math.max(...buffers.map(b => b.length*4));
    const outputSize = jobs.length*3*32;
    const l = device.limits;
    if (l.maxStorageBuffersPerShaderStage < 3 || l.maxStorageBufferBindingSize < size ||
        l.maxBufferSize < Math.max(size, outputSize) || l.maxComputeWorkgroupSizeX < 64 ||
        l.maxComputeInvocationsPerWorkgroup < 64 || l.maxComputeWorkgroupsPerDimension < 1)
      throw Error(JSON.stringify(info));
    device.pushErrorScope('validation');
    const module = device.createShaderModule({code});
    const errors = (await module.getCompilationInfo()).messages.filter(m => m.type === 'error');
    if (errors.length) throw Error(errors.map(m => m.lineNum + ' ' + m.message).join('\n'));
    const pipeline = await device.createComputePipelineAsync({layout:'auto', compute:{module,entryPoint:'deform'}});
    const storage = buffers.map(words => {
      const buffer = device.createBuffer({size:words.length*4,usage:GPUBufferUsage.STORAGE,mappedAtCreation:true});
      new Uint32Array(buffer.getMappedRange()).set(words);
      buffer.unmap();
      return buffer;
    });
    const result = device.createBuffer({size:96,usage:GPUBufferUsage.STORAGE | GPUBufferUsage.COPY_SRC});
    const readback = device.createBuffer({size:outputSize,usage:GPUBufferUsage.COPY_DST | GPUBufferUsage.MAP_READ});
    const encoder = device.createCommandEncoder();
    jobs.forEach(({vertex,palette}, i) => {
      const pass = encoder.beginComputePass();
      pass.setPipeline(pipeline);
      pass.setBindGroup(0, device.createBindGroup({
        layout:pipeline.getBindGroupLayout(0),
        entries:[storage[vertex],storage[palette],result].map((buffer,binding) => ({binding,resource:{buffer}})),
      }));
      pass.dispatchWorkgroups(1);
      pass.end();
      encoder.copyBufferToBuffer(result,0,readback,i*96,96);
    });
    device.queue.submit([encoder.finish()]);
    const error = await device.popErrorScope();
    if (error) throw Error(error.message);
    await readback.mapAsync(GPUMapMode.READ);
    const values = [...new Float32Array(readback.getMappedRange())];
    readback.unmap();
    return {info, values};
  } finally {
    device.destroy();
  }
}

test('PAL1 model-space WebGPU storage readback', {timeout:60000}, async () => {
  const {buffers, draws} = cases();
  const code = readFileSync(new URL('skin.wgsl', import.meta.url),'utf8');
  const browser = await chromium.launch({channel:'chrome',chromiumSandbox:true,args:['--disable-updater-scheduler']});
  try {
    const page = await browser.newPage();
    // Intercept the secure origin locally. No server or network dependency.
    await page.route('https://palette.test/', route => route.fulfill({contentType:'text/html',body:'<!doctype html>'}));
    await page.goto('https://palette.test/');
    const jobs = draws.map(({vertex,palette}) => ({vertex,palette}));
    const {info, values} = await page.evaluate(compute,{code,buffers,jobs});
    console.log(browser.version(),info);
    assert.equal(values.length, draws.length*24);
    const distance = (a,b) => Math.hypot(...a.map((v,i) => v-b[i]));
    const maxima = {};
    draws.forEach(({label,expected},i) => {
      const group = label.split('/')[0];
      const max = maxima[group] ??= {position:0, normal:0, unit:0};
      expected.forEach(({position,normal},j) => {
        const start = (i*3+j)*8;
        const p = values.slice(start,start+3), n = values.slice(start+4,start+7);
        const errors = {position:distance(p,position), normal:distance(n,normal), unit:Math.abs(Math.hypot(...n)-1)};
        for (const [key,value] of Object.entries(errors)) {
          assert.ok(value <= 1e-4, label + ' vertex ' + j + ' ' + key + ' error ' + value);
          max[key] = Math.max(max[key],value);
        }
      });
    });
    console.table(maxima);
  } finally {
    await browser.close();
  }
});
