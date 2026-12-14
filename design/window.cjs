const {chromium}=require(process.env.PLAYWRIGHT_PATH||'/usr/lib/node_modules/@playwright/cli/node_modules/playwright')
const assert=require('node:assert/strict')
const file=require('node:url').pathToFileURL(__dirname+'/approved/index.html').href
;(async()=>{
 const b=await chromium.launch({executablePath:process.env.CHROMIUM_PATH||'/usr/bin/chromium'})
 try{
 const p=await b.newPage({offline:true,reducedMotion:'reduce'})
 const errors=[];p.on('pageerror',e=>errors.push(e.message))
 const overflow=[]
 for(const [width,height] of [[1440,900],[1280,800],[1024,768],[800,640],[640,400]]){
  await p.setViewportSize({width,height})
  for(const state of ['today','profile','settings','stats','conflict','bulk']){
   for(const theme of ['light','dark'])for(const size of ['normal','large']){
    await p.goto(file+'?'+new URLSearchParams({state,theme,size}))
    const violations=await p.evaluate(()=>{
     const els=[document.documentElement,...document.querySelectorAll('article,.workspace,.desk,.split,.record,.spread,dialog[open],#filters,.rail')]
     return els.filter(el=>el.scrollWidth>el.clientWidth+2).map(el=>[el.tagName,el.className,el.scrollWidth-el.clientWidth])
    })
    if(violations.length)overflow.push({width,state,theme,size,violations})
    if(theme==='light'&&size==='normal'&&width===800&&['today','stats'].includes(state))await p.screenshot({path:__dirname+'/approved/screenshots/800-'+state+'.png'})
   }
  }
 }
 await p.goto(file)
 await p.click("[data-do=showList]",{timeout:1500})
 assert(await p.locator("#rows").evaluate(el=>el.clientHeight>=110))
 await p.click("[data-do=select12]");assert.equal(await p.innerText("h1"),"Saltbush")
 await p.setViewportSize({width:1280,height:800});assert(await p.locator("aside").isVisible())
 assert.equal(await p.innerText("h1"),"Saltbush")
 assert.deepEqual(errors,[])
 assert.deepEqual(overflow,[])
 await p.goto(new URL('../states.html',file).href)
 await p.selectOption('#example','conflict')
 await p.frameLocator('iframe').locator('#scenario').waitFor({timeout:2500})
 await p.click('#theme')
 await p.frameLocator('iframe').locator('html.dark').waitFor({timeout:2500})
 console.log('120 viewport, theme, size and state combinations plus state gallery passed')
 }finally{await b.close()}
})()
