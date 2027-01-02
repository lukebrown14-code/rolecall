/* First run, help, recovery, loading and failure states. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;

  RC.views.welcome = () => {
    const p = RC.state.profile;
    const hasLead = RC.state.apps.length > 0;
    const hasContact = !!(p.contact.Name && p.contact.Email);
    const step = (done, title, body) => '<li class="led' + (done ? ' done' : '') + '"><div class="when">' + (done ? '<span class="done-mark">' + icon('check') + 'Done</span>' : '') + '</div><div class="what"><h2>' + title + '</h2>' + body + '</div></li>';
    return {
      title: 'Start',
      html: '<div class="welcome"><header class="day-title"><h1>' + D.long(RC.state.today) + '</h1><p class="day-line">This page is blank. One role is enough to start it.</p></header>' +
        '<ol class="steps ledger">' +
        step(hasLead, 'Write down a role you are looking at', hasLead ? '<p><a href="#/today">It is on Today.</a></p>' :
          '<p class="muted">Company and title are enough. With a closing date, it appears here on the day.</p>' +
          '<form class="first-add" data-submit="first-add" novalidate>' +
          UI.field('Company', '<input class="input" id="w-company" autocomplete="off" data-focus="w-company">', { id: 'w-company' }) +
          UI.field('Title', '<input class="input" id="w-title" autocomplete="off" data-focus="w-title">', { id: 'w-title' }) +
          UI.field('Closes', '<input class="input" id="w-closes" placeholder="next friday" autocomplete="off" data-focus="w-closes">', { id: 'w-closes', optional: true }) +
          '<button type="submit" class="btn primary">Add Lead</button></form>') +
        step(hasContact, 'Say who you are, when you want documents', hasContact ? '<p>Contact saved.</p>' : '<p class="muted">Name and email go on every resume. Import an old resume or type them.</p><p class="row">' + UI.link('Add your details', '#/profile/contact', {}) + UI.link('Import a resume', '#/profile/start', { kind: 'quiet' }) + '</p>') +
        step(!!RC.state.client, 'Connect an AI client, if you use one', RC.state.client ? '<p>' + esc(RC.state.client.name) + ' is connected.</p>' : '<p class="muted">Optional. It can save Leads and draft documents. Everything else works without it.</p><p class="row">' + UI.link('How to connect', '#/settings/connect', { kind: 'quiet' }) + '</p>') +
        '</ol>' + (RC.state.updates.automatic === null ? '<div class="ask-once"><p>May Rolecall look for updates by itself? GitHub will see your internet address. Nothing about you or your applications is sent.</p><p class="row">' + UI.btn('Yes, look for updates', 'update-auto', { on: 1 }, { kind: 'small', focus: 'ua-1' }) + UI.btn('No, I will check', 'update-auto', { on: '' }, { kind: 'small', focus: 'ua-0' }) + '</p></div>' : '') + '<p class="private-note">Your records stay on this computer. Rolecall never submits an application or sends a message.</p></div>'
    };
  };
  RC.actions['first-add'] = (d, form) => {
    const v = (id) => form.querySelector('#' + id).value.trim();
    UI.fieldError(form, 'w-company', ''); UI.fieldError(form, 'w-title', ''); UI.fieldError(form, 'w-closes', '');
    if (!v('w-title')) UI.fieldError(form, 'w-title', 'Add the job title.');
    if (!v('w-company')) UI.fieldError(form, 'w-company', 'Add the company name.');
    if (!v('w-company') || !v('w-title')) return null;
    const closes = v('w-closes') ? D.fromWords(v('w-closes'), RC.state.today) : null;
    if (v('w-closes') && !closes) return UI.fieldError(form, 'w-closes', 'Not a date. Try “next friday”.');
    const track = RC.state.tracks[0] ? RC.state.tracks[0].name : 'General';
    const { entry } = RC.addApplication({ company: v('w-company'), title: v('w-title'), closes, track });
    if (entry.failed) { UI.done(entry); return null; }
    RC.go('#/today');
    RC.render();
    UI.toast('Added. ' + (closes ? v('w-company') + ' closes ' + D.withDay(closes) + '.' : 'Add a closing date when you know it.'), entry);
    return null;
  };

  const defs = (rows) => '<dl class="defs">' + rows.map((x) => '<div><dt>' + x[0] + '</dt><dd>' + x[1] + '</dd></div>').join('') + '</dl>';
  RC.views.help = () => ({
    title: 'Help',
    html: UI.viewHead('Help') + '<div class="help">' +
      '<section><h2>Where things are</h2>' + defs([['Today', 'What is booked, closing or late, with follow-ups beside it.'], ['Leads', 'Saved ads you have not decided on. Click one for a quick summary. Dismissed and filtered ones are tabs there.'], ['Preparing', 'Shortlisted and Draft applications, and which files are ready.'], ['Waiting to hear', 'Applications you sent, and how long each has been silent.'], ['Interviews & offers', 'The live ones. Compare puts them side by side.'], ['All applications', 'Everything. Closed ones are a tab there.'], ['Search', 'Names, people, your notes, interviews and ads, open or closed.'], ['Put a Status right', 'Click the Status word on a record, then “Put it back”.'], ['Undo', 'At the foot of the side bar, and in the message after each change.']]) + '</section>' +
      '<section><h2>Words</h2>' + defs([['Lead', 'A saved ad you have not committed to.'], ['Fit', 'How well you match the role: Strong, Good, Marginal or Poor.'], ['Interest', 'How much you want it: High, Medium or Low. Separate from Fit.'], ['Status', 'Where an application is. Only you set it.'], ['Ready', 'Every file the ad needs is there to send.'], ['Dismissed', 'You decided against it. It is kept, and can be restored.'], ['Filtered', 'One of your own search rules set the ad aside.'], ['Closed', 'You applied, and it ended.'], ['Track', 'A group of similar roles you are pursuing.'], ['Guardrail', 'What your AI client may change: Block, Ask each time or Allow.'], ['Response', 'A sent application that reached an interview or offer.'], ['PDF ready', 'A document whose current text has a PDF.']]) + '</section>' +
      '<section><h2>Using the keyboard</h2>' + defs([['Tab, Enter', 'Move between controls and use one.'], ['Up, Down, Home, End', 'Move through a list. On Leads, an open summary follows.'], ['Shift and a tick box', 'Tick every row between two.'], ['Ctrl F', 'Filter the list you are on, or search.'], ['Ctrl Z', 'Undo the last change, outside a text box.'], ['Escape', 'Close a menu or dialog. It asks before discarding what you typed.']]) + '</section>' +
      '<section class="demo"><h2>Problems, to try</h2><p class="muted">Part of the demonstration. In the finished app these happen by themselves.</p><ul class="plain-list">' +
      '<li>' + UI.btn('Make the next save fail', 'trouble', { kind: 'full' }, { kind: 'small', focus: 'tr-1' }) + UI.btn('Make the next save wait', 'trouble', { kind: 'locked' }, { kind: 'small', focus: 'tr-2' }) + (RC.trouble === 'readonly' ? UI.btn('Allow saving again', 'trouble', { kind: '' }, { kind: 'small', focus: 'tr-3' }) : UI.btn('Make the Workspace read-only', 'trouble', { kind: 'readonly' }, { kind: 'small', focus: 'tr-3' })) + '</li>' +
      '<li class="row">' + [['Change a record while I edit it', 'clash'], ['Lose the Downloads folder', 'nodownloads'], ['Break two records', 'unread'], ['Open after an update', 'updated']].map((x, i) => UI.btn(x[0], 'trouble', { kind: x[1] }, { kind: 'small', focus: 'tr-' + (i + 4) })).join('') + '</li>' +
      '<li class="row"><span class="muted">An AI task that</span>' + [['needs an answer', 'answer'], ['needs a sign-in', 'signin'], ['needs approval', 'approval'], ['stopped', 'interrupted']].map((x, i) => UI.btn(x[0], 'trouble', { kind: 'task-' + x[1] }, { kind: 'small', focus: 'tk-' + i })).join('') + '</li>' +
      '<li><a href="#/recovery">The Workspace folder is missing</a></li><li><a href="#/state/loading">Opening a large Workspace</a></li></ul></section></div>'
  });

  RC.views.recovery = () => ({
    title: 'Workspace missing', cls: 'alone',
    html: '<div class="recovery" role="alert"><h1>Couldn’t open your Workspace</h1><p><code>/home/casey/Documents/Job search 2026</code></p><p>The folder does not exist. It may have been moved or renamed, or a drive is not connected.</p><p class="muted">Nothing has been deleted by Rolecall.</p><div class="row">' + UI.btn('Choose the folder', 'choose-folder', {}, { kind: 'primary', focus: 'rc-1' }) + UI.btn('Create a new Workspace', 'new-workspace', {}, { focus: 'rc-2' }) + UI.btn('Try again', 'retry', {}, { kind: 'quiet', focus: 'rc-3' }) + '</div></div>'
  });
  RC.actions['choose-folder'] = () => UI.toast('A folder picker opens here (not available in the prototype).');
  RC.actions['new-workspace'] = () => UI.confirm('Create a new, empty Workspace?', 'Your old folder is not touched.', 'Create', () => { location.href = location.pathname + '?scenario=new#/welcome'; });
  RC.actions.retry = () => { UI.toast('Found it (simulated).'); RC.go('#/today'); };

  /* Files Rolecall cannot read are never guessed at, and never hidden. */
  RC.views.unreadable = () => {
    const l = RC.state.unread;
    return { title: 'Can’t be read', html: '<div class="single"><a class="back" href="#/apps/all" data-focus="back">' + icon('back') + 'All applications</a>' + UI.viewHead(l.length ? RC.count(l.length, 'record') + ' can’t be read' : 'Every record can be read', l.length ? 'Nothing was changed or deleted. Fix each file, then read them again.' : '') +
      (l.length ? '<ul class="boards unread-list">' + l.map((x, i) => '<li><div class="board-main"><h2><code>' + esc(x.file) + '</code></h2><p>Line ' + x.line + '. ' + esc(x.why) + '</p></div><div class="board-side">' + UI.btn('Open in your editor', 'open-editor', {}, { kind: 'small', focus: 'ur-' + i, label: 'Open ' + x.file + ' in your editor' }) + '</div></li>').join('') + '</ul><p class="row">' + UI.btn('Read them again', 'unread-reload', {}, { kind: 'primary', icon: 'refresh', focus: 'ur-all' }) + '</p>' : '<p><a class="btn" href="#/apps/all">All applications</a></p>') + '</div>' };
  };
  RC.actions['unread-reload'] = () => { RC.state.unread = []; RC.render(); UI.toast('Read them again. Every record is back (simulated).'); };

  /* Said once after an update, then kept in Settings. */
  const ONCE = {
    backup: ['Before this version first opened your Workspace, it saved a full backup.', 'Where it is'],
    privacy: ['Your Workspace is now private to your account on this computer. Other accounts could read some of it before.', 'What changed']
  };
  UI.notices = () => (RC.state.notices || []).slice(0, 1).map((k) => '<div class="band" role="status">' + icon(k === 'privacy' ? 'lock' : 'info') + '<p>' + ONCE[k][0] + ' <a href="#/settings/backup">' + ONCE[k][1] + '</a></p>' + UI.btn('Got it', 'got-it', { k }, { kind: 'small', focus: 'got-it' }) + '</div>').join('');
  RC.actions['got-it'] = (d) => { RC.state.notices = RC.state.notices.filter((k) => k !== d.k); RC.render(); };

  RC.views.state = (r) => {
    const kind = r.parts[1];
    if (kind === 'loading') return { title: 'Opening', html: '<div class="boot" role="status"><h1 class="loading-title">Opening your Workspace</h1><div class="ledger blank" aria-hidden="true">' + '<div class="led"><span class="when"></span><span class="what"></span></div>'.repeat(5) + '</div></div>' };
    return RC.views.missing();
  };

  RC.views.missing = () => ({ title: 'Not found', html: UI.empty('There is no screen here', 'The address is not one Rolecall knows.', '<a class="btn primary" href="#/today">Go to Today</a>') });
  RC.views.broke = (e) => ({ title: 'Problem', html: '<div class="notice warn" role="alert">' + icon('warn') + '<div><p><strong>This screen could not be drawn.</strong> Your records are not affected.</p><p><code>' + esc(e && e.message) + '</code></p><p><a class="btn" href="#/today">Go to Today</a></p></div></div>' });
})(window.RC);
