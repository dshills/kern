// A double precision reference for ?shading=pbr. It follows the published
// forms of each term and shares no code with the shaders, so a swapped
// material value, a missing factor of pi or a wrong transfer shows up.
const dot = (a,b) => a[0]*b[0]+a[1]*b[1]+a[2]*b[2];
const unit = v => v.map(x => x/Math.hypot(...v));
const lerp = (a,b,t) => a+t*(b-a);
const smooth = (a,b,x) => { const t = Math.min(1,Math.max(0,(x-a)/(b-a))); return t*t*(3-2*t); };

// The smooth stand-in for space above and a sunlit planet below.
function environment(d, roughness) {
  const below = -d[1]-Math.sqrt(1-(6371/6771)**2), blur = .015+.85*roughness**2, limb = .03+blur;
  return [0,1,2].map(k => lerp([.005,.008,.018][k],
    lerp([.38,.52,.80][k],[.13,.20,.34][k],smooth(0,.5,below)),smooth(-blur,blur,below))+
    [.30,.62,1][k]*.03/limb*Math.exp(-Math.abs(below)/limb));
}

// Smith's G1 for GGX in its usual form. G1/(2 cos) terms combine below.
const lambda = (cos, alpha) => (Math.sqrt(1+alpha**2*(1/cos**2-1))-1)/2;

export function shade({normal:n, view:v, albedo, metalness, roughness, ambient, suns}) {
  const r = Math.max(roughness,.05), alpha = r*r, nv = Math.max(dot(n,v),1e-4);
  const f0 = albedo.map(x => lerp(.04,x,metalness)), diffuse = albedo.map(x => x*(1-metalness)/Math.PI);
  const light = [0,0,0];
  for (const {to,color} of suns) {
    const nl = dot(n,to);
    if (nl <= 0) continue;
    const h = unit([0,1,2].map(k => to[k]+v[k])), nh = Math.max(0,dot(n,h));
    const D = alpha**2/(Math.PI*(nh**2*(alpha**2-1)+1)**2);
    const G = 1/(1+lambda(nl,alpha)+lambda(nv,alpha));
    for (let k = 0; k < 3; k++) {
      const F = f0[k]+(1-f0[k])*(1-Math.max(0,dot(v,h)))**5;
      const brdf = (1-F)*diffuse[k]+D*G*F/(4*nl*nv);
      light[k] += brdf*color[k]*Math.PI*nl; // 'color' is irradiance over pi.
    }
  }
  // Karis, "Physically Based Shading on Mobile".
  const facing = Math.max(0,dot(n,v));
  const [x,y,z,w] = [[-1,1],[-.0275,.0425],[-.572,1.04],[.022,-.04]].map(([a,b]) => a*r+b);
  const a004 = Math.min(x*x,2**(-9.28*facing))*x+y, scale = -1.04*a004+z, bias = 1.04*a004+w;
  const sky = environment(n,1), mirror = environment([0,1,2].map(k => 2*dot(n,v)*n[k]-v[k]),r);
  return light.map((direct,k) => {
    const total = direct+diffuse[k]*Math.PI*(ambient[k]+sky[k])+mirror[k]*(f0[k]*scale+bias);
    const e = .72*total, c = Math.min(1,e*(2.51*e+.03)/(e*(2.43*e+.59)+.14));
    return c <= .0031308 ? 12.92*c : 1.055*c**(1/2.4)-.055;
  });
}
