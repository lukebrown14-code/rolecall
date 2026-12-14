// Use UTC arithmetic so a date remains the same local calendar day in every browser.
const stamp=n=>new Date(Date.UTC(2026,11,14+n))
const format=(n,options)=>stamp(n).toLocaleDateString('en-AU',{...options,timeZone:'UTC'})
const short=n=>stamp(n).getUTCDate()+' '+'Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec'.split(' ')[stamp(n).getUTCMonth()]
const unsentRole=r=>r&&['Lead','Draft'].includes(r.status)
const agendaIndex=r=>{
 if(!r||!(unsentRole(r)||['Applied','Interviewing','Offer'].includes(r.status)))return null
 const date=r.when.split(' · ')[0]
 if(!/^\d{1,2} [A-Z][a-z]{2}$/.test(date))return null
 const month='Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec'.split(' ').indexOf(date.slice(-3))
 const ms=Date.UTC(month===11&&parseInt(date)>=14?2026:2027,month,parseInt(date))
 const n=(ms-stamp(0))/86400000
 return Number.isInteger(n)&&short(n)===date?n:null
}
let weekStart=0
const events=n=>data.filter(r=>agendaIndex(r)===n)
const validWeek=n=>Math.min(357,Math.max(0,Math.floor(n/7)*7))
function weekTitle(){
 const month=n=>format(n,{month:'short'})
 return month(weekStart)===month(weekStart+6)?format(weekStart,{month:'long'}):month(weekStart)+' / '+month(weekStart+6)
}
function planner(){
 const panel=$('#planner')
 if(expanded||screen>2){panel.innerHTML='';return}
 const selected=current()
 const day=n=>{
   const items=events(n)
   const active=items.includes(selected)
   const label=format(n,{weekday:'long',day:'numeric',month:'long'})+' · '+(items.map(r=>r.name+(unsentRole(r)?' closes':' next step')).join(', ')||'Nothing scheduled')
   const date='<span class=date><strong>'+stamp(n).getUTCDate()+'</strong><span class=caps>'+format(n,{weekday:'short'})+'</span></span>'
   const item=r=>'<span class="event '+(r===selected?'chosen':'')+'"><b>'+(unsentRole(r)?'↗':'●')+'</b>'+esc(r.name)+'</span>'
   const names=items.length>2?item(active?selected:items[0])+'<span class=event>+ '+(items.length-1)+' more</span>':items.map(item).join('')
   return btn('date'+n,date+names,'day'+(active?' active':'')+(n===0?' current':'')+(items.length?'':' quiet'),'aria-haspopup="dialog" title="'+esc(label)+'" aria-label="'+esc(label)+'"')
 }
 const controls=btn('earlier',icon('move'),'','aria-label="Previous week" '+(!weekStart?'disabled':''))+btn('today','Today')+btn('later',icon('move'),'','aria-label="Next week" '+(weekStart===357?'disabled':''))
 panel.innerHTML='<div class=month><div><div class=caps>All Tracks</div><h2>'+weekTitle()+' '+stamp(weekStart).getUTCFullYear()+'</h2><small>↗ Closes　● Next step</small></div><div class=flex>'+controls+'</div></div>'+Array.from({length:7},(_,i)=>day(weekStart+i)).join('')
}
function agenda(n){
 const selected=current()
 const items=events(n)
 const date=short(n)
 const timing=r=>unsentRole(r)?'Closes':r.when.split(' · ')[1]||'Next step'
 const line=r=>btn('jump'+r.id,'<span class=grow><strong>'+esc(r.name)+'</strong><small>'+esc(r.title)+'</small></span><span class=appointment>'+esc(timing(r))+'<small>'+r.status+' · '+r.track+'</small></span>'+icon('move'),'option'+(selected===r?' currentRole':''))
 const schedule=unsentRole(selected)&&agendaIndex(selected)!==n?'<div class=end><span><strong>'+esc(selected.name)+'</strong><small>Correct closing date　'+esc(selected.when)+' → '+date+'</small></span>'+btn('reschedule'+n,'Set to '+date,'primary')+'</div>':''
 modal(format(n,{weekday:'long',day:'numeric',month:'long'}),'<div class=agenda><div class=caption>All Tracks · '+stamp(n).getUTCFullYear()+'</div>'+(items.length?items.map(line).join(''):'<p class=copy>No deadlines or next steps.</p>')+schedule+'</div>')
 const opener=$('.day[data-do=date'+n+']')
 if(opener){
   opener.setAttribute('aria-expanded','true')
   D.onclose=()=>opener.removeAttribute('aria-expanded')
 }
 function position(){
   const rect=opener?.getBoundingClientRect()
   const x=rect&&rect.width?rect.left+rect.width/2:innerWidth/2
   const y=rect&&rect.width?rect.bottom-1:(innerHeight-D.offsetHeight)/2
   D.style.setProperty('--x',Math.min(innerWidth-D.offsetWidth-12,Math.max(12,x-D.offsetWidth/2))+'px')
   D.style.setProperty('--y',Math.min(innerHeight-D.offsetHeight-12,y)+'px')
 }
 position()
 window.addEventListener('resize',position)
 D.addEventListener('close',()=>window.removeEventListener('resize',position),{once:true})
}
function dateAction(a){
 if(a==='earlier'||a==='later'||a==='today'){
   weekStart=a==='today'?0:validWeek(weekStart+(a==='earlier'?-7:7))
   planner()
   const next=$('[data-do='+a+']')
   ;(next.disabled?$('[data-do=today]'):next).focus()
   return true
 }
 if(a.startsWith('date')){agenda(+a.slice(4));return true}
 if(a.startsWith('reschedule')){
   const r=current()
   remember()
   r.when=short(+a.slice(10));r.history.push('14 Dec · Closing date set to '+r.when)
   done('Closing date set to '+r.when)
   return true
 }
 return false
}
