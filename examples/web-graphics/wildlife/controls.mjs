// A complete selection travels in each update, so coalesced inputs are safe.
export function poseControls(host) {
  const panel = document.createElement('div');
  panel.style.cssText = 'pointer-events:auto;margin-top:18px;width:min(100%,290px);accent-color:#98efd1';
  panel.innerHTML = `
    <label>Pose <output>0.000 s</output>
      <input type="range" min="0" max="780" value="0" autocomplete="off" style="width:100%;display:block">
    </label>
    <div style="display:flex;flex-wrap:wrap;gap:5px;margin:10px 0 18px"></div>
    <label>Skin weights
      <select autocomplete="off" style="display:block;width:100%;font:inherit;padding:6px;margin:5px 0"></select>
    </label>
    <small hidden>Gray 0 · Blue &lt;25% · Teal 25–50% · Yellow 50–75% · Red ≥75%</small>
    <div style="margin-top:14px;display:flex;flex-wrap:wrap;gap:8px;font-size:14px">
      <label><input type="checkbox" autocomplete="off">Skeleton</label>
      <label><input type="checkbox" autocomplete="off">Targets</label>
      <label><input type="checkbox" autocomplete="off">Grid</label>
    </div>
    <small hidden>Green · planted  /  Amber · swing  /  Red · unreachable</small>`;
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
    panel.querySelector('small').hidden = bones.checked || !joint.selectedIndex;
    panel.querySelectorAll('small')[1].hidden = !targets.checked;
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
}
