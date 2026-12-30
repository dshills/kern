// Compare the native replay with the same pure core behind a test-only Wasm ABI.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { readFileSync, mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { openLibrary } from '../../../examples/wasm64/host.mjs'

const root = fileURLToPath(new URL('../../../', import.meta.url))
const project = 'examples/web-graphics/metropolis'
const compiler = process.env.KERN ?? 'kern'
const kern = compiler.includes('/') ? resolve(compiler) : compiler
const traces = JSON.parse(readFileSync(new URL('traffic.json', import.meta.url)))
const native = execFileSync('clang', ['-dumpmachine'], {encoding:'utf8'}).trim()

function compile(target, opt, output, input, cwd=root) {
  execFileSync(kern, ['build', '--target='+target, '--opt='+opt, '-o', output, input],
    { cwd, stdio:'inherit' })
}

function load(output, target) {
  const signature = ['usize','u32']
  return openLibrary(readFileSync(output), {
    state_bytes:[], start:signature, advance:signature, change:signature, readstat:signature
  }, target, {state_bytes:'u32', start:null, advance:null, change:'u32', readstat:'u64'})
}

const stats = ['digest','tick','seed','cars','queued','closed','reroutes','trips','totalTrips',
               'north','central','south','centralOccupants','centralFlow','stalled']

function compare(lib, rows) {
  const bytes = lib.call('state_bytes')
  const ptr = lib.reserve(bytes)
  const initial = lib.view(ptr,bytes,16).buffer
  const stat = i => lib.call('readstat',ptr,i)
  const snapshot = () => Object.fromEntries(stats.map((name,i) =>
    [name, i === 0 ? String(stat(i)) : Number(stat(i))]))
  lib.call('start',ptr,rows[0].seed)
  assert.equal(lib.call('change',ptr,348),1)
  let number = 0
  for (const row of rows) {
    if (row.command) {
      assert.equal(row.command,++number)
      const before = snapshot()
      assert.equal(before.tick,row.tick)
      assert.equal(lib.call('change',ptr,row.op === 'close' ? row.road : 0),0)
      const after = snapshot()
      assert.equal(after.digest,before.digest,'command cannot resample a boundary')
      assert.equal(after.closed,row.op === 'close' ? row.road : 0)
      assert.equal(after.reroutes-before.reroutes,row.changedExits)
      if (after.closed) {
        assert.equal(lib.call('change',ptr,1),2)
        assert.deepEqual(snapshot(),after)
      }
      continue
    }
    lib.call('advance',ptr,row.tick-Number(stat(1)))
    assert.deepEqual(snapshot(),row)
    assert.equal(row.cars,2048)
    assert.ok(row.stalled < 600)
    assert.equal(lib.view(ptr,bytes,16).buffer,initial)
  }
}

const at = (rows,tick) => rows.find(row => row.tick === tick && !row.command)
function diversion(rows) {
  const start = at(rows,900), end = at(rows,1800)
  return end.north + end.south - start.north - start.south
}
function verifyFixture({scenario,control,intervention}) {
  assert.equal(scenario,'river-v1')
  assert.deepEqual(at(control,600),at(intervention,600))
  assert.ok(at(control,600).central > 0)
  assert.ok(intervention.find(row=>row.command === 1).changedExits > 0)
  assert.ok(diversion(intervention) > diversion(control))
  assert.equal(at(intervention,900).centralOccupants,0)
  assert.equal(at(intervention,900).central,at(intervention,1800).central)
  assert.ok(at(intervention,3600).central > at(intervention,1800).central)
  for (const run of [control,intervention]) {
    for (let t=600; t<=3600; t+=300) {
      const now = at(run,t), then = at(run,t-600)
      assert.equal(now.trips,now.totalTrips-then.totalTrips)
      assert.equal(now.centralFlow,now.central-then.central)
      assert.ok(now.trips>0)
    }
  }
}

function qualify(out,opt) {
  const executable = join(out,'replay')
  compile(native,opt,executable,'replay/main.kern',join(root,project))
  const run = (...args) => execFileSync(executable,args.map(String),{encoding:'utf8'})
    .trim().split('\n').map(line=>JSON.parse(line))
  const control = run(42,3600), intervention = run(42,3600,600,166,1800,0)
  assert.deepEqual(control,traces.control)
  assert.deepEqual(intervention,traces.intervention)
  const runs = [control,intervention,run(0,905,119,75,140,0,140,287,900,0),
    run(4294967295,1200,0,347,435,0)]
  if (opt === 'release') {
    // 30 simulated minutes, 20 close/reopen cycles across the city.
    const commands = []
    for (let i=0; i<20; i++) commands.push(900*i+120,1+(37*i+165)%347,900*i+720,0)
    runs.push(run(42,18000,...commands))
  }
  for (const target of ['wasm32','wasm64']) {
    const binary = join(out,target+'.wasm')
    compile(target,opt,binary,'tests/web-graphics/metropolis/traffic.kern')
    const lib = load(binary,target)
    for (const rows of runs) compare(lib,rows)
    console.log(opt,target,'agrees with native in',runs.length,'runs')
  }
}

verifyFixture(traces)
const suite = execFileSync(kern,['test'],{cwd:join(root,project,'traffic'),encoding:'utf8'})
assert.equal(JSON.parse(suite).ok,true)
const out = mkdtempSync(join(tmpdir(),'kern-metropolis-'))
try {
  for (const opt of ['debug','release']) qualify(out,opt)
} finally {
  rmSync(out,{recursive:true,force:true})
}
console.log('North + South exits, ticks 900–1799:',diversion(traces.control),'→',diversion(traces.intervention))
