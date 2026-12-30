import * as T from 'three/webgpu';
import {sky} from './sky.mjs';

function surface(w,h,draw) {
  const canvas = document.createElement('canvas');
  canvas.width=w;
  canvas.height=h;
  draw(canvas.getContext('2d'),w,h);
  const tex = new T.CanvasTexture(canvas);
  tex.colorSpace = T.SRGBColorSpace;
  tex.anisotropy=8;
  return tex;
}

function panels(c,w,h) {
  c.fillStyle='#8e7551';
  c.fillRect(0,0,w,h);
  for(let y=0;y<16;y++) for(let x=0;x<10;x++){
    const light = 17+((y*17+x*47)%11);
    c.fillStyle='hsl('+(220+(x+y)%10)+' 55% '+light+'%)';
    c.fillRect(x*64+1,y*40+1,62,38);
    c.fillStyle='rgba(168,200,255,.25)';
    for(let j=3;j<39;j+=4) c.fillRect(x*64+1,y*40+j,62,1);
    c.fillStyle='#aebcc8';
    c.fillRect(x*64+31,y*40,1,40);
  }
}

function blanket(foil) {
  return surface(512,512,(c,w,h)=>{
    let seed=9439;
    const rand=()=>((seed=Math.imul(seed,48271)>>>0)/4294967296);
    c.fillStyle='#eeeeee';
    c.fillRect(0,0,w,h);
    for(let i=0;i<3200;i++) {
      const x=rand()*w,y=rand()*h;
      c.fillStyle='rgba(29,30,35,'+rand()*(foil?.6:.11)+')';
      c.beginPath();c.moveTo(x,y);
      c.lineTo(x+rand()*50-25,y+rand()*49);
      c.lineTo(x+rand()*18,y+6);
      c.fill();
    }
    for(let x=0;x<w;x+=64) {
      c.fillStyle='#706f67';c.fillRect(x,0,2,h);
      c.fillStyle='#ffffff';c.fillRect(x+2,0,2,h);
    }
  });
}

export function finishes(view) {
  const cleanup = [];
  const wrap = (id,map,bump=0)=>{
    const material = view.get(id);
    material.map = map;
    if(bump) { material.bumpMap=map;material.bumpScale=bump }
    cleanup.push(map);
  };
  const box=view.get(10);
  const pos=box.attributes.position,uv=[];
  for(let i=0;i<pos.count;i++) uv.push(pos.getX(i)+.5,pos.getY(i)+.5);
  box.setAttribute('uv',new T.Float32BufferAttribute(uv,2));
  for(let id=11;id<=15;id++){
    const g=view.get(id),uv=[];
    for(let i=0;i<g.attributes.position.count;i++){
      const u=(Math.floor(i/4)%48+Number(i%4===1||i%4===2))/48;
      uv.push(u,g.attributes.position.getZ(i)+.5);
    }
    g.setAttribute('uv',new T.Float32BufferAttribute(uv,2));
  }
  view.get(24).color.setScalar(1);
  wrap(24,surface(640,640,panels));
  wrap(30,surface(384,512,(c,w,h)=>{
    c.translate(0,h); c.scale(1,-1);
    c.fillStyle='#e3e2da';c.fillRect(0,0,w,h);
    c.fillStyle='#202934'; c.font='bold 101px sans-serif';c.fillText('KRN',76,157);
    c.fillStyle='#db5226';c.fillRect(0,186,w,54);
    c.fillStyle='#262c39';c.font='bold 173px sans-serif';c.fillText('07',95,412);
    for(let i=0;i<38;i++) c.fillRect(53+i*7,442,2+i%4,29);
  }));
  wrap(23,blanket(true),.013);
  wrap(31,blanket(false),.003);
  for(const id of [27,28,29]){
    const m=view.get(id);
    m.emissive.copy(m.color);m.emissiveIntensity=3;
  }

  const plume = new T.MeshBasicMaterial({transparent:true,depthWrite:false,blending:T.AdditiveBlending,side:T.DoubleSide});
  plume.map=surface(32,256,(c,w,h)=>{
    const g=c.createLinearGradient(0,0,0,h);
    g.addColorStop(0,"rgba(46,87,255,0)");g.addColorStop(.69,"rgba(33,130,255,.2)");g.addColorStop(1,"rgba(175,240,255,.92)");
    c.fillStyle=g;c.fillRect(0,0,w,h);
  });
  for(let i=40;i<46;i++) view.get(i).material=plume;
  cleanup.push(plume,plume.map);
  const glow=surface(64,64,(c,w,h)=>{
    const g=c.createRadialGradient(32,32,0,32,32,32);
    g.addColorStop(0,"#fff");g.addColorStop(.23,"#ffffff55");g.addColorStop(1,"#ffffff00");
    c.fillStyle=g;c.fillRect(0,0,w,h);
  });
  cleanup.push(glow);
  view.scene.traverse(node=>{
    if(!node.isInstancedMesh || ![27,28,29].some(id=>node.material===view.get(id))) return;
    const mat=new T.SpriteMaterial({map:glow,color:node.material.color,blending:T.AdditiveBlending,depthWrite:false});
    cleanup.push(mat);
    for(let i=0;i<node.count;i++){
      const matrix=new T.Matrix4();node.getMatrixAt(i,matrix);
      const sprite=new T.Sprite(mat);sprite.position.setFromMatrixPosition(matrix);
      sprite.position.z+=.086;
      sprite.scale.setScalar(node.parent===view.get(3)?1.15:.54);
      node.add(sprite);
    }
  });
  const env=surface(512,256,(c,w,h)=>{
    const gradient=c.createLinearGradient(0,0,0,h);
    for(const [i,col] of [[0,'#0a0d18'],[.46,'#182036'],[.595,'#3a5278'],[.60,'#effaff'],[.64,'#678ecc'],[1,'#314c7d']])
      gradient.addColorStop(i,col);
    c.fillStyle=gradient;c.fillRect(0,0,w,h);
    c.fillStyle='#ffefc9';c.fillRect(90,34,65,63);
  });
  env.mapping=T.EquirectangularReflectionMapping;
  view.scene.environment=env;
  view.scene.environmentIntensity=.70;
  cleanup.push(env);
  const sun=view.get(5);
  sun.position.multiplyScalar(80);
  sun.castShadow=true;
  sun.shadow.mapSize.set(2048,2048);
  Object.assign(sun.shadow.camera,{left:-30,right:30,top:30,bottom:-30,near:1,far:150});
  sun.shadow.camera.updateProjectionMatrix();
  sun.shadow.normalBias=.014;
  sun.shadow.bias=-.00006;
  view.scene.traverse(n=>{if(n.isMesh && n.material!==plume) n.castShadow=n.receiveShadow=true});
  view.get(20).addEventListener('dispose',()=>cleanup.forEach(t=>t.dispose()));
  return sky(view);
}
