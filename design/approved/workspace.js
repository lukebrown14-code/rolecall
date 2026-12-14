// Local design fixtures only. The host supplies real reports and file operations.
const previewParams=new URLSearchParams(location.search)
const fixtureState=previewParams.get('state')
if(previewParams.get('theme')==='dark')document.documentElement.classList.add('dark')
if(previewParams.get('size')==='large')document.documentElement.classList.add('large')
const groups=['Appearance','Search','Rules','Sources','Documents','Tracking','This machine']
const chapters=['Contact','Headlines','Experience','Key skills','Summary','Evidence limits']
const contactFields=['Name','Email','Phone','Location','LinkedIn','GitHub','Work rights']
let chapter=0,pref=0,marks=null,compact=false
let desk={
 tracks:['Platform','SWE'],
 contact:['Alex River','alex@example.test','','Melbourne, VIC','','',''],
 chapters:['','Platform engineer · Developer experience','## Fern Works\n\nI shortened deployments from **22 to 8 minutes** by moving validation into the release pipeline.\n\n- Automated deployment checks\n- Helped teams diagnose failed releases','Go · SQL · CI/CD · Observability','I build tools that help engineering teams release changes safely.','No production ownership of multi-region failover.'],
 settings:{1:['Melbourne, Sydney','Remote anywhere'],2:['30','5','board 100','1mo ago = discard','12','No','6'],4:['150','350','8','12'],6:['System default','Downloads']},
 sources:[{name:'Company boards',type:'api',platform:'greenhouse',targets:'fern-works, northline',url:'',access:'public',on:true},{name:'Local listings',type:'manual',platform:'',targets:'',url:'https://example.test/jobs',access:'public',on:false}]
}
const allTracks=()=>['All Tracks',...new Set([...desk.tracks,...data.map(r=>r.track)])]
const recordLine=(name,value,action='',detail='')=>'<div class=record><strong>'+esc(name)+'</strong><div>'+esc(value)+(detail?'<small>'+esc(detail)+'</small>':'')+'</div>'+action+'</div>'
const picker=(items,index,action,label)=>'<nav class=directory aria-label="'+label+'">'+items.map((x,i)=>btn(action+'-'+i,esc(x),'','aria-pressed="'+(i===index)+'"')).join('')+'</nav>'
const heading=(title,action='')=>'<div class="space deskHead"><h1>'+title+'</h1><div class="flex wrap">'+action+'</div></div>'
const linkButton=(a,l)=>btn(a,l,'link small')
const change=(label,fn)=>{remember(screens[screen]||'Workspace');fn();done(label)}
function portfolio(){
 const info=chapter===0?contactFields.map((f,i)=>recordLine(f,desk.contact[i]||'Not set')).join(''):markdown(desk.chapters[chapter]||'Nothing here yet. Add an example from your work.')
 return heading('Profile',btn('reloadSample','Refresh','outline'))+
 (!desk.contact[0]||!desk.contact[1]?'<p class=warning>Complete Contact · Enter a name and email to finish setup.</p>':'')+
 '<div class=desk>'+picker(chapters,chapter,'section','Profile sections')+
 '<section id=portfolio>'+sub(chapters[chapter],btn(chapter?'editSection':'contact','Edit','outline'))+info+
 '<small class=origin>master-profile.md · Local preview</small></section><section class=rail><div><h3>Attachments</h3>'+slot(profile,'cv')+'</div><div><h3>Profile files</h3>'+pageLinks(profilePages)+linkButton('readLocal','Read a local .md file')+'</div></section></div>'
}
function editProfile(){
 if(chapter){
  modal('Edit '+chapters[chapter],'<label>Markdown<textarea name=text rows=10>'+esc(desk.chapters[chapter])+'</textarea></label>','Save section',o=>change('Section saved',()=>desk.chapters[chapter]=o.text))
 }else modal('Edit Contact','<div class=fieldset>'+contactFields.map((f,i)=>field(f.toLowerCase().replace(' ',''),f,desk.contact[i],i===1?'email':'text')).join('')+'</div>','Save Contact',o=>{
  if(!o.name||!o.email)return 'Enter a name and email address.'
  change('Contact saved',()=>{desk.contact=Object.values(o);owner=o.name;email=o.email})
 })
}
function masterProfile(){
 return '# '+desk.contact[0]+'\n\n'+chapters.map((c,i)=>'## '+c+'\n\n'+(i?desk.chapters[i]:contactFields.map((f,j)=>f+' · '+(desk.contact[j]||'Not set')).join('\n\n'))).join('\n\n')
}
const prefFields={
 1:[['Places'],['Remote roles',['Remote anywhere','Only in search area','Exclude remote']]],
 2:[['Max posting age','days'],['Expiry warning','days'],['Applicant caps'],['Ambiguous age labels'],['Max contract length','months'],['Needs sponsorship',['Yes','No']],['Contract cap (visa)','months']],
 4:[['Minimum cover letter','words'],['Maximum cover letter','words'],['Minimum key skills','skills'],['Maximum key skills','skills']],
 6:[['Editor'],['Downloads folder']]
}
const purpose=['Choose display settings for this window.','Set where you will consider working. Empty places include every location.','Limits guide imported listings. Changing them leaves existing records intact.','Source checks use sample results. No network requests are made.','Reference limits for your own documents. Nothing is generated.','A Track groups related roles. A Track in use cannot be removed.','Paths belong to this device. The Workspace stays fixed during the session.']
function prefs(){
 let rows=''
 if(pref===0)rows=recordLine('Theme',document.documentElement.classList.contains('dark')?'Dark':'Light',btn('theme','Switch theme','outline'))+
 recordLine('Text size',document.documentElement.classList.contains('large')?'120%':'100%',btn('size','Change size','outline'))+
 recordLine('List density',compact?'Compact':'Comfortable',btn('density',compact?'Comfortable':'Compact','outline'))
 if(prefFields[pref])rows=prefFields[pref].map(([name,type],i)=>recordLine(name,(desk.settings[pref][i]||'Not set')+(typeof type==='string'?' '+type:''),linkButton('setting-'+i,'Edit'))).join('')
 if(pref===1)rows+=recordLine('Blockers','2 signals','','Read only · sponsorship unavailable, location excluded')
 if(pref===3)rows=desk.sources.map((s,i)=>recordLine(s.name,s.on?'On':'Off','<div class="flex wrap">'+linkButton('source-'+i,'Edit')+linkButton('switch-'+i,s.on?'Turn off':'Turn on')+linkButton('check-'+i,'Check')+'</div>',[s.type,s.platform,s.targets||s.url].filter(Boolean).join(' · '))).join('')+btn('source-new','＋ Add source','outline')
 if(pref===5)rows=desk.tracks.map((t,i)=>recordLine(t,data.filter(r=>r.track===t).length+' applications','<div class="flex wrap">'+linkButton('rename-'+i,'Rename')+(i?linkButton('raise-'+i,'Move up'):'')+linkButton('trackRemove-'+i,'Remove')+'</div>')).join('')+btn('trackAdd','＋ Add Track','outline')+sub('Reminders')+recordLine('Follow-up period',days+' days',linkButton('days','Edit'),'config.toml · Sample dates stay fixed')
 if(pref===6)rows=recordLine('Workspace','Sample workspace','','Read only')+rows+sub('Workspace tools')+btn('reloadSample','Rescan','outline')+btn('help','Workspace help','link')
 return heading('Settings')+'<div class=desk>'+picker(groups,pref,'pref','Settings groups')+'<section>'+sub(groups[pref])+rows+'</section><section class=rail><div><h3>'+(pref===0?'Window':pref===6?'config.toml':'workspace.json')+'</h3><p>'+purpose[pref]+'</p><small>Sample changes last until reload.</small></div></section></div>'
}
function editSetting(i){
 const [label,type]=prefFields[pref][i],values=desk.settings[pref]
 modal('Edit '+label,(Array.isArray(type)?choose('value',label,type,values[i]):field('value',label+(type?' · '+type:''),values[i],type?'number':'text')),'Save',o=>{
  if(typeof type==='string'&&(!Number.isInteger(+o.value)||+o.value<1))return 'Enter a positive whole number.'
  if(pref===4&&(i%2?+o.value<+values[i-1]:+o.value>+values[i+1]))return 'The minimum cannot exceed the maximum.'
  change(label+' saved',()=>values[i]=o.value)
 })
}
function editSource(i){
 const s=desk.sources[i]||{on:true}
 modal('Source','<div class=fieldset>'+field('name','Source name',s.name)+choose('type','Type',['api','manual','browser'],s.type)+field('platform','API platform',s.platform)+field('targets','API targets',s.targets)+field('url','Listing URL',s.url)+field('access','Access',s.access||'public')+'</div>','Save source',o=>{
  if(!o.name||desk.sources.some(x=>x!==s&&x.name.toLowerCase()===o.name.toLowerCase()))return 'Use a unique source name.'
  if(o.type==='api'&&(!o.platform||!o.targets))return 'Enter a platform and at least one API target.'
  if(o.type!=='api'&&!validURL(o.url))return 'Enter an HTTPS listing URL.'
  change('Source saved',()=>{Object.assign(s,o);if(!desk.sources.includes(s))desk.sources.push(s)})
 })
}
function trackAction(action,i){
 const t=desk.tracks[i],uses=data.filter(r=>r.track===t)
 if(action==='raise')return change('Track reordered',()=>desk.tracks.splice(i-1,0,...desk.tracks.splice(i,1)))
 if(action==='trackRemove'){
  if(uses.length)return modal('Track in use',copy(t+' · '+uses.length+' applications including '+uses.slice(0,3).map(r=>r.name).join(', '))+btn('inspectTrack-'+i,'View applications','primary wide'))
  return modal('Remove Track?',copy(t+' has no applications.'),'Remove',()=>change('Track removed',()=>desk.tracks.splice(i,1)))
 }
 modal(t?'Rename Track':'Add a Track',field('name','Track name',t||'')+(t&&uses.length?'<label class=pick><input type=checkbox name=confirmTrack>Update '+uses.length+' applications. This rename cannot be undone.</label>':''),'Save Track',o=>{
  if(!o.name||allTracks().some(n=>n!==t&&n.toLowerCase()===o.name.toLowerCase()))return 'Use a unique Track name.'
  if(!t)return change('Track saved',()=>desk.tracks.push(o.name))
  if(uses.length&&!o.confirmTrack)return 'Confirm the number of records to update.'
  desk.tracks[i]=o.name
  uses.forEach(r=>r.track=o.name)
  for(const state of saved.values())if(state.track===t)state.track=o.name
  prior=null;D.close();render();toast('Track renamed · '+uses.length+' applications')
 })
}
function report(){
 if(!data.length)return heading('Stats')+sub('No applications yet')+btn('add','Add a lead','primary')

 const set=data.filter(r=>track==='All Tracks'||r.track===track)
 const sent=set.filter(r=>r.sent),eligible=sent.filter(r=>r.id>=11&&r.id<=15)
 const rate=xs=>xs.length?Math.round(100*xs.filter(r=>r.response).length/xs.length)+'%':'—'
 const by=t=>sent.filter(r=>r.track===t)
 const metrics=[['Lead',set.length],['Draft',set.filter(r=>r.sent||r.status==='Draft'||r.history.some(s=>s.endsWith('Draft'))).length],['Applied',sent.length],['Interviewing',sent.filter(r=>r.response).length],['Offer',set.filter(r=>r.id===14||r.history.some(s=>s.endsWith('Offer'))).length]]
 const weekly=Array.from({length:12},(_,i)=>i===6?eligible.length:i===11?sent.length-eligible.length:0)
 const max=Math.max(1,...weekly)
 const counts=weekly.map((n,i)=>'<div class=week><span>'+n+'</span><i style="height:'+Math.max(2,Math.round(n/max*80))+'px"></i><small>'+short((i-11)*7).replace(' ','<span>')+'</span>'+'</small></div>').join('')
 const trackRows=allTracks().slice(1).sort((a,b)=>by(b).length-by(a).length).map(t=>{
  const xs=eligible.filter(x=>x.track===t)
  return '<tr><th scope=row>'+esc(t)+'</th><td>'+by(t).length+'</td><td>'+xs.length+'</td><td>'+xs.filter(r=>r.response).length+'</td><td>'+rate(xs)+'</td></tr>'
 }).join('')
 const due=set.filter(r=>dueNow(r)||booked(r)||unsentRole(r)&&soon(r)).sort((a,b)=>dateRank(a)-dateRank(b))
 const closed=set.filter(r=>inView('Closed',r))
 return heading('Stats',menu('track','Track',allTracks(),track)+btn('add','＋ Add','outline'))+
 '<div class=split><section>'+sub('Ever reached')+'<div class=funnel>'+metrics.map(([s,n])=>'<b>'+s+'</b><div class=stripe aria-hidden=true>'+set.map((r,i)=>'<i class="'+(i>=n?'off':'')+'"></i>').join('')+'</div><strong>'+n+'</strong>').join('')+'</div><p>'+closed.length+' closed · '+set.filter(r=>r.status==='Dismissed').length+' dismissed</p>'+
 sub('Response rate','<h2 class=accent>'+rate(eligible)+'</h2>')+copy(eligible.length?eligible.filter(r=>r.response).length+' of '+eligible.length+' eligible applications reached Interviewing or Offer.':'No eligible applications yet.')+'<small>'+ (sent.length-eligible.length)+' too recent · '+days+' day window · Sample cohort</small></section>'+
 '<section>'+sub('Applied per week')+'<div class=weeks>'+counts+'</div><p>'+weekly[11]+' this week · Peak '+Math.max(...weekly)+' · '+(sent.length/12).toFixed(1)+' per week</p>'+
 (track==='All Tracks'?'<div id=byTrack>'+sub('By Track')+'<table><thead><tr><th>Track</th><th>Sent</th><th>Eligible</th><th>Responses</th><th>Rate</th></tr></thead><tbody>'+trackRows+'</tbody></table></div>':'')+'</section></div>'+
 sub('Now',linkButton('today','Open Today'))+'<p>'+pipeline.map(s=>s+' '+set.filter(r=>r.status===s).length).join(' · ')+'</p><div class=dueList>'+due.map(r=>btn('jump'+r.id,esc(r.name)+'<small>'+esc(task(r))+'</small>','option')).join('')+'</div>'+
 '<div class=split><section>'+sub('Close reasons')+copy(closed.map(r=>r.name+' · '+(r.closeReason||'No reason recorded')).join('\n')||'No closed applications.')+'</section><section>'+sub('Insights')+copy(set.some(r=>r.gap)?'Multi-region failover · 1 application mentions this gap.':'No recurring gaps recorded.')+'</section></div>'
}

