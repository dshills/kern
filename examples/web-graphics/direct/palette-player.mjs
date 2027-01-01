// One qualified PAL1 renderer and one Wasm session. The session stays private
// so no other caller can advance it while GPU preparation is outstanding.
import {openScene} from '../scene-session.mjs';
import {directFrame} from './frame.mjs';
import {pick} from './pick.mjs';

export function palettePlayer(bytes, renderer, {shadow = false} = {}) {
  let phase = 'ready', frame, viewport, displayed;
  function plan(snapshot) {
    return directFrame(snapshot, viewport.width, viewport.height, renderer.backend,
      {profile:'PAL1', shadow});
  }
  const session = openScene(bytes, {profile:'PAL1', preflight(candidate) {
    frame = plan(candidate);
    return true;
  }});

  // A device can disappear between frames. Check before touching Wasm or
  // accepting a pick, even when no submission promise is outstanding.
  function status() {
    if (phase === 'ready' && renderer.failure) {
      phase = displayed ? 'lost' : 'stopped';
      displayed = undefined;
      if (phase === 'stopped') session.dispose();
      renderer.dispose();
    }
    return phase;
  }

  async function present(input) {
    const recovering = input === undefined;
    phase = 'preparing';
    let ticket, submitted = false, committed = recovering;
    try {
      if (!recovering) viewport = {width:input.width, height:input.height};
      const stage = recovering ? undefined : session.step(input);
      if (recovering) frame = plan(session.registry);
      ticket = await renderer.prepare(frame);
      if (phase === 'disposed') throw Error('Disposed PAL1 player');
      if (!ticket || typeof ticket.submit !== 'function' || typeof ticket.discard !== 'function')
        throw Error('Invalid PAL1 preparation');
      // Awaiting prepare gives other tasks a chance to invalidate the ticket.
      // Keep the final check and publication in one synchronous turn.
      ticket.validate();
      stage?.commit();
      committed = true;
      phase = 'submitting';
      displayed = undefined;
      submitted = true;
      await ticket.submit();
      if (phase === 'disposed') throw Error('Disposed PAL1 player');
      displayed = viewport;
      phase = 'ready';
      return stage?.bytes;
    } catch (error) {
      if (phase !== 'disposed') {
        phase = committed ? 'lost' : 'stopped';
        if (!committed) session.dispose();
        try { if (!submitted) ticket?.discard?.(); }
        finally { renderer.dispose(); }
      }
      else if (!submitted) ticket?.discard?.();
      throw error;
    } finally {
      frame = undefined;
    }
  }

  return {
    get phase() { return status(); },
    step(input) {
      if (status() !== 'ready' || !input) throw Error('PAL1 stepping suspended');
      return present(input);
    },
    pick(x,y) {
      if (status() !== 'ready' || !displayed) throw Error('PAL1 picking suspended');
      return pick(session.registry,displayed.width,displayed.height,x,y);
    },
    // Caller must requalify a fresh backend before replacing the lost one.
    recover(replacement) {
      if (status() !== 'lost' || replacement === renderer) throw Error('Cannot recover PAL1 player');
      renderer = replacement;
      return present();
    },
    dispose() {
      if (phase === 'disposed') return;
      const previous = phase;
      phase = 'disposed';
      if (previous !== 'stopped') session.dispose();
      if (previous !== 'lost' && previous !== 'stopped') renderer.dispose();
    },
  };
}
