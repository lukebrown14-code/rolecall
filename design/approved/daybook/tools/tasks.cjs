// The fourteen brief tasks on the refined design, with the experiment's own runner and rules.
// Automation by one evaluator who knows the interface. It is not user research.
// usage: node tasks.cjs OUT.json ; needs the repository served on 4700
const path=require('path'),fs=require('fs'),X=path.join(__dirname,'../../../experiment/tools');
const pw=process.env.PLAYWRIGHT||require('child_process').execSync('npm root -g').toString().trim()+'/playwright';
const {chromium}=require(pw),{T,Run}=require(X+'/tasks.cjs');
const SITE=(process.env.SITE||'http://127.0.0.1:4700')+'/design/approved/daybook/index.html';
// Only where the refined wording or path differs from B.
const D={
 T8:async r=>{await r.hit(/^Search$/);await r.type(/./,'led a team');await r.settle(500);await r.see(/Heron/)},
 T9:async r=>{await r.hit(/^Leads/);await r.hit(/^Show the 4 with low/);await r.hit(/^Tick all 4/);await r.hit(/^Dismiss 4/);await r.see(/Dismissed 4/)},
 T10:async r=>{await r.hit(/Reschedule.*Tidewater/);await r.type(/New day/,'monday');await r.type(/^.*Time/,'11:00');await r.hit(/^Reschedule/,{sel:'dialog button[type=submit]'});await r.see(/11:00/)}};
(async()=>{const b=await chromium.launch(),res={};let sum=0;for(const t of Object.keys(T)){
 const c=await b.newContext({viewport:{width:1440,height:900},reducedMotion:'reduce',permissions:['clipboard-write']}),p=await c.newPage();const errs=[];p.on('pageerror',e=>errs.push(e.message));
 await p.goto(SITE+(t==='T14'?'?scenario=new':''));await p.waitForTimeout(700);const r=new Run(p);r.id='B';let ok=true,err='';
 try{await (D[t]||T[t].B||T[t].ABC||T[t].all)(r)}catch(e){ok=false;err=e.message.split('\n')[0]}
 if(errs.length){ok=false;err+=' page error '+errs[0]}
 sum+=r.n;res[t]={ok,interactions:r.n,note:r.note,err};console.log(t,ok?'ok':'FAIL',r.n,r.note||'',err,'|',r.log.join(' > '));await c.close()}
 console.log('total',sum);if(process.argv[2])fs.writeFileSync(process.argv[2],JSON.stringify(res,null,1));await b.close()})();