const validURL=v=>{try{return new URL(v).protocol==='https:'}catch{return false}}
function bulkRow(r){
 return marks?'<div class=marked><input id=mark'+r.id+' type=checkbox aria-label="Select '+esc(r.name)+'" '+(marks.has(r.id)?'checked':'')+'>'+row(r)+'</div>':row(r)
}
function bulkBar(){
 const bar=$('#asideEnd')
 if(!marks){
  if(screen>=0&&screen<=2&&shown.length)bar.insertAdjacentHTML('beforeend',linkButton('bulk','Select'))
  return
 }
 bar.innerHTML=linkButton('markAll',marks.size===shown.length?'Clear all':'Select all')+
 btn('batchMove','Move ('+marks.size+')','primary small',marks.size?'':'disabled')+linkButton('stopBulk','Cancel')
}
function batch(){
 const records=shown.filter(r=>marks.has(r.id))
 if(records.some(r=>edits.has(r.id)))return toast('Save or cancel edits on selected records first.')
 const options=['Draft','Lead','Dismissed','Applied','Interviewing','Offer','Rejected','Withdrawn'].filter(s=>records.every(r=>r.status!==s))
 modal('Move '+records.length+' applications',choose('destination','New status',['Choose status',...options])+'<div id=batchList></div>','Confirm move',o=>{
  if(!options.includes(o.destination))return 'Choose a destination.'
  for(const r of records.filter(booked)){
   if(!o['plan'+r.id])return 'Choose what to do with the appointment for '+r.name+'.'
   if(o['plan'+r.id]==='reschedule'&&!parseDate(o['date'+r.id]))return 'Enter a valid date for '+r.name+'.'
  }
  if(o.destination==='Applied'&&!o.confirmSent)return 'Confirm you applied outside Rolecall.'
  remember(records.map(r=>r.name).join(', '))
  for(const r of records)applyStatus(r,o.destination,{plan:o['plan'+r.id],newDate:o['date'+r.id],sentResume:o['resume'+r.id],sentCover:o['cover'+r.id],reason:o.reason},true)
  marks=null
  done('Moved '+records.length+' to '+o.destination)
 })
 const destination=D.querySelector('select')
 destination.onchange=()=>{
  $('#err').textContent=''
  const sent=destination.value==='Applied'
  $('#batchList').innerHTML=records.map(r=>'<div class=batchRecord><strong>'+esc(r.name)+'</strong> · '+r.status+
   (booked(r)?'<fieldset><legend>'+esc(r.when)+'</legend><div class="flex wrap">'+['Keep','Reschedule','Clear'].map(v=>'<label class=pick><input type=radio name=plan'+r.id+' value='+v.toLowerCase()+'>'+v+'</label>').join('')+'</div><div hidden>'+field('date'+r.id,'New appointment')+'</div></fieldset>':'')+
   (sent?(missing(r).length?'<small class=error>Missing '+missing(r).map(k=>labels[k]).join(' and ')+'</small>':'')+Object.entries(r.files).map(([k,f])=>'<label class=pick><input type=checkbox name="'+k+r.id+'">'+esc(f.name)+'</label>').join(''):'')+'</div>').join('')+
   (sent?'<label class=pick><input type=checkbox name=confirmSent>I applied to all these roles outside Rolecall. Only ticked files will be recorded.</label>':'')+
   (['Rejected','Withdrawn'].includes(destination.value)?field('reason','Shared close reason · optional'):'')
  for(const r of records.filter(booked)){
   const date=D.querySelector('[name=date'+r.id+']')
   hint(date,true)
   D.querySelectorAll('[name=plan'+r.id+']').forEach(el=>el.onchange=()=>date.closest('label').parentElement.hidden=el.value!=='reschedule')
  }
 }
 destination.onchange()
}
function closeForm(){
 const form=D.querySelector('form')
 if(!form?.dataset.changed||!form.querySelector('textarea,input[type=text],input[type=email],input[type=number]'))return D.close()
 if($('#discard'))return $('#discard').remove()
 const block=document.createElement('div')
 block.id='discard'
 block.innerHTML='<strong>Discard changes?</strong><p>Your edits have not been saved.</p><div class=end>'+btn('keepEdit','Keep editing','outline')+btn('discard','Discard','solid')+'</div>'
 form.append(block);block.querySelector('button').focus()
}
D.addEventListener('cancel',e=>{e.preventDefault();closeForm()})
D.addEventListener('input',e=>{if(!e.target.matches('[type=radio]'))D.querySelector('form').dataset.changed='1'})
function deskAction(a,r){
 if(a.startsWith('fixture')){fixtureAction(a);return true}
 const [action,key]=a.split('-'),i=Number(key)
 switch(action){
 case 'showList':
  showPane(!$('main').classList.contains('browsing'))
  if($('main').classList.contains('browsing'))Q.focus()
  else A.focus()
  break
 case 'discard':D.close();break
 case 'keepEdit':$('#discard').remove();D.querySelector('input,textarea')?.focus();break
 case 'bulk':marks=new Set();list();break
 case 'stopBulk':marks=null;list();break
 case 'markAll':marks=marks.size===shown.length?new Set():new Set(shown.map(x=>x.id));list();break
 case 'batchMove':batch();break
 case 'section':chapter=i;other();break
 case 'pref':pref=i;other();break
 case 'editSection':case 'contact':editProfile();break
 case 'setting':editSetting(i);break
 case 'trackAdd':case 'rename':case 'trackRemove':case 'raise':trackAction(action,i);break
 case 'inspectTrack':D.close();navigate(SEARCH);track=desk.tracks[i];view='All applications';Q.value='';render();break
 case 'source':editSource(i);break
 case 'switch':change('Source updated',()=>desk.sources[i].on=!desk.sources[i].on);break
 case 'check':modal('Source check',copy(desk.sources[i].name+' · Sample result · 12 listings available. No connection was made.'));break
 case 'density':compact=!compact;document.documentElement.classList.toggle('dense',compact);other();break
 case 'reloadSample':toast('Sample refreshed · Your edits are preserved');break
 case 'help':modal('Workspace help',copy('Filter searches the current list. Search all includes people. Use Select to move visible records together. Open a date for the day’s schedule. Only the latest change can be undone.')+sub('Local files')+copy('The sample stays in this window until reload. External actions are previews.'));break
 case 'inventory':inventory(r);break
 case 'editorPreview':toastPreview('Open in editor',r.name+' · Application folder');break
 case 'facts':modal(esc(r.name)+' · Job ad',recordLine('Employer',r.name)+recordLine('Recruiter',r.agency||'Not recorded')+recordLine('Source',r.source||'Manual')+recordLine('Location',r.location||'Unknown')+recordLine('Terms',r.terms||'Unknown')+recordLine('Salary',r.salary||'Not listed')+recordLine('Posted',r.posted||'Unknown')+recordLine('Listing',r.url||'No URL')+
 (r.url?btn('adPreview','Open ad','outline')+btn('adCopy','Copy link','link'):'')+sub('Description')+markdown(pages(r)['jd.md']||'No description saved.'));break
 case 'adPreview':case 'adCopy':toastPreview(action==='adCopy'?'Copy link':'Open in browser',r.url);break
 case 'sampleFetch':{
  const form=D.querySelector('form')
  if(!validURL(form.elements.url.value)){$('#err').textContent='Enter an HTTPS job ad URL.';break}
  $('#err').textContent=''
  for(const [k,v] of Object.entries({name:'Cedar Lake',title:'Platform Engineer',location:'Melbourne',jd:'Improve developer tooling and release reliability.'}))if(!form.elements[k].value)form.elements[k].value=v
  form.dataset.changed='1';$('#fetchResult').textContent='Sample details filled · Review before saving. No request sent.'
  break
 }
 case 'allMatches':{const q=Q.value;navigate(SEARCH);Q.value=q;list();break}
 default:return false
 }
 if(['section','pref','density','switch','raise'].includes(action))A.querySelector('[data-do="'+a+'"]')?.focus({preventScroll:true})
 return true
}
function inventory(r){
 const docs=pages(r)
 const inputs=['jd.md','fit.md','gaps.md'].map(k=>recordLine(k,docs[k]?'Available':'Missing',docs[k]?linkButton('pageFile:'+k,'Read'):'')).join('')
 const working=['resume','cover'].map(k=>{
  const file=r.files[k]
  return recordLine(labels[k],file?.name||(k==='cover'&&r.only?'Optional':'Missing'),file?linkButton((readable(file)?'read-':'download-')+k,readable(file)?'Read':'Download'):'')
 }).join('')
 modal('Files · '+esc(r.name),sub('Inputs')+inputs+sub('Working documents')+working+
 sub('Sent copies')+copy(r.submissions?.length?r.submissions.map(x=>x.date+' · '+Object.keys(x.files).length+' files').join('\n'):'No submission recorded.')+
 btn('editorPreview','Open in editor · Preview','outline'))
}
function toastPreview(title,value){D.close();modal(title+' · Preview',copy(value)+copy('No external action was taken.'))}
Object.assign(data[6],{agency:'Stone Recruitment',url:'https://example.test/lumen',posted:'9 Dec 2026',source:'Company boards'})
const scenarios={
 setup:['Open a Workspace','Choose a local folder or create an empty Workspace. Your applications and profile stay on this device.','Choose sample folder','Create empty sample'],
 empty:['No applications yet','Start with a role you want to consider. Company and role title are required.','Add a lead','Open Profile'],
 loading:['Reading applications…','12 of 18 folders checked. You can stop without changing the Workspace.','Finish preview','Stop'],
 unreadable:['Can’t read SWE / Cedar Lake','meta.yml · Line 4 · An indented field belongs inside the status log. This record is excluded from reports.','Preview in editor','Rescan'],
 conflict:['This record changed elsewhere','Your unsaved appointment is still available. Compare the two versions before continuing.','Keep editing','Use disk version'],
 offline:['Workspace unavailable','The folder cannot be reached. Changes are paused. Reconnect the drive or choose a different Workspace.','Retry','Choose folder'],
 collision:['Resume.pdf already exists','Downloads already contains this filename. Choose what happens to this copy.','Skip file','Replace file','Replace all','Stop'],
 refresh:['New changes available','Three applications changed on disk. Your selected role and filter will stay in place.','Refresh list','Later'],
 config:['Settings could not reload','config.toml · Line 8, column 3 · Expected a number of days. Previous values are still in effect. Editing this file is paused.','Preview in editor','Reload settings'],
 partial:['2 of 3 changes saved','Arc & Vale and Saltbush changed. Relay House was edited elsewhere. Only successful changes belong to this undo.','Review Relay House','Undo two changes'],
 changed:['Discard changes before closing?','Your draft for Northline has unsaved changes. Return to the form or explicitly discard them.','Keep editing','Discard'],
 failure:['Submission record could not be saved','Could not copy the resume into the submitted folder. Status remains Draft. Check folder permissions before retrying.','Retry copy','Return to draft']
}
function showFixture(){
 if(fixtureState==='files'){select(0);inventory(current());return}
 if(fixtureState==='firstRun'){
  desk.contact.fill('');navigate(4);editProfile();return
 }
 if(fixtureState==='conflict')select(13)
 if(fixtureState==='config'){pref=6;navigate(5)}
 if(fixtureState==='profile'){navigate(4);return}
 if(fixtureState==='stats'){navigate(3);return}
 if(fixtureState==='settings'){pref=2;navigate(5);return}
 if(fixtureState==='bulk'){navigate(0);marks=new Set([6,7]);list();batch();return}
 if(fixtureState==='emptyStats'){data=[];navigate(3);return}

 const state=scenarios[fixtureState]
 if(!state)return
 if(fixtureState==='empty'){data=[];render()}
 if(['failure','collision','changed'].includes(fixtureState))select(0)
 const [title,message,...actions]=state
 const choices=actions.map((label,i)=>btn('fixture'+i,label,i===0?'primary':'outline')).join('')
 modal(title,'<section id=scenario>'+copy(message)+(fixtureState==='loading'?'<progress max=18 value=12 aria-label="Folders read"></progress>':'')+
 (fixtureState==='conflict'?recordLine('Your draft','16 Dec · 2pm')+recordLine('On disk','15 Dec · 10am'):'')+
 '<div class="end wrap">'+choices+'</div><small class=origin>State example · No changes to local files</small></section>')
 $('#scenario button').focus()
}
function fixtureAction(a){
 D.close()
 const label=scenarios[fixtureState][2+Number(a.slice(7))]
 if(label==='Add a lead')return edit(true)
 if(label==='Open Profile')return navigate(4)
 if(label==='Create empty sample'){data=[];render();return}
 if(label==='Keep editing'){
  if(fixtureState==='changed')return edit(false)
  select(13);inlineEdit(current(),false);$('#inlineValue').value='16 Dec · 2pm';$('#inlineValue').oninput();return
 }
 if(label==='Use disk version'||label==='Review Relay House')return select(13)
 if(label==='Reload settings')return navigate(5)
 if(label==='Choose folder')return modal('Choose a Workspace',copy('Local folder picker · Preview only'))
 toast('Preview · '+label+' · No files changed')
}

const narrow=matchMedia('(max-width:57rem)')
function updateSwitch(){
 const listOpen=$('main').classList.contains('browsing')
 $('#paneSwitch').innerHTML=btn('showList',listOpen?'View record →':'← '+screens[screen]+' list','link')+'<strong>'+esc(current()?.name||'No results')+'</strong>'
}
function showPane(listOpen){
 $('main').classList.toggle('browsing',narrow.matches&&listOpen)
 if(narrow.matches&&listOpen){expanded=false;$('aside').hidden=false;$('aside').style.display=''}
 updateSwitch()
}
narrow.onchange=()=>showPane(false)
