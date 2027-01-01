// The dedicated worker: it builds the tree, and answers or hands it back.
// Each message gets one reply, in order, with the times at which it was
// received and answered.
import {parentPort} from 'node:worker_threads';
import {now} from './clock.mjs';
import {Picker} from './picker.mjs';

const listening = now();
let picker;

const work = {
  build({module, positions, indices, handBack}) {
    const times = [now()], lap = () => times.push(now());
    picker = new Picker(module, indices.length / 3);
    lap();
    const mesh = picker.load(positions, indices);
    lap();
    picker.build(mesh);
    lap();
    const tree = handBack ? picker.tree() : null;
    lap();
    return [{listening, times, tree}, tree ? [tree.nodes.buffer, tree.triangles.buffer] : []];
  },
  pick: ({ray, fronts}) => [{answer: picker.pick(ray, fronts)}, []],
  all({rays}) {
    const answers = picker.pickAll(rays);
    return [{answers}, [answers.buffer]];
  },
  tree() {
    const tree = picker.tree();
    return [{tree}, [tree.nodes.buffer, tree.triangles.buffer]];
  },
};

parentPort.on('message', message => {
  const received = now();
  const [reply, transfer] = work[message.kind](message);
  reply.received = received;
  reply.answered = now();
  parentPort.postMessage(reply, transfer);
});
