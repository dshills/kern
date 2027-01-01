// A complete selection travels in each update, so coalesced inputs are safe.
export function poseControls(host) {
  const panel = document.createElement('div');
  panel.style.cssText = 'pointer-events:auto;margin-top:18px;width:min(100%,290px);accent-color:#98efd1';
  panel.innerHTML = `
    <label for="pose-time">Pose</label> <output for="pose-time">0.000 s</output>
      <input id="pose-time" type="range" min="0" max="780" value="0" autocomplete="off" style="width:100%;display:block">
    <div style="display:flex;flex-wrap:wrap;gap:5px;margin:10px 0 18px"></div>
    <label>Skin weights
      <select autocomplete="off" style="display:block;width:100%;font:inherit;padding:6px;margin:5px 0"></select>
    </label>
    <small style="display:block;visibility:hidden;margin-top:5px">Gray 0 · Blue &lt;25% · Teal 25–50% · Yellow 50–75% · Red ≥75%</small>
    <div style="margin-top:14px;display:flex;flex-wrap:wrap;gap:8px;font-size:14px">
      <label><input type="checkbox" autocomplete="off">Skeleton</label>
      <label><input type="checkbox" autocomplete="off">Targets</label>
      <label><input type="checkbox" autocomplete="off">Grid</label>
    </div>
    <small style="display:block;visibility:hidden;margin-top:5px">Green · planted  /  Amber · swing  /  Red · unreachable</small>`;
  const time = panel.querySelector('input'), joint = panel.querySelector('select');
  const names = ['Pelvis','Spine','Chest','Neck','Head','Muzzle','Left ear','Right ear','Tail'];
  for (const leg of ['Left fore','Right fore','Left hind','Right hind']) {
    const upper = leg.endsWith('fore') ? ['Shoulder','Elbow','Carpus'] : ['Hip','Stifle','Hock'];
    for (const part of [...upper,'Fetlock','Toe']) names.push(leg+' · '+part);
  }
  joint.add(new Option('Natural coat','0'));
  names.forEach((name,i)=>joint.add(new Option(i+' · '+name,String(i+1))));
  const [bones,targets,grid] = panel.querySelectorAll('[type=checkbox]');
  function update() {
    const tick = time.valueAsNumber;
    panel.querySelector('output').textContent = (tick/60).toFixed(3)+' s';
    joint.disabled = bones.checked;
    panel.querySelector('small').style.visibility = bones.checked || !joint.selectedIndex ? 'hidden' : 'visible';
    panel.querySelectorAll('small')[1].style.visibility = targets.checked ? 'visible' : 'hidden';
    host.setControl(tick*256+128*grid.checked+64*targets.checked+32*bones.checked+joint.selectedIndex);
  }
  for (const [label,tick] of [['−1',-1],['+1',1],['Walk',90],['Listen',340],['Restart',480]]) {
    const button = document.createElement('button');
    button.textContent = label;
    button.style.padding = '7px 9px';
    button.onclick = () => {
      time.valueAsNumber = Math.abs(tick)===1 ? time.valueAsNumber+tick : tick;
      update();
    };
    panel.querySelector('div').append(button);
  }
  panel.oninput = update;
  document.querySelector('article').append(panel);
  // Keep the animal in view when the inspector extends below a phone screen.
  const style = document.createElement('style');
  style.textContent = `@media(max-width:760px){
    #stage{position:sticky;top:0;z-index:2;background:#142029;height:min(85vw,40svh);min-height:150px}
    article{padding-top:12px} article>small,article>p,article>h1{display:none}
    article>div{margin-top:10px!important;width:100%!important}
    article input,article select,article button{scroll-margin-top:45svh}
  }`;
  document.head.append(style);
}
