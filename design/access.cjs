const {chromium}=require(process.env.PLAYWRIGHT_PATH||'/usr/lib/node_modules/@playwright/cli/node_modules/playwright')
const assert=require('node:assert/strict')
const local=path=>require('node:url').pathToFileURL(__dirname+'/'+path).href
;(async()=>{
 const b=await chromium.launch({executablePath:process.env.CHROMIUM_PATH||'/usr/bin/chromium'})
 try{
 const p=await b.newPage({offline:true,viewport:{width:1280,height:800}})
 const mistakes=[]
 for(const state of ['today','profile','settings','stats','conflict','firstRun','loading','bulk','empty','unreadable','collision','changed','config']){
  await p.goto(local('approved/index.html')+'?state='+state)
  const tree=await p.locator('body').ariaSnapshot()
  assert(tree.includes('Rolecall')||tree.includes('dialog'))
  const audit=await p.evaluate(()=>{
   const ids=Array.from(document.querySelectorAll('[id]'),e=>e.id)
   const controls=Array.from(document.querySelectorAll('button,input,textarea,select,summary')).filter(el=>el.getClientRects().length)
   const missing=controls.filter(e=>!(e.ariaLabel||e.textContent.trim()||e.labels?.length||e.title)).map(e=>e.outerHTML.slice(0,90))
   return {duplicates:ids.filter((k,i)=>ids.indexOf(k)!==i),missing}
  })
  if(audit.duplicates.length||audit.missing.length)mistakes.push([state,audit])
 }
 assert.deepEqual(mistakes,[])
 await p.goto(local('approved/index.html'))
 await p.click('[data-do=more]');await p.keyboard.press('Escape')
 await p.click('[data-do=edit]');await p.keyboard.press('Escape')
 assert.equal(await p.evaluate(()=>document.activeElement.dataset.do),'edit')
 await p.emulateMedia({forcedColors:'active'})
 assert.equal(await p.locator('header [aria-pressed=true]').evaluate(e=>getComputedStyle(e).textDecorationLine),'underline')
 await p.screenshot({path:__dirname+'/approved/screenshots/1280-contrast.png'})
 await p.emulateMedia({forcedColors:'none'})
 await p.goto(local('states.html'))
 await p.screenshot({path:__dirname+'/approved/screenshots/1280-gallery.png'})
 console.log('Control names, unique IDs, dialog return and forced-colour capture checked')
 }finally{await b.close()}
})()
