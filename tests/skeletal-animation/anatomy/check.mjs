import fs from "node:fs";
import assert from "node:assert/strict";

const { instance: { exports: e } } = await WebAssembly.instantiate(
    fs.readFileSync(process.argv[2]), { env: { kern_trap(...args) { throw Error(args); } } });
const bytes = e.bytes();
assert(bytes < 1.5 * 1024 ** 2);
const base = e.memory.grow(Math.ceil(bytes / 65536)) * 65536;
const count = e.generate(base);
assert(count > 0, "invalid hierarchy or bind pose deformation");
const buffer = e.memory.buffer;
const vertices = new Float32Array(buffer, base, 16000 * 6);
const tags = new Uint8Array(buffer, base + vertices.byteLength, 16000);
const indices = new Uint32Array(buffer, tags.byteOffset + tags.byteLength, 96000);
const offset = indices.byteOffset + indices.byteLength;
const parts = Array.from({length: 5}, (_, i) => {
    const addr = offset + i * 28;
    const [v, n, start, size] = new Uint32Array(buffer, addr, 4);
    const color = [...new Float32Array(buffer, addr + 16, 3)];
    return {v, n, start, size, color};
});
const pos = i => vertices.slice(i*6, i*6+3);
const norm = i => vertices.slice(i*6+3, i*6+6);
const sub = (a,b) => a.map((v,k) => v-b[k]);
const dot = (a,b) => a.reduce((sum,v,k) => sum+v*b[k],0);
const cross = (a,b) => a.map((_,k) => a[(k+1)%3]*b[(k+2)%3]-a[(k+2)%3]*b[(k+1)%3]);
// Match duplicate part boundaries by position within each anatomical region.
const pointKey = i => tags[i] + "/" + [...pos(i)].join(",");
const edges = new Map();
function edge(a,b) {
    const u = pointKey(a), v = pointKey(b);
    const key = u < v ? u+"|"+v : v+"|"+u;
    const entry = edges.get(key) ?? { uses: 0, winding: 0 };
    entry.uses++;
    entry.winding += u < v ? 1 : -1;
    edges.set(key,entry);
}

let nv = 0, ni = 0;
for (const {v,n,start,size,color} of parts) {
    assert.equal(v, nv);
    assert.equal(start, ni);
    assert(n > 0 && size > 0 && size % 3 === 0);
    assert(color.every(x => x >= 0 && x <= 1));
    nv += n;
    ni += size;
    for (let i=v; i<nv; i++) {
        assert(pos(i).every(Number.isFinite) && pos(i)[1] >= 0);
        assert(Math.abs(dot(norm(i),norm(i))-1) < 1e-5);
    }
    for (let i=start; i<ni; i+=3) {
        const [a,b,c] = Array.from(indices.slice(i,i+3), j => j+v);
        assert(a < nv && b < nv && c < nv);
        assert(tags[a] === tags[b] && tags[b] === tags[c]);
        const normal = cross(sub(pos(b),pos(a)),sub(pos(c),pos(a)));
        assert(dot(normal,normal) > 1e-17);
        assert([a,b,c].reduce((s,j) => s+dot(normal,norm(j)),0) > 0);
        edge(a,b);
        edge(b,c);
        edge(c,a);
    }
}
for (const [key,{uses,winding}] of edges) {
    assert.equal(uses,2,key);
    assert.equal(winding,0,key);
}
assert.equal(nv,count);
assert.deepEqual([...new Uint32Array(buffer,offset+140,2)], [nv,ni]);
assert.deepEqual(new Set(tags.slice(0,count)),new Set([1,3,4,6,7,8,9,14,19,24]));
for (const leg of [9,14,19,24]) {
    const [x,y,z] = pos(count+leg+4);
    const sole = [];
    for (let i=0; i<count; i++) {
        if (tags[i] === leg && pos(i)[1] === 0) sole.push(pos(i));
    }
    assert.equal(y,0);
    assert.equal(Math.min(...sole.map(p => p[2])), z);
    assert(sole.some(p => p[0] < x) && sole.some(p => p[0] > x));
}
const mesh = new Uint8Array(buffer,base,bytes);
const first = mesh.slice();
assert.equal(e.generate(base),count);
assert.deepEqual(mesh,first);
console.log({bytes, vertices:nv, indices:ni, triangles:ni/3});
