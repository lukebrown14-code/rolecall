// Photograph every page at full length. usage: node pages.cjs [OUT_DIR] ; needs the repository served on 4700
const path=require('path'),fs=require('fs');
const pw=process.env.PLAYWRIGHT||require('child_process').execSync('npm root -g').toString().trim()+'/playwright';
const {chromium}=require(pw),out=process.argv[2]||path.join(__dirname,'../screenshots/pages');
const base=(process.env.SITE||'http://127.0.0.1:4700')+'/design/approved/daybook/index.html';
const P=[['today','#/today'],['leads','#/leads'],['leads-dismissed','#/leads/dismissed'],['leads-filtered','#/leads/filtered'],['preparing','#/apps/preparing'],['waiting','#/apps/waiting'],['interviews-offers','#/apps/talking'],['compare','#/compare'],['all-applications','#/apps/all'],['closed','#/apps/closed'],['search','#/search?q=led%20a%20team'],
['record-lead','#/app/oru'],['record-draft','#/app/pelican-point-logistics'],['record-waiting','#/app/mallee-robotics'],['record-interview','#/app/osprey-rail-systems'],['briefing','#/app/osprey-rail-systems/brief'],['record-offer','#/app/ironbark-energy'],['record-closed','#/app/heron-pike'],
['how-its-going','#/review'],['help','#/help'],['first-run','?scenario=new#/welcome'],['recovery','#/recovery'],['loading','#/state/loading'],['dialog-add','#/today?dialog=add'],['dialog-applied','#/app/pelican-point-logistics?dialog=applied'],['dialog-move','#/app/tidewater-analytics?dialog=move'],['dialog-edit','#/app/oru?dialog=edit'],['dark-today','?theme=dark#/today'],['dark-record','?theme=dark#/app/osprey-rail-systems']];
(async()=>{fs.mkdirSync(out,{recursive:true});const b=await chromium.launch();let bad=0;
 const open=async(h,H=800)=>{const c=await b.newContext({viewport:{width:1280,height:H},colorScheme:'light',reducedMotion:'reduce'}),p=await c.newPage();p.on('pageerror',e=>{bad++;console.log(h,e.message)});await p.goto(base+h);await p.waitForTimeout(500);return p};
 for(const s of ['profile','settings']){const p=await open('#/'+s);const l=await p.evaluate(s=>[...new Set([...document.querySelectorAll('#main a[href^="#/'+s+'/"]')].map(a=>a.getAttribute('href').split('?')[0]))].filter(h=>h.split('/').length===3),s);l.forEach(h=>P.push([s+'-'+h.split('/')[2],h]));await p.context().close()}
 for(const [n,h] of P){let p=await open(h);const H=n.startsWith('dialog')?800:await p.evaluate(()=>Math.min(6000,Math.max(800,...[...document.querySelectorAll('#main,#main *')].filter(e=>e.scrollHeight>e.clientHeight+4&&/auto|scroll/.test(getComputedStyle(e).overflowY)).map(e=>innerHeight+e.scrollHeight-e.clientHeight))));
  if(H>800){await p.context().close();p=await open(h,H)}await p.screenshot({path:`${out}/${n}.png`});console.log(n,H,await p.title());await p.context().close()}
 await b.close();console.log(P.length+' pages, '+bad+' errors')})();
