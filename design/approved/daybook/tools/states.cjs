// Reach the states a resting screenshot cannot show, and photograph them. usage: node states.cjs [OUT_DIR]
const path=require('path'),fs=require('fs');
const pw=process.env.PLAYWRIGHT||require('child_process').execSync('npm root -g').toString().trim()+'/playwright';
const {chromium}=require(pw),out=process.argv[2]||path.join(__dirname,'../screenshots/states');
const base=(process.env.SITE||'http://127.0.0.1:4700')+'/design/approved/daybook/index.html';
const btn=(p,n)=>p.getByRole('button',{name:n}).first().click();
const S={
 'done-row':['#/today',async p=>{await btn(p,/Record a follow-up with Paperbark|Followed up with Paperbark/);await p.mouse.move(700,740)}],
 'row-menu':['#/today',async p=>{await p.locator('[aria-label^="More for Mallee"]').first().click()}],
 'hover-focus':['#/apps/waiting',async p=>{await p.locator('tbody tr').nth(2).hover();await p.locator('tbody tr').nth(4).locator('a').first().focus()}],
 'bulk':['#/leads',async p=>{await btn(p,/Show the 4/);await btn(p,/Tick all 4/)}],
 'save-failed':['?save=full#/today',async p=>{await btn(p,/Followed up with Paperbark/)}],
 'read-only':['?save=readonly#/today',async()=>{}],
 'no-match':['#/apps/all',async p=>{await p.getByRole('searchbox').first().fill('zebra')}],
 'empty':['?scenario=new#/leads',async()=>{}],
 'field-error':['#/today?dialog=add',async p=>{await p.locator('dialog input').nth(3).fill('31 feb');await p.locator('dialog button[type=submit]').click()}],
 'move':['#/app/tidewater-analytics?dialog=move&to=Interviewing',async()=>{}],
 'recovery':['#/recovery',async()=>{}],
 'loading':['#/state/loading',async()=>{}],
 'quiet-day':['?scenario=light#/today',async()=>{}],
 'offer-used':['#/compare',async p=>{await btn(p,/Record \$172/)}],
};
(async()=>{fs.mkdirSync(out,{recursive:true});const b=await chromium.launch();let bad=0;
 for(const [n,[h,f]] of Object.entries(S)){const c=await b.newContext({viewport:{width:1280,height:800},colorScheme:'light'}),p=await c.newPage();p.setDefaultTimeout(4000);p.on('pageerror',e=>{bad++;console.log(n,e.message)});
  await p.goto(base+h);await p.waitForTimeout(600);try{await f(p)}catch(e){bad++;console.log(n,e.message.split('\n')[0])}await p.waitForTimeout(450);await p.screenshot({path:`${out}/${n}.png`});await c.close();}
 await b.close();console.log(Object.keys(S).length+' states, '+bad+' problems');process.exit(bad?1:0);})();
