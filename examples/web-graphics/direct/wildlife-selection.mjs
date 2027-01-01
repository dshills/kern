// Chooses between the two wasm32 builds of Wildlife before either one starts:
//
//   const pair = {target:'wasm32', rigLow, rigHigh, cpu, palette}; // one build
//   const choice = await selectWildlife(pair, {profile:'PAL1'});
//   if (choice.profile) player = palettePlayer(choice.bytes, choice.renderer, {shadow:true});
//   else session = openScene(choice.bytes); // choice.reason says why
//
// cpu and palette are bytes or compiled modules of wildlife/main.kern and
// wildlife/palette/main.kern. The pair names the rig that both were built from.
// This never instantiates or steps a module, so it cannot tell swapped builds
// apart. The session checks the version, and a mismatch there is a load error.
// Once a session exists, changing the variant takes a new selection and session.
import {createRenderer} from './renderer.mjs';
import {warmPalette} from './palette-warmup.mjs';
import {shadowFilter} from './shadow.mjs';

// As in wildlife/palette/main.kern. Change them together.
const RIG_LOW = 21319492, RIG_HIGH = 0, JOINTS = 29, PARTS = 5;
const ACTOR = 1, GEOMETRY = 10, MATERIAL = 20, MESH = 30, SKIN = 40, PALETTE = 50;
const STRIDE = 6; // Position and normal.

const sameRig = r => r.rigLow === RIG_LOW && r.rigHigh === RIG_HIGH;
const isWasm = x => x instanceof Uint8Array || x instanceof WebAssembly.Module;
function require(ok, what) {
  if (!ok) throw Error('Not a Wildlife PAL1 frame: '+what);
}

// Takes a directFrame. Accepts only what warmPalette has qualified: diffuse
// light, one default shadow that everything casts, and the five parts of the
// doe on one palette beside an unskinned clearing.
export function checkWildlife({draws, shading, toneMapping, openness, shadow}) {
  require(shading === 'diffuse' && toneMapping === 'none' && !openness,'shading');
  require(shadowFilter(shadow) === 'hard' && !shadow.casters,'shadow');
  require(draws.every(d => d.geometry.stride === STRIDE),'vertex layout');
  const parts = draws.filter(d => d.node.op === 20);
  require(parts.length === PARTS,'parts');
  // An unskinned mesh below the actor would show the doe in its bind pose.
  require(draws.every(d => d.node.op === 20 || d.node.parent === 0),'unskinned part');
  parts.forEach(({node,geometry,skin,palette},i) => {
    require(node.id === MESH+i && node.parent === ACTOR && node.material === MATERIAL+i &&
      geometry.id === GEOMETRY+i && skin.id === SKIN+i && palette.id === PALETTE,'part '+i);
    require([skin,palette].every(r => sameRig(r) && r.jointCount === JOINTS),'rig');
  });
}

// Opens a warmed renderer on a fresh canvas. Also use it to replace a lost one
// in player.recover. It has no draw, since that would skip the frame check.
export async function openWildlifeRenderer(mode = 'auto', makeCanvas) {
  const {renderer, ...rest} = await createRenderer(mode,makeCanvas,{profile:'PAL1',qualify:warmPalette});
  return {...rest, renderer:{
    backend:renderer.backend,
    get failure() { return renderer.failure; },
    // The player commits only after this resolves, so a rejected frame never shows.
    async prepare(frame) {
      checkWildlife(frame);
      return renderer.prepare(frame);
    },
    dispose() { renderer.dispose(); },
  }};
}

// PAL1 is opt-in. Every failure before Wasm starts selects the CPU build, except
// a missing CPU build or an unknown profile, which are errors of the caller.
// The caller owns the returned renderer.
export async function selectWildlife(pair, {profile, mode, makeCanvas} = {}) {
  if (profile !== undefined && profile !== 'PAL1') throw Error('Unknown Wildlife profile '+profile);
  const {target, cpu, palette} = pair;
  if (!isWasm(cpu)) throw Error('Wildlife needs its CPU build');
  if (!profile) return {bytes:cpu};
  try {
    if (target !== 'wasm32') throw Error('Wildlife PAL1 requires wasm32');
    if (!isWasm(palette) || !sameRig(pair)) throw Error('No matching Wildlife PAL1 build');
    return {...await openWildlifeRenderer(mode,makeCanvas), profile, bytes:palette};
  } catch (reason) {
    return {bytes:cpu, reason};
  }
}
