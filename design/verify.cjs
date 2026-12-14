const {chromium}=require(process.env.PLAYWRIGHT_PATH||'/usr/lib/node_modules/@playwright/cli/node_modules/playwright')
const assert=require('node:assert/strict')
const local=path=>require('node:url').pathToFileURL(__dirname+'/'+path).href
const lum=rgb=>rgb.match(/[\d.]+/g).slice(0,3).map(x=>x/255).reduce((n,c,i)=>n+[.2126,.7152,.0722][i]*(c<=.04045?c/12.92:((c+.055)/1.055)**2.4),0)
;(async()=>{
 const browser=await chromium.launch({executablePath:process.env.CHROMIUM_PATH||'/usr/bin/chromium'})
 try{
 const p=await browser.newPage({offline:true,reducedMotion:'reduce'})
 p.setDefaultTimeout(2500)
 const errors=[]
 p.on('pageerror',e=>errors.push(e.message))
 const click=a=>p.locator('[data-do="'+a+'"]:visible').first().click()
 const shot=n=>p.screenshot({path:__dirname+'/approved/screenshots/'+p.viewportSize().width+'-'+n+'.png'})
 const fit=async()=>assert.deepEqual(await p.evaluate(()=>[document.documentElement,...document.querySelectorAll('header,article,.spread,.rail,.specimen,dialog[open]')].filter(e=>e.scrollWidth>e.clientWidth+1).map(e=>[e.tagName,e.className,e.scrollWidth-e.clientWidth])),[])
 for(const [width,height] of [[1440,900],[1280,800],[1024,768]]){
 await p.setViewportSize({width,height})
 await p.goto(local('approved/index.html'))
 assert.equal(await p.locator("nav[aria-label]").count(),2)
 await fit()
 await p.keyboard.press('Tab')
 assert.equal(await p.evaluate(()=>document.activeElement.dataset.do),'today')
 assert.equal(await p.evaluate(()=>getComputedStyle(document.activeElement).outlineWidth),'3px')
 await click('more');await p.locator('#morePanel button').first().waitFor()
 await p.waitForFunction(()=>document.activeElement.dataset.do==='page3')
 await p.keyboard.press('ArrowDown');assert.equal(await p.evaluate(()=>document.activeElement.dataset.do),'page4')
 await p.keyboard.press('Escape')
 await click('select0');await click('edit')
 await p.fill('[name=when]','31 Feb');await p.click('dialog .primary')
 assert.equal(await p.locator("dialog [name=when]").getAttribute("aria-invalid"),"true")
 assert(await p.locator("dialog .primary").evaluate(el=>el.getBoundingClientRect().bottom<=el.closest("dialog").getBoundingClientRect().bottom))
 await fit();if(width===1280)await shot('error')
 await click('cancel');await click('discard')
 await p.fill('#q','zzzzzz');await fit();if(width===1280)await shot('empty')
 await p.fill('#q','');await click('select0')
 await p.evaluate(()=>{const r=current();r.name='LongCompany'.repeat(10);r.title='Platform and integration lead '.repeat(7);r.files.resume=new File(['test'],'portfolio'.repeat(20)+'.md');render()})
 await fit()
 await click('more');await click('page5');await click('size');await click('today');await click('select0')
 await fit()
 if(width===1280)await shot('stress')
 for(const dark of [false,true]){
 await p.goto(local('components/index.html'))
 if(dark)await p.click('#theme')
 await fit()
 const colors=await p.evaluate(()=>Object.fromEntries(['paper','index','ink','gray','blue','red','acid','on-selection','hover','line'].map(k=>{
 const e=document.createElement('span');e.style.color='var(--'+k+')';document.body.append(e);const c=getComputedStyle(e).color;e.remove();return [k,c]})))
 if(width===1280){
 for(const [a,b] of [['ink','paper'],['gray','index'],['gray','paper'],['blue','paper'],['blue','index'],['red','paper'],['on-selection','acid'],['blue','hover']]){
 const x=lum(colors[a]),y=lum(colors[b]),ratio=(Math.max(x,y)+.05)/(Math.min(x,y)+.05)
 console.log(dark?'dark':'light',a,b,ratio.toFixed(2));assert(ratio>=4.5)
 }}
 if(width>=1280)await shot(dark?'kit-dark':'kit')
 await p.click('#size');await fit()
 await p.click('#open');await p.locator('dialog[open]').waitFor();await fit()
 await p.keyboard.press('Escape');assert.equal(await p.evaluate(()=>document.activeElement.id),'open')
 assert(await p.evaluate(()=>[...document.querySelectorAll('*')].every(e=>getComputedStyle(e).transitionDuration==='0s')))
 }}
 assert.deepEqual(errors,[]);console.log('Reference and component checks passed')
 }finally{await browser.close()}
})()
