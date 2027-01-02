// Capture the refined design at the sizes and addresses the experiment used for concept B.
// usage: node capture.cjs [OUT_DIR] ; needs the repository served on 4700
const path=require('path'),fs=require('fs'),{screens}=require('../../../experiment/tools/screens.cjs');
const pw=process.env.PLAYWRIGHT||require('child_process').execSync('npm root -g').toString().trim()+'/playwright';
const {chromium}=require(pw),out=process.argv[2]||path.join(__dirname,'../screenshots/final');
const base=(process.env.SITE||'http://127.0.0.1:4700')+'/design/approved/daybook/index.html';
(async()=>{fs.mkdirSync(out,{recursive:true});const b=await chromium.launch();let bad=0;
 for(const s of screens){const c=await b.newContext({viewport:s[8]||{width:1440,height:900},colorScheme:'light',reducedMotion:'reduce'}),p=await c.newPage();
  p.on('pageerror',e=>{bad++;console.log(s[0],e.message)});await p.goto(base+s[3]);await p.waitForTimeout(700);await p.screenshot({path:`${out}/${s[0]}.png`});await c.close();}
 await b.close();console.log(screens.length+' screens, '+bad+' page errors');process.exit(bad?1:0);})();
