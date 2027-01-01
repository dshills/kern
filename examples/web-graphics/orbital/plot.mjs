import {cameraFromView} from './projection.mjs';

const mint='#7bf4e1',gold='#ffc789';
export function plot(canvas,projector,view,t,path) {
  const w=canvas.clientWidth,h=canvas.clientHeight,r=Math.min(devicePixelRatio,2);
  if(!w||!h) return;
  if(canvas.width!==Math.round(w*r)||canvas.height!==Math.round(h*r)){
    canvas.width=Math.round(w*r);
    canvas.height=Math.round(h*r);
  }
  const c=canvas.getContext('2d');
  c.setTransform(r,0,0,r,0,0);
  c.clearRect(0,0,w,h);
  c.shadowBlur=4;c.shadowColor='#000';
  c.font='bold 11px ui-monospace,Menlo,monospace';
  c.lineWidth=1.3;
  function stroke(x,y,u,v,color) {
    c.strokeStyle=color;
    c.beginPath();c.moveTo(x,y);c.lineTo(u,v);c.stroke();
  }
  function ring(x,y,radius,color){
    c.strokeStyle=color;
    c.beginPath();c.arc(x,y,radius,0,Math.PI*2);c.stroke();
  }
  const [cx,cy]=[w/2,h/2];
  if(t.camera===1){
    const a=Math.min(135,w*.25,h*.19);
    ring(cx,cy,a,'#ffffff75');
    ring(cx,cy,9,'#ffffffcb');
    for(let i=0;i<48;i++){
      const x=Math.cos(i*Math.PI/24),y=Math.sin(i*Math.PI/24);
      const inner=i%12===0?16:i%3===0?a-10:a-3;
      stroke(cx+x*inner,cy+y*inner,cx+x*a,cy+y*a,'#ffffffab');
    }
    c.fillStyle='white';c.textAlign='center';
    // Cyan diamond is relative transverse velocity. A steady centered
    // diamond means no lateral drift, even when the port is off axis.
    const scale=a/Math.max(.25,Math.hypot(t.vx,t.vy));
    const vx=cx+scale*t.vx,vy=cy-scale*t.vy;
    for(const sx of [-1,1]) for(const sy of [-1,1]) stroke(vx+sx*6,vy,vx,vy+sy*6,mint);
    c.fillText('LATERAL  '+Math.hypot(t.vx,t.vy).toFixed(3)+' m/s',cx,cy+a+23);
  }
  if(t.status) return;
  const world=[];
  let pathCount=0;
  if(path) {
    if(t.camera!==1) { world.push(t.x,t.y,t.z); pathCount++; }
    for(let i=0;i<24;i++){
      if(t.eta && (i+1)*t.interval>=t.eta)break;
      world.push(t.path[i*3],t.path[i*3+1],t.path[i*3+2]);
      pathCount++;
    }
    if(t.eta) { world.push(t.hitX,t.hitY,0); pathCount++; }
  }
  world.push(0,0,0);
  const projected=projector.projectScreen(cameraFromView(view),{width:w,height:h},world);
  if(path) {
    const points=projected.slice(0,pathCount);
    if(t.interval>3){
      const here=points[0];
      if(here){
        ring(...here,13,mint);
        c.fillStyle=mint;c.textAlign='center';c.fillText('KRN 07',here[0],here[1]-21);
      }
      for(let i=6;i<=18;i+=6){
        const p=points[i];
        if(p){
          c.fillStyle='white';c.textAlign='center';
          c.fillText('+'+Math.round(i*t.interval/60)+' min',p[0],p[1]+18);
        }
      }
    }
    let last=null;
    for(const p of points) {
      if(p&&last) stroke(...last,...p,'#92fce793');
      if(p) {
        c.fillStyle=mint;c.beginPath();c.arc(...p,1.7,0,Math.PI*2);c.fill();
      }
      last=p;
    }
    if(last && (t.eta || t.interval<3)){
      const [x,y]=last;
      const color=t.outcome>1?gold:mint;
      ring(x,y,6,color);
      if(t.camera===2 || !t.eta && t.camera===0 && w>650) {
        c.fillStyle=color;c.textAlign='center';
        c.fillText(t.eta?['','CAPTURE','MISS','FAST'][t.outcome]+' +'+t.eta.toFixed(1)+'s':'+60 s',x,y-14);
      }
    }
  }

  const port=projected[pathCount];
  if(port) {
    const [x,y]=port;
    const radius=t.camera===1?14:Math.min(44,20+320/(t.z+12));
    if(x<22||x>w-22||y<72||y>h-110){
      const px=Math.max(28,Math.min(w-28,x)),py=Math.max(87,Math.min(h-127,y));
      c.save();c.translate(px,py);c.rotate(Math.atan2(y-py,x-px));
      stroke(-10,-7,0,0,mint);stroke(-10,7,0,0,mint);c.restore();
    } else {
      for(let i=0;i<4;i++) {
        c.beginPath();c.arc(x,y,radius,i*Math.PI/2+.50,i*Math.PI/2+1.07);
        c.strokeStyle=mint;c.lineWidth=2;c.stroke();
      }
      if(t.camera!==1){
        c.lineWidth=1;
        stroke(x+radius*.73,y-radius*.73,x+radius+18,y-radius-14,mint);
        stroke(x+radius+18,y-radius-14,x+radius+78,y-radius-14,mint);
        c.fillStyle=mint;c.textAlign='left';c.fillText('PORT 07',x+radius+24,y-radius-20);
      }
    }
  }
}
