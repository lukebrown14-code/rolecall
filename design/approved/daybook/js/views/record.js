/* One Application, read at once, and the briefing for an interview. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;

  const BACK = { leads: ['Leads', '#/leads'], preparing: ['Preparing', '#/apps/preparing'], waiting: ['Waiting to hear', '#/apps/waiting'], talking: ['Interviews & offers', '#/apps/talking'], closed: ['Closed', '#/apps/closed'], dismissed: ['Dismissed', '#/leads/dismissed'], filtered: ['Filtered', '#/leads/filtered'] };

  const missing = (slug) => ({ title: 'Not found', html: UI.empty('That application is not here', 'The address points to “' + esc(slug || '') + '”, which this Workspace does not have.', '<a class="btn primary" href="#/apps/all">All applications</a>') });

  /* The timeline. Space between points follows the days between them, so a long wait looks long. */
  function run(a) {
    const t = RC.state.today;
    const past = RC.log(a).map((l) => ({ label: l.status, day: RC.localDay(l.at), cls: UI.stageClass(l.status), approx: l.approx }));
    a.history.forEach((h) => { if (/^Followed up/.test(h.text)) past.push({ label: 'Followed up', day: h.day, cls: 'note' }); });
    if (a.followed_up && !a.history.some((h) => h.day === a.followed_up && /^Followed up/.test(h.text))) past.push({ label: 'Followed up', day: a.followed_up, cls: 'note' });
    a.events.filter((e) => e.at && !(e.kind !== 'assessment' && RC.log(a).some((l) => l.status === 'Interviewing' && RC.localDay(l.at) === e.at.slice(0, 10))) && (e.outcome || RC.passed({ kind: e.kind, day: e.at.slice(0, 10), time: e.at.slice(11, 16) }))).forEach((e) => past.push({ label: e.kind === 'assessment' ? 'Assessment' : e.kind === 'other' ? e.title : 'Interview', day: e.at.slice(0, 10), cls: 'talk', title: e.title }));
    past.sort((x, y) => String(x.day).localeCompare(String(y.day)));
    const ended = ['Rejected', 'Withdrawn', 'Dismissed'].includes(a.status);
    const future = ended ? [] : RC.dated(a).filter((x) => !RC.passed(x)).map((x) => ({ label: UI.kind[x.kind].word === 'Next step' ? x.title : UI.kind[x.kind].word, day: x.day, time: x.time, future: true }));
    const f = RC.followUp(a);
    if (f && !f.isDue) future.push({ label: 'Follow up', day: f.due, future: true });
    future.sort((x, y) => (x.day + (x.time || '')).localeCompare(y.day + (y.time || '')));
    const all = past.concat(ended ? [] : [{ label: 'Today', day: t, now: true }], future);
    const cells = all.map((s, i) => {
      const next = all[i + 1], gap = next ? Math.max(0, D.diff(next.day, s.day)) : 0;
      const grow = next ? Math.min(40, Math.max(1, gap)) : 0;
      return '<li class="' + (s.now ? 'now' : s.future ? 'future' : 'past ' + s.cls) + (next && (next.future) ? ' to-future' : '') + (!next ? ' last' : '') + '" style="--g:' + grow + '"' + (s.title ? ' title="' + esc(s.title) + '"' : '') + '><span class="node" aria-hidden="true"></span>' + (gap >= 7 ? '<span class="gap">' + gap + ' days</span>' : '') + '<strong>' + esc(s.label) + '</strong><span class="on">' + (s.approx ? 'about ' : '') + D.short(s.day) + (s.time ? ', ' + s.time : '') + '</span></li>';
    }).join('');
    return '<ol class="run' + (ended ? ' ended' : '') + '" aria-label="What happened, and what is booked">' + cells + '</ol>';
  }

  /* The one date that matters on this record, for the left of the double line. A day or a time on top, what it is below. */
  function moment(a) {
    const t = RC.state.today, f = RC.followUp(a), n = RC.nextDated(a), s = RC.statusDay(a);
    const on = (day, word, o) => Object.assign({ top: day === t ? 'Today' : D.short(day).replace(/ \d{4}$/, ''), sub: word + (day === t ? '' : ', ' + D.relative(day).replace(/ /g, '\u00a0') + (Math.abs(D.diff(day, t)) > 300 ? ' (' + day.slice(0, 4) + ')' : '')), stroke: day >= t && D.diff(day, t) < 2 }, o);
    /* What has happened is dated, even when it was today: the date and the words under it read as one phrase. */
    const did = (day, word, o) => on(day, word, Object.assign({ top: D.short(day).replace(/ \d{4}$/, ''), stroke: false }, o)), was = (word, o) => did(s, word, o);
    if (RC.isFiltered(a)) return was('set aside');
    if (a.status === 'Dismissed') return was('you dismissed it');
    if (a.status === 'Rejected') return was(a.saidNo || (a.close_reason && a.close_reason !== 'no-response') ? 'they said no' : 'closed', { ended: true });
    if (a.status === 'Withdrawn') return was('you withdrew', { ended: true });
    if (a.status === 'Accepted') return was('you accepted');
    if (RC.UNSENT.includes(a.status)) return a.closes ? on(a.closes, a.closes < t ? 'ad closed' : 'ad closes', { late: a.closes < t }) : { top: 'No date', sub: a.closes_unclear ? 'the ad is unclear' : 'none in the ad', none: true };
    if (a.status === 'Offer') return a.next_step ? on(a.next_step.at.slice(0, 10), 'reply due', { late: a.next_step.at.slice(0, 10) < t }) : { top: 'Offer', sub: 'no reply date', none: true };
    const passed = RC.dated(a).find((x) => RC.passed(x) && x.kind !== 'closes');
    const word = (x) => ({ interview: 'interview', assessment: 'assessment due', send: 'to send', reply: 'reply due' }[x.kind] || 'next step');
    if (passed) return passed.day === t ? { top: passed.time || 'Today', sub: word(passed) + ', earlier today' } : on(passed.day, word(passed), { late: passed.kind !== 'interview' });
    if (n && n.day === t && n.time) return { top: n.time, sub: word(n) + ', ' + UI.until(n), stroke: true };
    if (n) return on(n.day, word(n) + (n.time ? ' at ' + n.time : ''));
    if (f) { const d = D.diff(t, RC.lastContact(a)); if (d) return { top: RC.plural(d, 'day'), sub: 'silent' }; if (a.status === 'Applied' && s === t) return { top: D.short(f.due), sub: 'follow up from' }; return did(t, a.followed_up === t ? 'you followed up' : a.events.some((e) => e.outcome && e.at.slice(0, 10) === t) ? 'you interviewed' : s !== t ? 'you sent it' : 'they replied'); }
    return was(a.status === 'Interviewing' ? 'interviewing' : 'last change');
  }

  RC.moment = moment;
  /* What this record wants, in one sentence. It replaces every coloured banner. The date itself is in the margin. */
  const KNOWN = { 'no-response': 'with no response', 'after-screen': 'after the first screen', 'after-interview': 'after an interview', 'role-closed': 'when the role closed', salary: 'over salary', 'took-offer': 'after taking another offer' };
  function line(a) {
    const t = RC.state.today, f = RC.followUp(a), n = RC.nextDated(a), closed = RC.UNSENT.includes(a.status) && a.closes && a.closes < t;
    const passed = RC.dated(a).find((x) => RC.passed(x) && x.kind !== 'closes');
    if (RC.isFiltered(a)) return 'A search rule set this aside. ' + (RC.filterWhy(a) || (RC.FILTER_REASONS[a.filter] || a.filter) + '.') + ' Restore it, and no rule will set it aside again.';
    if (a.status === 'Dismissed') return 'Restore it if you change your mind.';
    if (a.status === 'Rejected' || a.status === 'Withdrawn') {
      const s = RC.sentDay(a), e = RC.statusDay(a);
      return (a.status !== 'Rejected' ? 'You withdrew' : a.saidNo || (a.close_reason && !['no-response', 'role-closed'].includes(a.close_reason)) ? 'They said no' : 'Ended') + (KNOWN[a.close_reason] ? ' ' + KNOWN[a.close_reason] : '') + (s && D.diff(e, s) > 0 ? ', ' + RC.plural(D.diff(e, s), 'day') + ' after you applied' : '') + '.' + (a.close_reason && !KNOWN[a.close_reason] && a.close_reason !== 'other' ? ' Your reason: ' + (RC.CLOSE_REASONS[a.close_reason] || a.close_reason).replace(/\.\s*$/, '') + '.' : '') + (a.status === 'Rejected' && !a.close_reason ? ' No reason recorded.' : '');
    }
    if (a.status === 'Accepted') { const n = RC.stillOpen(a).length; return 'You accepted this.' + (n ? ' ' + RC.count(n, 'other application is', 'other applications are') + ' still open.' : ' Nothing else is open.'); }
    if (closed) return 'You had not applied. Change the date if it was extended.';
    if (a.status === 'Offer') {
      const others = RC.state.apps.filter((x) => x !== a && x.status === 'Interviewing').length;
      return 'They offered you the job on ' + D.withDay(RC.statusDay(a)) + (a.offer_pay ? ', at $' + a.offer_pay.toLocaleString('en-AU') + ' a year' : '') + '.' + (a.next_step ? '' : ' Add the date they want your reply by.') + (others ? ' ' + RC.count(others, 'other is', 'others are') + ' still talking to you.' : '');
    }
    if (RC.UNSENT.includes(a.status)) {
      return a.status === 'Lead' ? (a.fit ? a.fit + ' fit' + (a.gaps.length ? ', with ' + RC.count(a.gaps.length, 'gap').toLowerCase() : '') + '. ' : 'Nobody has judged your fit yet. ') + (RC.isReady(a) ? 'The files are ready.' : a.documents.resume || a.attached.resume ? 'The resume is started.' : 'Nothing is written for it.') : RC.isReady(a) ? (RC.needsLetter(a) ? 'Both files are ready to send.' : 'The resume is ready to send.') : 'Still needs ' + UI.missingFiles(a) + '.';
    }
    if (passed) return passed.kind === 'interview' ? 'The interview has passed. How did it go?' : passed.title + '. Not recorded as done.';
    if (n && RC.underway(n)) return n.title + '. It has started, and your briefing is still here.';
    if (n && n.kind === 'interview') {
      const met = a.events.filter((e) => e.outcome).length, p = a.preparation, set = p ? p.practice.length : 0;
      return n.title + '. ' + (met ? 'You have talked ' + RC.times(met) + ' before' : 'This is the first time you talk') + (set ? ', and the briefing has ' + RC.count(set, 'question').toLowerCase() + ' to rehearse.' : ', and nothing is written to rehearse.');
    }
    if (n) return n.title + '.';
    if (f && a.status === 'Interviewing' && !f.isDue) return 'Nothing is booked. Follow up from ' + D.withDay(f.due) + ' if you hear nothing.';
    if (f) return f.isDue ? 'A follow-up has been due since ' + D.withDay(f.due) + '.' : 'Follow up from ' + D.withDay(f.due) + ' if you hear nothing.';
    return 'Nothing is booked.';
  }

  function headActions(a) {
    const g = RC.group(a);
    const b = (l, act, extra, o) => UI.btn(l, act, Object.assign({ key: a.key }, extra || {}), o);
    const passed = RC.dated(a).find((x) => x.kind === 'interview' && x.event && RC.passed(x));
    const owed = RC.dated(a).find((x) => RC.passed(x) && (x.kind === 'send' || x.kind === 'assessment'));
    let out = '', menu = [];
    /* Followed up today is said, not offered again. */
    const today = RC.followedToday(a), chased = today && '<span class="did">' + icon('check') + 'Followed up today' + (today.id ? ' <button type="button" class="text-btn" data-action="undo" data-id="' + today.id + '" data-focus="h-1">Undo</button>' : '') + '</span>', now = RC.nextDated(a);
    if (a.status === 'Lead') out += b('Shortlist', 'shortlist', null, { kind: 'primary', focus: 'h-1' }) + b('Dismiss', 'dismiss', null, { focus: 'h-2' });
    else if (a.status === 'Shortlisted' || a.status === 'Draft') {
      if (a.closes && a.closes < RC.state.today) out += b('Dismiss', 'dismiss', null, { kind: 'primary', focus: 'h-1' }) + b('Change date', 'edit', null, { focus: 'h-2' });
      else if (RC.isReady(a)) out += b('Record as applied', 'applied', null, { kind: 'primary', focus: 'h-1' }) + UI.sendTools(a);
      else { out += b('Record as applied', 'applied', null, { focus: 'h-1' }) + (a.url ? b('Open ad', 'open-ad', null, { focus: 'h-ad' }) : ''); menu.push(['Dismiss', 'dismiss', { key: a.key }]); }
      if (RC.isReady(a)) menu.push(['Dismiss', 'dismiss', { key: a.key }]);
    } else if (a.status === 'Applied') { out += chased || b('Followed up', 'followup', null, { kind: (RC.followUp(a) || {}).isDue ? 'primary' : '', focus: 'h-1', label: 'Followed up with ' + a.company }); out += b('They want to talk', 'move', { to: 'Interviewing' }, { focus: 'h-2' }); menu.push(['Remind me later…', 'later', { key: a.key }], ['No reply. Close it', 'noreply', { key: a.key }]); }
    else if (a.status === 'Interviewing') out += passed ? b('Record how it went', 'outcome', { event: passed.event.id }, { kind: 'primary', focus: 'h-1' }) : owed ? b('Mark as sent', 'sendwork', null, { kind: 'primary', focus: 'h-1' }) : RC.nextDated(a) ? UI.link('Briefing', UI.url(a, 'brief'), { kind: 'primary', focus: 'h-1' }) + (RC.underway(now) && now.event ? b('Record how it went', 'outcome', { event: now.event.id }, { kind: 'quiet', focus: 'h-2' }) : '') : b('Add a date', 'event', null, { kind: 'primary', focus: chased ? 'h-3' : 'h-1' }) + (chased || ((RC.followUp(a) || {}).isDue ? b('Followed up', 'followup', null, { focus: 'h-2' }) : ''));
    else if (a.status === 'Offer') { const soon = UI.replyNow(a); if (!a.next_step) out += b('Add reply date', 'replydate', null, { kind: 'primary', focus: 'h-0' }); out += b('Record your reply', 'move', { reply: 1 }, { kind: soon ? 'primary' : '', focus: 'h-1' }) + UI.link('Compare', '#/compare', { kind: soon || !a.next_step ? '' : 'primary', focus: 'h-2' }); if (a.next_step) menu.push(['Change the reply date…', 'replydate', { key: a.key }]); }
    else if (a.status === 'Accepted' && (RC.stillOpen(a).length || RC.unsentLeft(a).length)) out += b('Close the search', 'close-search', null, { kind: 'primary', focus: 'h-1' });
    else if (g === 'dismissed' || g === 'filtered') out += b('Restore to Leads', 'restore', null, { kind: 'primary', focus: 'h-1' });
    if (['Applied', 'Interviewing', 'Offer'].includes(a.status)) menu.push(['They said no…', 'move', { key: a.key, to: 'Rejected' }]);
    menu.push(['Change Status…', 'move', { key: a.key }]);
    if (a.url && a.status !== 'Shortlisted' && a.status !== 'Draft') menu.push(['Open ad', 'open-ad', { key: a.key }]);
    if (a.url) menu.push(['Copy the ad’s link', 'copy', { text: a.url, what: 'the ad’s link' }]);
    return out + b('Edit', 'edit', null, { kind: 'quiet', focus: 'h-edit' }) + UI.menu('More for ' + a.company, menu, 'h-more', { text: 'More', kind: '' });
  }

  /* Previous and next, in the order of the list you came from. */
  function pager(a) {
    const tr = RC.trail;
    if (!tr || !tr.keys || tr.keys.length < 2) return '';
    const i = tr.keys.indexOf(a.key);
    if (i < 0) return '';
    const go = (k, l, n) => { const x = k && RC.app(k); return x ? '<a class="btn quiet small" href="' + UI.url(x) + '" data-focus="pg-' + n + '" aria-label="' + l + ': ' + esc(x.company) + '" title="' + esc(x.company) + '">' + (n === 'p' ? icon('back') : '') + '<span>' + l + '</span>' + (n === 'n' ? icon('arrow') : '') + '</a>' : '<span class="btn quiet small" aria-hidden="true" data-off>' + (n === 'p' ? icon('back') : '') + '<span>' + l + '</span>' + (n === 'n' ? icon('arrow') : '') + '</span>'; };
    return '<nav class="pager" aria-label="Read in order"><span class="muted">' + (i + 1) + ' of ' + tr.keys.length + '</span>' + go(tr.keys[i - 1], 'Previous', 'p') + go(tr.keys[i + 1], 'Next', 'n') + '</nav>';
  }
  const backTo = (a) => RC.trail ? [RC.trail.label, RC.trail.href] : BACK[RC.group(a)];

  function files(a) {
    const sent = RC.wasSent(a);
    let out = '';
    if (sent) {
      const c = a.sentCopy;
      const list = c ? c.files.map((name) => ({ name, slot: /Cover Letter/i.test(name) ? 'cover' : 'resume' })) :
        ['resume', 'cover'].filter((s) => ['built', 'attached'].includes(RC.docState(a, s))).map((s) => ({ name: RC.fileName(a, s), slot: s }));
      out += '<section class="side-block" id="files"><h2>What you sent</h2>' +
        (list.length ? '<ul class="files">' + list.map((f) => '<li>' + icon('file') + '<button type="button" class="filename" data-action="view-doc" data-key="' + a.key + '" data-slot="' + f.slot + '" data-sent="1" data-focus="sent-' + f.slot + '">' + (f.slot === 'cover' ? 'Cover letter' : 'Resume') + '<span>' + esc(f.name) + '</span></button></li>').join('') + '</ul><p class="hint">Kept as sent, read-only since ' + D.short((c && c.day) || RC.sentDay(a)) + (a.employer_id ? '. Their ID: ' + esc(a.employer_id) : '') + '.</p>' : '<p class="muted">No files were recorded for this one.</p>') + '</section>';
    }
    if (!sent) {
      const slot = (s) => {
        const state = RC.docState(a, s), label = s === 'resume' ? 'Resume' : 'Cover letter', data = { key: a.key, slot: s };
        const old = a.versions.filter((v) => v.slot === s).length, none = s === 'cover' && !RC.needsLetter(a) && state === 'missing';
        const words = none ? '<span class="muted">Not needed for this one</span>' : { built: '<span class="tag ok">' + icon('check') + 'PDF ready</span>', attached: '<span class="tag ok">' + icon('check') + 'Your file</span>', written: '<span class="tag part">Written, no PDF</span>', missing: '<span class="tag none">Not written</span>' }[state];
        const can = state === 'built' || state === 'written';
        return '<li class="slot" data-drop="' + s + '" data-key="' + a.key + '"><div><strong>' + label + '</strong>' + words + (state === 'attached' ? '<span class="filename-line">' + esc(a.attached[s]) + '</span>' : '') + '</div><div class="row">' +
          (can ? UI.btn('Read', 'view-doc', data, { kind: 'small', focus: 'rd-' + s, label: 'Read the ' + label.toLowerCase() }) : UI.btn(state === 'attached' ? 'Replace' : 'Attach', 'attach', data, { kind: 'small', focus: 'at-' + s, label: (state === 'attached' ? 'Replace the ' : 'Attach a ') + label.toLowerCase() + ' file' })) +
          UI.menu('More for the ' + label.toLowerCase(), [can ? ['Attach your own instead', 'attach', data] : null, can ? ['Download as Word', 'download-word', data] : null, can ? ['Open in your editor', 'open-editor', { key: a.key, slot: s }] : null, state === 'attached' ? ['Remove the file', 'detach', data] : null, old ? ['Earlier versions (' + old + ')', 'versions', data] : null], 'sm-' + s) + '</div></li>';
      };
      const req = { required: 'The ad requires a cover letter.', requested: 'The ad asks for a cover letter.', omitted: 'Resume only.' }[a.cover_letter_requirement] || 'The ad does not say if it wants a cover letter.';
      out += '<section class="side-block" id="files"><h2>Documents</h2><ul class="slots">' + slot('resume') + slot('cover') + '</ul><p class="hint">' + req + (RC.isReady(a) ? '' : RC.state.client ? ' Your AI client writes these, or attach your own.' : ' Attach a file, or drop one here.') + '</p></section>';
    }
    return out + allFiles(a, sent);
  }

  /* Every file kept for this job. Once it is sent, this is the way back to the working copies. */
  const FILES = [['jd', 'The ad'], ['fit', 'How you fit'], ['gaps', 'Gaps'], ['notes', 'Your notes'], ['resume', 'Resume, working copy'], ['cover_letter', 'Cover letter, working copy'], ['follow_up', 'Follow-up, draft']];
  function allFiles(a, sent) {
    const list = FILES.filter((f) => a.documents[f[0]]);
    if (!list.length) return '';
    return '<section class="side-block"><details class="fold" data-fold="files"><summary data-focus="all-files"><h2>All files</h2> <span class="count">' + list.length + '</span></summary><ul class="files">' + list.map((f) => '<li>' + icon('file') + '<button type="button" class="filename" data-action="view-file" data-key="' + a.key + '" data-file="' + f[0] + '" data-focus="vf-' + f[0] + '">' + f[1] + '</button></li>').join('') + '</ul><p class="hint">' + (sent ? 'These can still change. The copy you sent cannot.' : 'Kept as Markdown in your Workspace.') + '</p></details></section>';
  }
  RC.actions['view-file'] = (d) => {
    const a = RC.app(d.key), f = FILES.find((x) => x[0] === d.file);
    UI.dialog({
      title: f[1] + ': ' + a.company, wide: true, kind: 'reader',
      body: '<article class="doc-page prose">' + RC.md(a.documents[d.file], { headingBase: 3 }) + '</article>',
      actions: '<button type="button" class="btn" id="vf-ed">Open in your editor</button><button type="button" class="btn" data-close autofocus>Done</button>',
      onOpen: (form) => form.querySelector('#vf-ed').addEventListener('click', () => { UI.closeDialog(); RC.actions['open-editor'](d); })
    });
  };
  RC.actions['open-editor'] = (d) => {
    const ed = RC.state.machine.editor;
    if (!ed || /^(vi|vim|nvim|nano|emacs -nw)$/.test(ed)) UI.toast(ed ? ed + ' runs in a terminal, so Rolecall cannot open files with it.' : 'Choose an editor first.', null, { error: true, link: ['Choose an editor', '#/settings/folders'] });
    else UI.toast('Opened in ' + ed.split(' ')[0] + ' (simulated).');
  };
  RC.actions['use-interest'] = (d) => { const a = RC.app(d.key); UI.done(RC.setField(a, 'interest', a.predicted.interest, 'Set Interest in ' + a.company + ' to ' + a.predicted.interest)); const s = document.getElementById('rec-int'); if (s) s.focus({ preventScroll: true }); };

  function people(a) {
    return '<section class="side-block"><h2>People</h2>' + (a.contacts.length ? '<ul class="people">' + a.contacts.map((c, i) =>
      '<li><strong>' + esc(c.name) + '</strong><span>' + esc(c.role || '') + '</span>' +
      (c.email ? '<span class="mail"><a href="mailto:' + esc(c.email) + '" data-action="copy" data-text="' + esc(c.email) + '" data-what="the email address">' + esc(c.email) + '</a></span>' : '') +
      (c.url ? '<span class="mail muted">' + esc(c.url.replace(/^https?:\/\//, '')) + '</span>' : '') +
      '<button type="button" class="btn quiet icon small" data-action="person" data-key="' + a.key + '" data-i="' + i + '" data-focus="person-' + i + '" aria-label="Edit ' + esc(c.name) + '">' + icon('edit') + '</button></li>').join('') + '</ul>' : '') +
      UI.btn('Add a person', 'person', { key: a.key }, { kind: 'small quiet', icon: 'plus', focus: 'person-add' }) + '</section>';
  }

  RC.actions.person = (d) => {
    const a = RC.app(d.key); const c = d.i != null ? a.contacts[Number(d.i)] : null;
    const input = (id, v, ph) => '<input class="input" id="' + id + '" value="' + esc(v || '') + '" placeholder="' + ph + '" autocomplete="off">';
    UI.dialog({
      title: c ? 'Edit ' + c.name : 'Add a person at ' + a.company,
      body: '<div class="grid2">' + UI.field('Name', input('p-name', c && c.name, 'Their name'), { id: 'p-name', span: true }) + UI.field('Role', input('p-role', c && c.role, 'Hiring manager'), { id: 'p-role', span: true, optional: true }) + UI.field('Email', input('p-email', c && c.email, 'name@example.com'), { id: 'p-email', optional: true }) + UI.field('Link', input('p-url', c && c.url, 'https://…'), { id: 'p-url', optional: true }) + '</div>' + (c && Number(d.i) > 0 ? '<label class="check"><input type="checkbox" id="p-first"> Make them the main contact</label>' : ''),
      actions: (c ? '<button type="button" class="btn danger quiet push" id="p-remove">Remove</button>' : '') + '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save</button>',
      onOpen: (form) => {
        const rm = form.querySelector('#p-remove');
        if (rm) rm.addEventListener('click', () => { const e = RC.change('Removed ' + c.name + ' from ' + a.company, () => { const before = a.contacts; a.contacts = before.filter((x) => x !== c); return () => { a.contacts = before; }; }); UI.closeDialog(); UI.done(e); });
      },
      onSubmit: (form) => {
        const v = (id) => form.querySelector('#' + id).value.trim();
        if (!v('p-name')) return UI.fieldError(form, 'p-name', 'Add their name.');
        if (v('p-email') && !/^\S+@\S+\.\S+$/.test(v('p-email'))) return UI.fieldError(form, 'p-email', 'That does not look like an email address.');
        const data = { name: v('p-name'), role: v('p-role'), email: v('p-email'), url: v('p-url') };
        const e = RC.change((c ? 'Edited ' : 'Added ') + data.name + ' at ' + a.company, () => { const before = JSON.stringify(a.contacts); if (c) Object.assign(c, data); else a.contacts = a.contacts.concat(data); const top = form.querySelector('#p-first'); if (top && top.checked) a.contacts = [c].concat(a.contacts.filter((x) => x !== c)); return () => { a.contacts = JSON.parse(before); }; });
        UI.closeDialog(); UI.done(e);
        return null;
      }
    });
  };

  function prompts(a) {
    if (!RC.state.client) return '';
    const list = RC.prompts(a);
    return '<section class="side-block"><h2>Ask your AI client</h2><p class="hint">It works outside Rolecall. Copy a prompt into it.</p><ul class="prompts">' + list.map(([id, label]) =>
      '<li>' + UI.btn(label, 'prompt', { key: a.key, which: id }, { kind: 'small quiet', icon: 'copy', focus: 'pr-' + id, label: 'Copy the prompt: ' + label }) + '</li>').join('') +
      '<li>' + UI.btn('Send a task to your AI client…', 'handoff', { key: a.key }, { kind: 'small quiet', icon: 'arrow', focus: 'handoff' }) + '</li></ul></section>';
  }

  function history(a) {
    const rows = a.status_log.map((l) => ({ day: RC.localDay(l.at), text: (l.approx ? 'About then: ' : '') + (l.corrects ? 'Put back to ' + l.status + '. ' + l.corrects + ' was recorded by mistake' : l.status === 'Lead' ? 'Saved as a Lead' : l.status) }))
      .concat(a.history);
    if (a.followed_up && !a.history.some((h) => /^Followed up/.test(h.text))) rows.push({ day: a.followed_up, text: 'Followed up' });
    rows.sort((x, y) => String(y.day).localeCompare(String(x.day)));
    return '<section class="side-block"><details class="fold"><summary><h2>Full history</h2> <span class="count">' + rows.length + '</span></summary><ol class="log">' + rows.map((r) => '<li><time datetime="' + r.day + '">' + D.short(r.day) + '</time><span>' + esc(r.text) + '</span></li>').join('') + '</ol><p class="hint">Rolecall only ever adds to this.</p></details></section>';
  }

  function dates(a) {
    if (!a.events.length && a.status !== 'Interviewing') return '';
    const ended = RC.calledOff(a) || a.status === 'Accepted';
    const list = a.events.slice().sort((x, y) => (y.at || '').localeCompare(x.at || ''));
    return '<section class="block" id="dates"><div class="block-head"><h2>Interviews and dates</h2>' + (ended ? '' : UI.btn('Add a date', 'event', { key: a.key }, { kind: 'small quiet', icon: 'plus', focus: 'ev-add' })) + '</div>' +
      (list.length ? '<ol class="events">' + list.map((e) => {
        const day = e.at.slice(0, 10), gone = RC.passed({ kind: e.kind, day, time: e.at.slice(11, 16) }), up = !e.outcome && !gone, late = !e.outcome && gone;
        /* The job has ended, so a date still ahead will not happen. It stays on the page, in grey, and says why. */
        if (up && (RC.calledOff(a) || a.status === 'Accepted')) return '<li class="off-ev"><div class="ev-when"><strong>' + D.short(day) + '</strong><span>' + (e.at.length > 10 ? e.at.slice(11, 16) : '') + '</span></div><div class="ev-what"><h3>' + esc(e.title) + '</h3><p class="meta">Not happening. ' + (a.status === 'Accepted' ? 'Accepted ' : 'Closed ') + D.short(RC.statusDay(a)) + '.</p></div></li>';
        return '<li class="' + (up ? 'upcoming' : late ? 'late-ev' : '') + '"><div class="ev-when"><strong>' + D.short(day) + '</strong><span>' + (e.at.length > 10 ? e.at.slice(11, 16) : '') + '</span></div><div class="ev-what"><h3>' + esc(e.title) + '</h3><p class="meta">' + esc([{ assessment: 'Assessment', other: 'Other date' }[e.kind] || 'Interview', e.place, e.deadline ? 'work due ' + D.withDay(e.deadline) : ''].filter(Boolean).join(' · ')) + '</p>' + (e.notes ? '<p class="meta">' + esc(e.notes) + '</p>' : '') +
          (e.outcome ? '<p class="serif outcome">' + esc(e.outcome) + '</p>' : late ? '<p class="meta">Nothing recorded yet.</p>' : '') + '</div><div class="row">' +
          (up ? UI.btn('Reschedule', 'reschedule', { key: a.key, event: e.id }, { kind: 'small', focus: 'mv-' + e.id, label: 'Reschedule ' + e.title }) : '') +
          UI.btn(late ? 'Record how it went' : 'Edit', late ? 'outcome' : 'event', { key: a.key, event: e.id }, { kind: late ? 'small' : 'small quiet', focus: 'ed-' + e.id, label: (late ? 'Record how it went: ' : 'Edit ') + e.title }) + '</div></li>';
      }).join('') + '</ol>' : '<p class="muted">No dates yet. Add the first one so it shows on Today.</p>') + '</section>';
  }

  function notes(a) {
    const has = a.documents.notes;
    return '<section class="block" id="notes"><div class="block-head"><h2>Your notes</h2>' + (has ? UI.btn('Edit all', 'edit-notes', { key: a.key }, { kind: 'small quiet', icon: 'edit', focus: 'notes-edit' }) : '') + '</div>' +
      (has ? '<div class="prose notes">' + RC.md(has, { skipTitle: true, headingBase: 3 }) + '</div>' : '') + RC.ui.noteForm(a) + '</section>';
  }
  RC.actions['edit-notes'] = (d) => {
    const a = RC.app(d.key);
    UI.dialog({
      title: 'Notes on ' + a.company, wide: true,
      body: '<label class="sr" for="n-all">Notes</label><textarea class="input prose-input" id="n-all" rows="14">' + esc(a.documents.notes || '') + '</textarea><p class="hint">Markdown. Kept as a file in your Workspace.</p>',
      actions: '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save notes</button>',
      onSubmit: (form) => { const v = form.querySelector('#n-all').value; const e = RC.setField(a.documents, 'notes', v, 'Edited the notes on ' + a.company); UI.closeDialog(); UI.done(e, 'Notes saved.'); }
    });
  };

  function fit(a) {
    return '<section class="block" id="fit"><div class="block-head"><h2>' + (a.fit ? 'Fit: ' + a.fit : 'Fit') + '</h2></div>' +
      (a.fit_evidence ? '<p class="serif">' + esc(a.fit_evidence) + '</p>' : '<p class="muted">Not assessed yet.</p>') +
      '<h3 class="minor">Gaps your Profile does not cover</h3>' + RC.ui.gapList(a) +
      (a.gaps && a.gaps.length ? '<p class="hint">Documents never claim these.</p>' : '') +
      (a.transferable && a.transferable.length ? '<h3 class="minor">What carries over</h3><ul class="plain-list">' + a.transferable.map((x) => '<li>' + esc(x) + '</li>').join('') + '</ul>' : '') +
      (a.uncertainty ? '<h3 class="minor">Not clear from the ad</h3><p class="serif">' + esc(a.uncertainty) + '</p>' : '') +
      (a.predicted && !a.interest ? '<h3 class="minor">Your Interest is not set</h3><p>Your AI client suggests <strong>' + esc(a.predicted.interest) + '</strong>. ' + esc(a.predicted.reason) + '</p><p class="row">' + UI.btn('Use ' + a.predicted.interest, 'use-interest', { key: a.key }, { kind: 'small', focus: 'use-int' }) + '</p>' : '') +
      (a.earlier_fit && a.earlier_fit.length ? '<details class="fold small-fold"><summary><h3>Earlier judgement</h3></summary><ol class="log">' + a.earlier_fit.map((x) => '<li><time datetime="' + x.day + '">' + D.short(x.day) + '</time><span>' + esc(x.fit) + '. ' + esc(x.why) + '</span></li>').join('') + '</ol></details>' : '') + '</section>';
  }

  /* What the ad says beside the job itself. Only what was found is listed. */
  const adFacts = (a) => {
    const rows = [['Visa sponsorship', { offered: 'Offered', 'not offered': 'Not offered' }[a.visa]], ['Extension', { yes: 'Yes', no: 'No', possible: 'Possible' }[a.extension]], ['Applicants', a.applicants], ['The ad said', a.posted_label], ['Also listed at', a.found_on && '<button type="button" class="text-btn" data-action="open-ad" data-key="' + a.key + '" data-focus="ad-also">' + esc(a.found_on.replace(/^https?:\/\//, '').split('/')[0]) + '</button>'], ['You asked for', a.asked_pay && esc(a.asked_pay + ({ base: ', base', super: ', including super' }[a.asked_covers] || ''))]].filter((x) => x[1]);
    return rows.length ? '<dl class="facts ad-facts">' + rows.map((x) => '<div><dt>' + x[0] + '</dt><dd>' + (/^</.test(x[1]) || x[0] === 'You asked for' ? x[1] : esc(x[1])) + '</dd></div>').join('') + '</dl>' : '';
  };

  function ad(a, open) {
    const jd = a.documents.jd;
    return '<section class="block" id="ad"><div class="block-head"><h2>The ad</h2>' + (a.url ? UI.btn('Open ad', 'open-ad', { key: a.key }, { kind: 'small quiet', focus: 'ad-open' }) : '') + '</div>' +
      (a.jd_completeness && a.jd_completeness !== 'full' ? '<p class="notice">' + icon('info') + '<span>Only part of this ad was saved.</span></p>' : '') + adFacts(a) +
      (jd ? '<details class="ad"' + (open ? ' open' : '') + '><summary>' + (open ? 'The text as saved' : 'Read the text as saved') + '</summary><div class="prose">' + RC.md(jd, { skipTitle: true, headingBase: 3 }) + '</div></details>' : (a.about ? '<p>' + esc(a.about) + '</p>' : '') + '<form class="paste-ad" data-submit="paste-ad" data-key="' + a.key + '"><label for="ad-text">Ads get taken down. Paste the text here to keep it.</label><textarea class="input" id="ad-text" rows="5" data-focus="ad-text"></textarea><button type="submit" class="btn small">Keep this text</button></form>') + '</section>';
  }

  RC.actions['paste-ad'] = (d, form) => {
    const a = RC.app(d.key), t = form.querySelector('textarea'), v = t.value.trim();
    if (!v) { t.focus(); UI.toast('Paste the ad first.', null, { error: true }); return; }
    UI.done(RC.setField(a.documents, 'jd', v, 'Kept the ad from ' + a.company), 'Kept the text of the ad.');
  };
  RC.actions['set-fit'] = (d, el) => { const a = RC.app(d.key); UI.done(RC.setField(a, 'fit', el.value || null, el.value ? 'Set Fit for ' + a.company + ' to ' + el.value : 'Cleared Fit for ' + a.company)); };

  /* The last page of a search: who is still waiting to hear from you. No praise. */
  const openPage = { page: 1, open: true, visits: 0 };
  UI.pagers.open = () => openPage;
  function stillOpen(a) {
    const list = RC.stillOpen(a); if (!list.length) return '';
    const p = UI.pageOf(openPage, list.length);
    return '<section class="block" id="still-open"><details class="fold" data-keep="open"' + (openPage.open ? ' open' : '') + '><summary data-focus="so-fold"><h2>Still open</h2> <span class="count">' + list.length + '</span></summary>' +
      '<p class="muted">These companies may still be expecting you. Rolecall tells nobody, so write to them yourself.</p><ul class="open-list">' + list.slice(p.from, p.to).map((x) => { const n = RC.nextDated(x), c = x.contacts[0]; return '<li data-row data-key="' + x.key + '"><div><a href="' + UI.url(x) + '" data-rowfocus data-focus="so-' + x.key + '">' + esc(x.company) + '</a><span class="meta">' + esc(x.status) + (n ? '. ' + esc(n.title) + ', ' + D.withDay(n.day) : ', silent for ' + RC.plural(D.diff(RC.state.today, RC.lastContact(x)), 'day')) + '</span></div><div class="row">' + (c && c.email ? UI.btn('Copy email address', 'copy', { text: c.email, what: c.name.split(' ')[0] + '’s email address' }, { kind: 'small quiet', focus: 'ce-' + x.key, label: 'Copy the email address of ' + c.name + ' at ' + x.company }) : '') + UI.btn('Withdraw', 'withdraw', { key: x.key }, { kind: 'small', focus: 'wd-' + x.key, label: 'Withdraw from ' + x.company }) + '</div></li>'; }).join('') + '</ul>' + UI.pages(p, 'open') + '</details></section>';
  }

  RC.views.app = (r) => {
    const a = RC.bySlug(r.parts[1]);
    if (!a) return missing(r.parts[1]);
    if (r.parts[2] === 'brief') return brief(a);
    const g = RC.group(a);
    const back = backTo(a);
    const fact = (label, value) => '<div><dt>' + label + '</dt><dd>' + value + '</dd></div>';
    const facts = [a.location, a.arrangement, a.employment_type, a.term_months ? a.term_months + ' months' : ''].filter(Boolean).map(esc).join(', ');
    const from = [a.recruiter ? 'Through ' + a.recruiter : '', a.source ? (a.source === 'by hand' ? 'Added by hand' : 'Found on ' + RC.sourceName(a.source)) : '', a.posted ? 'posted ' + D.short(a.posted) : ''].filter(Boolean).map(esc).join(', ');
    const dup = RC.duplicateOf(a.company, a.title, a.key), offer = RC.offerInNote(a);
    let extra = '';
    if (dup) extra += '<div class="notice">' + icon('info') + '<p>This may be the same role as <a href="' + UI.url(dup) + '">another ' + esc(dup.company) + ' application</a>, at ' + dup.status + '.</p></div>';

    const m0 = moment(a);
    const early = ['Lead', 'Shortlisted', 'Dismissed'].includes(a.status);
    /* A job typed in by hand starts almost empty. Show what there is, and one place to add the rest. */
    const bare = !a.documents.jd && !a.fit_evidence && !(a.gaps || []).length;
    const main = a.status === 'Accepted' ? stillOpen(a) + dates(a) + notes(a) + fit(a) + ad(a) : bare ? dates(a) + notes(a) + ad(a, true) : (early ? fit(a) + ad(a, true) + notes(a) + dates(a) : dates(a) + notes(a) + fit(a) + ad(a, a.status === 'Draft'));

    return {
      title: a.company,
      keys: RC.trail ? RC.trail.keys : [],
      html: '<article class="record">' +
        '<header class="record-head"><div class="record-nav"><a class="back" href="' + back[1] + '" data-focus="back">' + icon('back') + esc(back[0]) + '</a>' + pager(a) + '</div>' +
        '<div class="moment"><div class="when' + (m0.late ? ' late' : '') + (m0.ended ? ' ended' : '') + (m0.none ? ' none' : '') + '"><strong><span' + (m0.stroke ? ' class="stroke"' : '') + '>' + esc(m0.top) + '</span></strong><span>' + esc(m0.sub) + '</span></div><div class="what"><h1>' + esc(a.company) + '</h1><p class="role">' + esc(a.title) + '</p>' +
        '<p class="state-line' + (m0.late ? ' late' : '') + '">' + esc(line(a)) + '</p>' +
        '<div class="row actions">' + headActions(a) + '</div>' + extra + '</div></div>' +
        '<dl class="facts across">' + fact('Status', '<button type="button" class="status-btn" data-action="move" data-key="' + a.key + '" data-focus="h-status" aria-label="Change Status. Now ' + esc(a.status) + '">' + UI.status(a) + icon('chevron') + '</button>') +
          fact(bare ? '<label for="rec-fit">Fit</label>' : 'Fit', bare ? '<select id="rec-fit" class="interest" data-change="set-fit" data-key="' + a.key + '" data-focus="rec-fit">' + UI.options([['', 'Not set'], 'Strong', 'Good', 'Marginal', 'Poor'], a.fit) + '</select>' : UI.fit(a)) +
          fact('<label for="rec-int">Interest</label>', UI.interestSelect(a).replace('<select ', '<select id="rec-int" ')) +
          (bare && !RC.pay(a) && !a.offer_pay ? '' : fact(a.offer_pay ? 'Offered' : 'Pay', a.offer_pay ? '<strong tabindex="-1" data-focus="paid-' + a.key + '">$' + a.offer_pay.toLocaleString('en-AU') + '</strong>' + (RC.pay(a, true) ? ', advertised ' + esc(RC.pay(a, true)) : '') : (esc(RC.pay(a)) || '<span class="muted">Not stated</span>') + (offer ? '<span class="from-note">$' + offer.pay.toLocaleString('en-AU') + ' in your note. ' + UI.btn('Record $' + offer.pay.toLocaleString('en-AU'), 'use-offer', { key: a.key }, { kind: 'small', focus: 'use-offer' }) + '</span>' : ''))) +
          (bare && !facts ? '' : fact('Where', facts || '<span class="muted">Not recorded</span>')) + fact('Track', esc(a.track)) +
          (bare && (!RC.pay(a) || !facts || !a.closes) ? '<div class="add-facts">' + UI.btn('Add ' + [!RC.pay(a) ? 'pay' : '', !facts ? 'place' : '', !a.closes ? 'closing date' : ''].filter(Boolean).join(', ').replace(/, ([^,]*)$/, ' or $1'), 'edit', { key: a.key }, { kind: 'small quiet', icon: 'plus', focus: 'h-add' }) + '</div>' : '') + '</dl>' + (from ? '<p class="meta">' + from + '.</p>' : '') +
        '</header><div class="run-wrap" data-scroll="run">' + run(a) + '</div><p class="run-start meta">It began ' + D.withDay((RC.log(a)[0] || {}).at ? RC.localDay(RC.log(a)[0].at) : a.added) + ', as a ' + ((RC.log(a)[0] || {}).status || 'Lead') + '. Scroll the timeline back to see it.</p>' +
        '<div class="record-body"><div class="record-main">' + main + '</div><aside class="record-side">' + files(a) + people(a) + prompts(a) + history(a) + '</aside></div></article>',
      after: (m, first) => {
        if (first && a.status === 'Accepted' && ++openPage.visits > 1) openPage.open = false;
        const fold = m.querySelector('#still-open details'); if (fold) { fold.open = openPage.open; fold.addEventListener('toggle', () => { openPage.open = fold.open; }); }
        const wrap = m.querySelector('.run-wrap'), now = m.querySelector('.run .now, .run .last');
        if (first && wrap && now && now.offsetLeft + now.offsetWidth > wrap.clientWidth) wrap.scrollLeft = Math.max(0, now.offsetLeft - wrap.clientWidth / 2);
        UI.sideways(wrap, 'Timeline of ' + a.company);
        m.querySelectorAll('[data-drop]').forEach((el) => {
          el.addEventListener('dragover', (e) => { e.preventDefault(); el.classList.add('over'); });
          el.addEventListener('dragleave', () => el.classList.remove('over'));
          el.addEventListener('drop', (e) => { e.preventDefault(); el.classList.remove('over'); if (e.dataTransfer.files[0]) UI.attachFile(RC.app(el.dataset.key), el.dataset.drop, e.dataTransfer.files[0]); });
        });
      }
    };
  };

  /* ---------- the briefing: one page to read before walking in ---------- */
  const practised = new Set(), shown = new Set();
  let hideAnswers = false;
  function brief(a) {
    const next = RC.dated(a).find((x) => (x.kind === 'interview' || x.kind === 'assessment') && x.day >= RC.state.today);
    const prep = a.preparation;
    const past = a.events.filter((e) => e.outcome);
    const countdown = next && next.day === RC.state.today && next.time ? UI.until(next) : '';
    const from = RC.cameFrom && RC.cameFrom.path !== 'app/' + a.slug + '/brief' ? [RC.cameFrom.label, RC.cameFrom.href] : [a.company, UI.url(a)];
    const who = a.contacts.length ? '<ul class="who">' + a.contacts.map((c) => '<li><strong>' + esc(c.name) + '</strong><span>' + esc(c.role) + '</span>' + (c.email ? '<span class="muted">' + esc(c.email) + '</span>' : '') + '</li>').join('') + '</ul>' : '<p class="muted">No one recorded. ' + UI.btn('Add a person', 'person', { key: a.key }, { kind: 'small', focus: 'b-person' }) + '</p>';

    const practice = prep && prep.practice.length ? '<ol class="practice">' + prep.practice.map((p, i) => {
      const id = a.key + ':' + i;
      const hidden = hideAnswers && !shown.has(id);
      const answer = p.gap ? '<p class="serif">' + esc(p.gap) + '</p><p class="gap-flag"><strong>A gap.</strong> Nothing in your Profile covers this. Say so.</p>' : '<p class="serif">' + esc(p.example || 'No answer written yet.') + '</p>' + (p.evidence ? '<p class="meta">From your ' + esc(p.evidence) + '</p>' : '');
      return '<li class="' + (practised.has(id) ? 'done' : '') + (p.gap ? ' is-gap' : '') + '"><h3>' + esc(p.question) + '</h3>' +
        (hidden ? '<p class="screen">' + UI.btn('Show your answer', 'show-answer', { id }, { kind: 'small', focus: 'sa-' + i }) + '</p><div class="paper">' + answer + '</div>' : answer) +
        '<label class="check"><input type="checkbox" data-change="practised" data-id="' + id + '" data-focus="pr-' + i + '"' + (practised.has(id) ? ' checked' : '') + '> Rehearsed</label>' + UI.btn('Edit', 'prep-edit', { key: a.key, i }, { kind: 'small quiet no-print', focus: 'pe-' + i, label: 'Edit: ' + p.question }) + (p.rationale ? '<p class="meta screen">Private: ' + esc(p.rationale) + '</p>' : '') + '</li>';
    }).join('') + '</ol>' : '<p class="muted">None saved.' + (RC.state.client ? ' Your AI client can write some from the ad and your Profile.</p>' + UI.btn('Copy the prompt', 'prompt', { key: a.key, which: 'prep' }, { kind: 'small', icon: 'copy', focus: 'b-prep' }) : ' Read the ad and your fit before you go in.</p>');

    const asks = (prep && prep.ask) || [];
    const askList = '<ul class="asks">' + asks.map((q) => '<li>' + esc(q) + '</li>').join('') + '</ul>' +
      '<form class="inline-add" data-submit="add-ask" data-key="' + a.key + '"><label class="sr" for="ask-new">A question to ask them</label><input class="input" id="ask-new" placeholder="Add a question to ask them" autocomplete="off" data-focus="ask-new"><button type="submit" class="btn small">Add</button></form>';

    const claims = a.gaps.map((g) => g.name + ': ' + g.detail);

    return {
      title: 'Briefing, ' + a.company,
      html: '<article class="brief">' +
        '<div class="record-nav"><a class="back" href="' + from[1] + '" data-focus="back">' + icon('back') + esc(from[0]) + '</a><span class="row no-print">' + UI.link('Whole record', UI.url(a), { kind: 'quiet small', focus: 'b-rec' }) + (next ? UI.btn('Reschedule', 'reschedule', { key: a.key, event: next.event ? next.event.id : '' }, { kind: 'quiet small', focus: 'b-move' }) : '') + UI.btn('Print', 'print', {}, { kind: 'small', focus: 'b-print' }) + '</span></div>' +
        '<div class="ledger">' +
        '<section class="led first"><div class="when">' + (next ? '<strong class="time"><span class="stroke">' + (next.time || D.short(next.day)) + '</span></strong><span class="screen">' + (next.day === RC.state.today ? 'Today' : D.long(next.day)) + (countdown ? ', ' + countdown : '') + '</span><span class="paper">' + D.long(next.day) + '</span>' : '<strong>No date</strong>') + '</div>' +
        '<div class="what"><h1>' + esc(a.company) + '</h1><p class="role">' + esc(a.title) + '</p><p class="what-line">' + (next ? esc(next.title) : 'Nothing is booked. ' + UI.btn('Add a date', 'event', { key: a.key }, { kind: 'small', focus: 'b-add' })) + '</p></div></section>' +
        '<section class="led"><h2 class="when">Where</h2><div class="what"><p class="big-place">' + esc((next && next.place) || 'Not recorded') + '</p></div></section>' +
        '<section class="led"><h2 class="when">Who</h2><div class="what">' + who + '</div></section>' +
        '<section class="led"><h2 class="when">Your notes</h2><div class="what">' + (a.documents.notes ? '<div class="prose notes">' + RC.md(a.documents.notes, { skipTitle: true }) + '</div>' : '') + RC.ui.noteForm(a) + '</div></section>' +
        (claims.length ? '<section class="led"><h2 class="when">Do not claim</h2><div class="what"><ul class="plain-list">' + claims.map((c) => '<li>' + esc(c) + '</li>').join('') + '</ul></div></section>' : '') +
        '<section class="led"><h2 class="when">They may ask</h2><div class="what">' + (prep && prep.practice.length ? '<label class="switch no-print"><input type="checkbox" role="switch" data-change="hide-answers" data-focus="hide"' + (hideAnswers ? ' checked' : '') + '><span aria-hidden="true"></span><em>Hide the answers while you rehearse</em></label>' : '') + practice + '<p class="screen">' + UI.btn('Add a question to rehearse', 'prep-edit', { key: a.key }, { kind: 'small quiet', icon: 'plus', focus: 'pe-add' }) + '</p>' + earlierPrep(a) + '</div></section>' +
        '<section class="led"><h2 class="when">Ask them</h2><div class="what">' + askList + '</div></section>' +
        (past.length ? '<section class="led"><h2 class="when">Last time</h2><div class="what"><ol class="last-time">' + past.map((e) => '<li><p class="meta">' + D.withDay(e.at.slice(0, 10)) + ', ' + esc(e.title.charAt(0).toLowerCase() + e.title.slice(1)) + '</p><p class="serif">' + esc(e.outcome) + '</p></li>').join('') + '</ol></div></section>' : '') +
        '<section class="led"><h2 class="when">What they have</h2><div class="what"><ul class="files">' + ['resume', 'cover'].filter((s) => ['built', 'attached'].includes(RC.docState(a, s))).map((s) => '<li>' + icon('file') + '<button type="button" class="filename" data-action="view-doc" data-key="' + a.key + '" data-slot="' + s + '" data-sent="1" data-focus="bf-' + s + '">' + (s === 'cover' ? 'Cover letter' : 'Resume') + '</button><span class="paper">' + esc(RC.fileName(a, s)) + '</span></li>').join('') + '</ul></div></section>' +
        '</div></article>'
    };
  }
  const earlierPrep = (a) => { const l = (a.preparation || {}).earlier || []; return l.length ? '<details class="fold small-fold screen"><summary><h3>Before your edits</h3></summary><ol class="log">' + l.slice().reverse().map((x) => '<li><time datetime="' + x.day + '">' + D.short(x.day) + '</time><span>' + esc(x.question) + (x.example ? ' ' + esc(x.example) : '') + (x.gap ? ' Gap: ' + esc(x.gap) : '') + '</span></li>').join('') + '</ol></details>' : ''; };
  RC.actions['prep-edit'] = (d) => {
    const a = RC.app(d.key), old = d.i != null ? a.preparation.practice[Number(d.i)] : null, o = old || {};
    const area = (id, v, ph, x) => '<textarea class="input" id="' + id + '" rows="2" placeholder="' + esc(ph || '') + '" ' + (x || '') + '>' + esc(v || '') + '</textarea>';
    const save = (label, next) => RC.change(label, () => {
      const before = a.preparation ? JSON.stringify(a.preparation) : null;
      const p = a.preparation = before ? JSON.parse(before) : { practice: [], ask: [] };
      if (old) p.earlier = (p.earlier || []).concat(Object.assign({ day: RC.state.today }, old));
      next(p.practice);
      return () => { a.preparation = before ? JSON.parse(before) : undefined; };
    });
    UI.dialog({
      title: old ? 'Edit this question' : 'Add a question to rehearse', wide: true,
      body: UI.field('What they may ask', area('q-q', o.question, '', 'autofocus'), { id: 'q-q' }) +
        UI.field('The example you would give', area('q-ex', o.example), { id: 'q-ex', optional: true }) +
        UI.field('Where your Profile shows it', '<input class="input" id="q-ev" autocomplete="off" value="' + esc(o.evidence || '') + '" placeholder="Profile, Harbourline Logistics">', { id: 'q-ev', optional: true }) +
        UI.field('Or the gap, if you have no example', area('q-gap', o.gap, 'No, but this is what carries over'), { id: 'q-gap', optional: true }) +
        UI.field('A private reminder', area('q-why', o.rationale, 'They pressed on this last time'), { id: 'q-why', optional: true, hint: 'Never printed.' }),
      actions: (old ? '<button type="button" class="btn danger quiet push" id="q-rm">Remove</button>' : '') + '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save</button>',
      onOpen: (form) => { const rm = form.querySelector('#q-rm'); if (rm) rm.addEventListener('click', () => { const e = save('Removed a question for ' + a.company, (l) => l.splice(Number(d.i), 1)); UI.closeDialog(); UI.done(e); }); },
      onSubmit: (form) => {
        const v = (id) => form.querySelector('#' + id).value.trim();
        if (!v('q-q')) return UI.fieldError(form, 'q-q', 'Write the question.');
        if (v('q-ex') && v('q-gap')) return UI.fieldError(form, 'q-gap', 'Keep either the example or the gap.');
        const data = { question: v('q-q'), example: v('q-ex') || undefined, evidence: v('q-ev') || undefined, gap: v('q-gap') || undefined, rationale: v('q-why') || undefined };
        const e = save((old ? 'Edited' : 'Added') + ' a question for ' + a.company, (l) => { if (old) l[Number(d.i)] = data; else l.push(data); });
        UI.closeDialog(); UI.done(e);
        return null;
      }
    });
  };
  RC.actions['hide-answers'] = (d, el) => { hideAnswers = el.checked; shown.clear(); RC.render(); };
  RC.actions['show-answer'] = (d) => { shown.add(d.id); RC.render(); };
  RC.actions.print = () => window.print();
  RC.actions.practised = (d, el) => { if (el.checked) practised.add(d.id); else practised.delete(d.id); el.closest('li').classList.toggle('done', el.checked); };
  RC.actions['add-ask'] = (d, form) => {
    const a = RC.app(d.key), v = form.querySelector('input').value.trim();
    if (!v) return;
    const e = RC.change('Added a question for ' + a.company, () => {
      const before = a.preparation ? JSON.stringify(a.preparation) : null;
      a.preparation = a.preparation || { practice: [], ask: [] };
      a.preparation.ask = a.preparation.ask.concat(v);
      return () => { a.preparation = before ? JSON.parse(before) : undefined; };
    });
    form.querySelector('input').value = '';
    UI.done(e, 'Question added.');
  };
})(window.RC);
