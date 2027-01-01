// Import a Kern project manifest as the bytes of its freestanding wasm32
// library. Compile only projects the scene actually uses.
import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {basename, dirname, resolve} from 'node:path';

export function kernModules(kern, output) {
  return {
    name: 'kern-render',
    setup(build) {
      build.onLoad({filter: /[/\\]kern\.mod$/}, ({path}) => {
        const cwd = dirname(path);
        const file = resolve(output, basename(cwd) + '.wasm');
        execFileSync(kern, ['build', '--target=wasm32', '--opt=release', '-o', file], {
          cwd, stdio: 'inherit',
        });
        return {contents: readFileSync(file), loader: 'binary'};
      });
    },
  };
}
