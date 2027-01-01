import {readFileSync} from 'node:fs';
const {rows} = JSON.parse(readFileSync(process.argv[2] || new URL('./results.json',import.meta.url)));
function median(a) {
  const sorted = a.toSorted((x,y) => x-y), m = sorted.length/2;
  return (sorted[Math.floor(m)]+sorted[Math.ceil(m)-1])/2;
}
console.log('n case full policy uncapped paired-delta-us [Q1 Q3] wins bytes calls');
for (const {n,name,full,policy,uncapped} of rows) {
  const delta = policy.us.map((v,i) => v-full.us[i]).sort((a,b) => a-b);
  const mid = delta.length/2;
  const stats = [full.us,policy.us,uncapped.us,delta,delta.slice(0,mid),delta.slice(mid)]
    .map(a => median(a).toFixed(2));
  console.log(n,name,...stats,delta.filter(v => v < 0).length,policy.bytes,policy.calls);
}
