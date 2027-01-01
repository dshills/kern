// Screenshots as pixels, and points in them that are safe to tap.

// Chrome decodes its own PNG files, which saves a dependency.
export async function pictures(browser) {
  const page = await browser.newPage();
  return async png => {
    const {width,height,data} = await page.evaluate(async png => {
      const image = await createImageBitmap(await (await fetch('data:image/png;base64,'+png)).blob());
      const {width,height} = image, context = new OffscreenCanvas(width,height).getContext('2d');
      context.drawImage(image,0,0);
      const bytes = new Uint8Array(context.getImageData(0,0,width,height).data.buffer);
      let text = '';
      for (let i = 0; i < bytes.length; i += 32768) text += String.fromCharCode(...bytes.subarray(i,i+32768));
      return {width,height,data:btoa(text)};
    },png.toString('base64'));
    return {width,height,data:Buffer.from(data,'base64')};
  };
}

// The pixels that differ by more than some levels of 255 in any channel.
export function changed(a, b, levels = 0) {
  if (a.width !== b.width || a.height !== b.height) throw Error('The pictures have different sizes');
  const mask = new Uint8Array(a.width*a.height);
  let count = 0;
  for (let i = 0; i < mask.length; i++) {
    for (let k = 4*i; k < 4*i+3; k++) if (Math.abs(a.data[k]-b.data[k]) > levels) mask[i] = 1;
    count += mask[i];
  }
  return {width:a.width,height:a.height,mask,count};
}

// A point whose whole neighborhood lies in some masks and outside of others, or
// undefined. A given point is only tested. Edges are ambiguous by a pixel.
export function find({width, height, inside, outside, radius = 4, at}) {
  const fits = (x, y) => {
    for (let v = y-radius; v <= y+radius; v++) for (let u = x-radius; u <= x+radius; u++) {
      if (u < 0 || v < 0 || u >= width || v >= height) return false;
      const i = v*width+u;
      if (!inside.every(m => m.mask[i]) || outside.some(m => m.mask[i])) return false;
    }
    return true;
  };
  if (at) return fits(...at) ? at : undefined;
  for (let y = radius; y < height-radius; y++) for (let x = radius; x < width-radius; x++) if (fits(x,y)) return [x,y];
}
