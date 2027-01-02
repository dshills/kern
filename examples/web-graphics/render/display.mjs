// The same policy drives embedded scenes and the full-window film host.
import {createQuality} from './quality/index.mjs';

export function displayPolicy(params) {
  const profile = params.has('capture') ? 'capture' : params.get('quality') || 'balanced';
  const quality = createQuality();
  return (width, height, dpr, backend, limit) => {
    const size = quality.size(width, height, dpr, profile, backend);
    const scale = limit / Math.max(size.width, size.height);
    if (scale >= 1) return size;
    return {
      width: Math.max(1, Math.floor(size.width * scale)),
      height: Math.max(1, Math.floor(size.height * scale)),
    };
  };
}
