import {readFileSync} from 'node:fs';
import {createHash} from 'node:crypto';

const source = readFileSync(new URL('../instances/partial.mjs', import.meta.url));
export const revision = 'sha256:' + createHash('sha256').update(source).digest('hex');
export const planner = 'data:text/javascript;base64,'+source.toString('base64');
