/* The lists. One table, with the columns that suit the question each place asks. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;
  const each = {}; // each list keeps its own filter, sort, ticks and columns
  const stateOf = (view) => each[view] || (each[view] = { q: '', track: '', status: '', quiet: '', gap: '', sort: null, byStage: false, extra: new Set(), picked: new Set(), last: null, shown: [], all: false });
  let st = stateOf('all');

  /* On Waiting to hear a finished row stays where it was, ticked, until you leave or re-order the list.
     The order is held too, so the next company never slides under the pointer. */
  /* The less common questions, kept in one menu. An empty answer asks nothing. */
  const ASK = {
    fit: ['Fit', [['', 'Any Fit'], 'Strong', 'Good', 'Marginal', 'Poor', ['none', 'Not assessed']], (a, v) => v === 'none' ? !a.fit : a.fit === v],
    interest: ['Interest', [['', 'Any Interest'], 'High', 'Medium', 'Low', ['none', 'Not set']], (a, v) => v === 'none' ? !a.interest : a.interest === v],
    pay: ['Pay', [['', 'Any pay'], ['120', '$120k a year or more'], ['150', '$150k a year or more'], ['180', '$180k a year or more'], ['stated', 'Stated'], ['none', 'Not stated']], (a, v) => { const top = a.offer_pay || a.pay_max || a.pay_min; return v === 'none' ? !top : v === 'stated' ? !!top : !!top && (a.pay_unit || 'year') === 'year' && top >= Number(v) * 1000; }],
    arr: ['Arrangement', [['', 'Any arrangement'], ['on-site', 'On-site'], ['hybrid', 'Hybrid'], ['remote', 'Remote'], ['none', 'Not recorded']], (a, v) => v === 'none' ? !a.arrangement : a.arrangement === v],
    closes: ['Closing date', [['', 'Any closing date'], ['week', 'Within a week'], ['ahead', 'Still ahead'], ['gone', 'Passed'], ['none', 'No date']], (a, v) => { const t = RC.state.today; return v === 'none' ? !a.closes : !!a.closes && (v === 'gone' ? a.closes < t : a.closes >= t && (v === 'ahead' || D.diff(a.closes, t) <= 7)); }],
    source: ['Found on', () => [['', 'Anywhere']].concat(Array.from(new Set(RC.state.apps.map((a) => a.source).filter(Boolean))).sort().map((s) => [s, s === 'by hand' ? 'Added by hand' : RC.sourceName(s)]), [['none', 'Not recorded']]), (a, v) => v === 'none' ? !a.source : a.source === v]
  };
  const asked = (s) => Object.keys(ASK).filter((k) => s.ask && s.ask[k]);
  const wait = stateOf('waiting');
  wait.held = {}; wait.order = null;
  const letGo = (s) => { if (s === wait) { s.held = {}; s.order = null; } };
  RC.waiting = {
    arrive: () => letGo(wait),
    finish: (id, text, entry) => {
      const key = id.split('-')[0];
      wait.order = wait.order || wait.every; wait.held[key] = { text, entry: entry.id, fresh: true }; wait.picked.delete(key);
      RC.state.doneToday.push({ id: entry.id, key, text, status: RC.app(key).status });
    },
    unfinish: (entryId) => Object.keys(wait.held).forEach((k) => { if (String(wait.held[k].entry) === String(entryId)) delete wait.held[k]; })
  };
  const heldRow = (a) => { const h = st === wait && wait.held[a.key]; return h || null; };

  const VIEWS = {
    preparing: { title: 'Preparing', sub: 'What is left to do before you send?', cols: ['closes', 'role', 'status', 'resume', 'cover', 'nextdo'], sort: ['closes', 1] },
    waiting: { title: 'Waiting to hear', sub: 'Sent, and no answer yet.', cols: ['silence', 'role', 'follow', 'person', 'fdo'], sort: ['follow', 1] },
    talking: { title: 'Interviews & offers', sub: 'Who is talking to you, and what comes next?', cols: ['next', 'role', 'status', 'what', 'pay', 'fit', 'interest'], sort: ['next', 1] },
    closed: { title: 'Closed', sub: 'What ended, and what you wrote about it.', cols: ['ended', 'role', 'status', 'got', 'reason', 'excerpt'], sort: ['ended', -1] },
    all: { title: 'All applications', sub: 'Everything you have saved, open and closed.', cols: ['next', 'role', 'status', 'what', 'pay', 'fit', 'interest'], sort: ['next', 1] }
  };
  const OPTIONAL = { track: 'Track', location: 'Location', arrangement: 'Arrangement', source: 'Source', added: 'Saved on', applied: 'Applied on', closes: 'Closes', moved: 'Last change' };

  /* You talked, then heard nothing, and it is time to ask: that is waiting too. */
  const wentQuiet = (a) => { const f = a.status === 'Interviewing' && !RC.over(a) && RC.followUp(a); return !!(f && f.isDue); };
  const pool = (view) => RC.state.apps.filter((a) => view === 'all' ? true : RC.group(a) === view || (view === 'waiting' && wentQuiet(a)));
  const spoke = (a) => RC.reached(a, 'Interviewing');
  const QUIET = [['', 'Any silence'], ['due', 'Follow-up due'], ['30', '30 days or more'], ['45', '45 days or more']];
  const silent = (a) => D.diff(RC.state.today, RC.lastContact(a));

  const reasonText = (a) => a.close_reason ? (RC.CLOSE_REASONS[a.close_reason] || a.close_reason) : '';
  const furthest = (a) => ['Accepted', 'Offer', 'Interviewing', 'Applied', 'Draft', 'Shortlisted', 'Lead'].find((s) => RC.reached(a, s)) || 'Lead';
  const haystack = (a) => [a.company, a.title, a.location, a.track, a.status, a.recruiter, a.documents.notes, reasonText(a), a.filter_note, a.fit_evidence]
    .concat(a.contacts.map((c) => c.name + ' ' + c.role + ' ' + c.email)).concat(a.events.map((e) => e.title + ' ' + e.outcome + ' ' + e.place)).concat((a.gaps || []).map((g) => g.name + ': ' + g.detail)).filter(Boolean).join('\n');

  RC.ui.haystack = haystack;

  const noteLine = (a) => {
    const lines = String(a.documents.notes || '').split('\n').map((l) => l.replace(/^[-#\s]+/, '').replace(/^Notes$/, '')).filter(Boolean);
    return lines[lines.length - 1] || '';
  };

  const fileCell = (a, slot) => {
    if (slot === 'cover' && !RC.needsLetter(a) && RC.docState(a, slot) === 'missing') return '<span class="muted">Not needed</span>';
    const s = RC.docState(a, slot);
    return { built: '<span class="tag ok">' + icon('check') + 'PDF ready</span>', attached: '<span class="tag ok">' + icon('check') + 'Your file</span>', written: '<span class="tag part">Written, no PDF</span>', missing: '<span class="tag none">Not written</span>' }[s];
  };

  /* What comes next for one application, wherever it is: late work first, then dates, then a follow-up. */
  const todo = (a) => a.status === 'Lead' ? 'Decide' : RC.isReady(a) ? 'Send it' : 'Write the documents';
  const coming = (a) => {
    if (RC.calledOff(a)) return {};
    const n = RC.nextDated(a);
    if (n) return { day: n.day, time: n.time, what: n.kind === 'closes' ? todo(a) : n.title };
    if (a.next_step && a.next_step.at.slice(0, 10) < RC.state.today && a.status !== 'Accepted') return { day: a.next_step.at.slice(0, 10), what: a.next_step.what, late: true };
    if (RC.UNSENT.includes(a.status) && a.closes) return { day: a.closes, what: 'The ad closed', late: true };
    const f = RC.followUp(a);
    return f && f.isDue ? { day: f.due, what: 'Follow-up due', due: true } : {};
  };

  /* A silence, drawn as the timeline draws time: solid until a follow-up falls due, dashed after it. */
  const hush = (a, longest) => {
    const f = RC.followUp(a); if (!f) return '';
    const n = D.diff(RC.state.today, RC.lastContact(a)), k = RC.state.followUpDays, at = (d) => (d / longest * 100).toFixed(1) + '%';
    return '<span class="hush" aria-hidden="true"><i style="width:' + at(Math.min(n, k)) + '"></i>' + (n > k ? '<i class="over" style="left:' + at(k) + ';width:' + at(n - k) + '"></i>' : '') + '<b style="left:' + at(k) + '"></b></span>';
  };
  const followWords = (a) => { const f = RC.followUp(a); return !f ? (a.next_step ? esc(a.next_step.what) + ', ' + D.withDay(a.next_step.at.slice(0, 10)) : '') : f.isDue ? 'Due since ' + D.withDay(f.due) : 'From ' + D.withDay(f.due); };

  /* On a narrow list these facts leave their columns and sit under the role, in words. */
  const folded = (a, cols) => {
    const f = {
      status: () => UI.status(a), what: () => { const n = coming(a); return n.what ? esc(n.what) : ''; }, follow: () => followWords(a),
      resume: () => 'Resume: ' + words(a, 'resume'), cover: () => 'Letter: ' + words(a, 'cover'),
      fit: () => a.fit ? a.fit + ' fit' : '', interest: () => a.interest ? a.interest + ' interest' : '', pay: () => a.offer_pay ? '$' + a.offer_pay.toLocaleString('en-AU') + ' offered' : esc(RC.pay(a, true)),
      person: () => a.contacts.length ? esc(a.contacts[0].name) : '', reason: () => esc(reasonText(a))
    };
    return '<span class="folded sub-line">' + cols.filter((c) => f[c]).map((c) => { const t = f[c](); return t ? '<span class="f-' + c + '">' + t + '</span>' : ''; }).join('') + '</span>';
  };
  const words = (a, slot) => slot === 'cover' && !RC.needsLetter(a) && RC.docState(a, slot) === 'missing' ? 'not needed' : { built: 'PDF ready', attached: 'your file', written: 'no PDF yet', missing: 'not written' }[RC.docState(a, slot)];

  const COLS = {
    role: { label: 'Role', sort: (a) => a.company.toLowerCase(), cell: (a, ctx) => '<a class="row-title" data-rowfocus data-focus="t-' + a.key + '" href="' + UI.url(a) + '" title="' + esc(a.company) + '">' + esc(a.company) + '</a><span class="sub-line clip" title="' + esc(a.title) + '">' + esc(a.title) + '</span>' + (ctx.dup ? '<span class="sub-line dup">Same role as another, at ' + esc(ctx.dup.status) + '</span>' : '') + folded(a, ctx.cols) + (ctx.hit ? '<span class="hit">' + ctx.hit + '</span>' : '') },
    status: { label: 'Status', sort: (a) => RC.STATUSES.indexOf(a.status), cell: (a) => UI.status(a) },
    fit: { label: 'Fit', sort: (a) => -(RC.FIT_RANK[a.fit] || 0), cell: (a) => UI.fit(a) },
    interest: { label: 'Interest', sort: (a) => -(RC.INT_RANK[a.interest] || 0), cell: (a) => UI.interestSelect(a, true) },
    pay: { label: 'Pay', sort: (a) => -(a.offer_pay || a.pay_max || a.pay_min || 0), cell: (a) => a.offer_pay ? '<strong>$' + a.offer_pay.toLocaleString('en-AU') + '</strong><span class="sub-line">offered</span>' : esc(RC.pay(a, true)) || '<span class="muted">Not stated</span>' },
    next: { label: 'Next', sort: (a) => { const n = coming(a); return n.day ? (n.late ? '0' : n.due ? '2' : '1') + n.day + (n.time || '99') : '9' + (999999 - Number((RC.statusDay(a) || '').replace(/-/g, '').slice(2))); }, cell: (a, ctx) => { const n = coming(a); return n.day ? UI.whenCell(UI.dayWord(n.day), n.time || (n.late || n.due ? D.relative(n.day) : UI.inDays(n.day)), { late: n.late, stroke: ctx.stroke }) : ''; } },
    what: { label: 'Next step', cell: (a) => { const n = coming(a); return n.what ? '<span class="lines">' + esc(n.what) + '</span>' : '<span class="muted">' + (RC.calledOff(a) ? 'Ended ' + D.short(RC.statusDay(a)) : 'Nothing dated') + '</span>'; } },
    silence: { label: 'Silent for', sort: (a) => RC.lastContact(a), cell: (a) => UI.whenCell(RC.plural(D.diff(RC.state.today, RC.lastContact(a)), 'day'), 'since ' + D.short(RC.lastContact(a))) },
    moved: { label: 'Last change', sort: (a) => RC.statusDay(a), cell: (a) => D.short(RC.statusDay(a)) },
    closes: { label: 'Closes', sort: (a) => a.closes || '9', cell: (a, ctx) => a.closes ? UI.whenCell(UI.dayWord(a.closes), UI.inDays(a.closes), { late: a.closes < RC.state.today && RC.UNSENT.includes(a.status), stroke: ctx.stroke }) : '<span class="muted">' + (a.closes_unclear ? 'Unclear' : 'No date') + '</span>' },
    resume: { label: 'Resume', cell: (a) => fileCell(a, 'resume') },
    cover: { label: 'Cover letter', cell: (a) => fileCell(a, 'cover') },
    nextdo: { label: '', cell: (a) => {
      const small = (l, act, data, focus, label) => UI.btn(l, act, Object.assign({ key: a.key }, data), { kind: 'small', focus: focus + '-' + a.key, label });
      const rest = [a.url ? ['Open ad', 'open-ad', { key: a.key }] : null, RC.isReady(a) ? [RC.needsLetter(a) ? 'Download both files' : 'Download the resume', 'download-both', { key: a.key }] : ['Record as applied…', 'applied', { key: a.key }], ['Change Status…', 'move', { key: a.key }]];
      const main = a.closes && a.closes < RC.state.today ? small('Dismiss', 'dismiss', {}, 'ds', 'Dismiss ' + a.company + ', which has closed')
        : RC.isReady(a) ? small('Record as applied', 'applied', {}, 'ap', 'Record that you applied to ' + a.company)
        : RC.state.client ? UI.btn('Copy ' + (RC.docState(a, 'resume') === 'missing' || RC.docState(a, 'resume') === 'written' ? 'resume' : 'letter') + ' prompt', 'prompt', { key: a.key, which: 'draft' }, { kind: 'small quiet', focus: 'cp-' + a.key, label: 'Copy the drafting prompt for ' + a.company })
        : ['resume', 'cover'].filter((s) => (s === 'resume' || RC.needsLetter(a)) && RC.docState(a, s) !== 'attached' && RC.docState(a, s) !== 'built').slice(0, 1).map((s) => small('Attach ' + (s === 'resume' ? 'resume' : 'cover letter'), 'attach', { slot: s }, 'at', 'Attach a ' + (s === 'resume' ? 'resume' : 'cover letter') + ' for ' + a.company)).join('');
      return '<span class="cell-actions">' + main + UI.menu('More for ' + a.company, rest, 'pm-' + a.key) + '</span>';
    } },
    applied: { label: 'Applied', sort: (a) => RC.sentDay(a) || '', cell: (a) => { const d = RC.sentDay(a); if (!d) return '<span class="muted">Not sent</span>'; const l = RC.sentLog(a); return (l.approx ? 'About ' : '') + D.short(d) + '<span class="sub-line">' + D.diff(RC.state.today, d) + ' days ago</span>'; } },
    follow: { label: 'Follow up', sort: (a) => { const f = RC.followUp(a); return f ? f.due : '9' + ((a.next_step || {}).at || ''); }, cell: (a, ctx) => hush(a, ctx.longest) + '<span class="sub-line">' + followWords(a) + '</span>' },
    person: { label: 'Person', sort: (a) => (a.contacts[0] || {}).name || '~', cell: (a) => a.contacts.length ? esc(a.contacts[0].name) + (a.contacts.length > 1 ? '<span class="sub-line">and ' + (a.contacts.length - 1) + ' more</span>' : '') : '' },
    fdo: { label: '', cell: (a) => { const f = RC.followUp(a); return f ? '<span class="cell-actions">' + UI.btn('Followed up', 'followup', { key: a.key, row: a.key + '-wait' }, { kind: 'small', focus: 'fu-' + a.key, label: 'Followed up with ' + a.company }) + UI.followMenu(a, a.key + '-wait') + '</span>' : ''; } },
    ended: { label: 'Ended', sort: (a) => RC.statusDay(a), cell: (a) => UI.whenCell(UI.dayWord(RC.statusDay(a)), D.relative(RC.statusDay(a))) },
    got: { label: 'Got as far as', sort: (a) => ['Lead', 'Shortlisted', 'Draft', 'Applied', 'Interviewing', 'Offer', 'Accepted'].indexOf(furthest(a)), cell: (a) => furthest(a) === 'Interviewing' ? 'Interview' : furthest(a) },
    reason: { label: 'Why', sort: (a) => reasonText(a), cell: (a) => esc(reasonText(a)) || '<span class="muted">Not recorded</span>' },
    excerpt: { label: 'Your note', cell: (a) => noteLine(a) ? '<span class="excerpt">' + esc(noteLine(a)) + '</span>' : '<span class="muted">None</span>' },
    track: { label: 'Track', sort: (a) => a.track, cell: (a) => esc(a.track) },
    location: { label: 'Location', sort: (a) => a.location || '~', cell: (a) => esc(a.location) || '<span class="muted">—</span>' },
    arrangement: { label: 'Arrangement', sort: (a) => a.arrangement || '~', cell: (a) => esc(a.arrangement) || '<span class="muted">—</span>' },
    source: { label: 'Source', sort: (a) => a.source || '~', cell: (a) => esc(a.source) || '<span class="muted">—</span>' },
    added: { label: 'Saved on', sort: (a) => a.added || '', cell: (a) => D.short(a.added) }
  };

  /* What this list says today, in a sentence. */
  const lineOf = (view, all) => {
    const name = (a) => '<a href="' + UI.url(a) + '">' + esc(a.company) + '</a>', n = (x, one, many) => RC.count(x, one, many), t = RC.state.today;
    if (!all.length) return '';
    if (view === 'waiting') {
      const due = RC.followUps().length, long = all.slice().sort((a, b) => silent(b) - silent(a))[0];
      return (due ? (due > 9 ? 'You have ' + due + ' follow-ups due. ' : n(due, 'follow-up is', 'follow-ups are') + ' due. ') : 'No follow-up is due yet. ') + name(long) + ' has been silent longest, ' + RC.plural(silent(long), 'day') + '.';
    }
    if (view === 'preparing') {
      const next = all.filter((a) => a.closes && a.closes >= t).sort((a, b) => a.closes.localeCompare(b.closes))[0], ready = all.filter((a) => RC.isReady(a) && !(a.closes && a.closes < t)).length;
      return (next ? name(next) + ' closes first, ' + (D.diff(next.closes, t) < 2 ? D.relative(next.closes) : 'on ' + D.withDay(next.closes)) + '. ' : '') + (ready ? (ready > 9 ? 'There are ' + ready : n(ready, 'is', 'are')) + ' ready to send.' : 'None is ready to send yet.');
    }
    if (view === 'talking') {
      const next = all.map((a) => RC.nextDated(a)).filter(Boolean).sort((x, y) => (x.day + (x.time || '99')).localeCompare(y.day + (y.time || '99')))[0], offer = RC.offers()[0];
      const reply = offer && (!next || next.app !== offer) ? ' ' + name(offer) + (offer.next_step ? ' needs your reply by ' + D.withDay(offer.next_step.at.slice(0, 10)) + '.' : ' made an offer, with no reply date.') : '';
      return ((next ? name(next.app) + ' is next, ' + (D.diff(next.day, t) < 2 ? D.relative(next.day) : 'on ' + D.withDay(next.day)) + (next.time ? ' at ' + next.time : '') + '.' : 'Nothing is booked.') + reply).trim();
    }
    if (view === 'closed') { const last = all.slice().sort((a, b) => RC.statusDay(b).localeCompare(RC.statusDay(a)))[0], met = all.filter((a) => RC.reached(a, 'Interviewing')).length; return name(last) + ' was the last to close, on ' + D.short(RC.statusDay(last)) + '. ' + (met ? 'Of all of them, ' + RC.word(met) + ' reached an interview.' : 'None of them reached an interview.'); }
    const sent = all.filter(RC.wasSent).length, open = all.filter((a) => RC.isActive(a)).length;
    return 'You have saved ' + RC.word(all.length) + ' and sent ' + RC.word(sent) + '. ' + (open ? 'Of those saved, ' + RC.word(open) + (open === 1 ? ' is' : ' are') + ' still open.' : 'None is still open.');
  };

  UI.pagers.reg = () => st;
  RC.actions['reg-pick'] = (d, el, e) => { UI.pickRange(st.picked, st.last, d.key, st.shown, el.checked, e && e.shiftKey); st.last = d.key; RC.render(); };
  RC.actions['reg-pick-all'] = (d, el) => { st.shown.forEach((k) => el.checked ? st.picked.add(k) : st.picked.delete(k)); RC.render(); };
  RC.actions['reg-pick-every'] = () => { st.every.filter((k) => !heldRow(RC.app(k))).forEach((k) => st.picked.add(k)); RC.render(); const b = document.querySelector('[data-focus="rb-close"], [data-focus="rb-move"]'); if (b) b.focus(); };
  /* Silence is not a no. It is closed as what it was. */
  RC.actions['bulk-noreply'] = () => { const l = Array.from(st.picked), e = RC.move(l, 'Rejected', { reason: 'no-response' }); if (!e.failed) st.picked.clear(); UI.done(e, 'Closed ' + RC.plural(l.length, 'application') + ': no response.'); };
  RC.actions['reg-clear-picks'] = () => { st.picked.clear(); RC.render(); };
  RC.actions['bulk-move'] = () => { const s = st; RC.ui.bulkMove(Array.from(s.picked), () => s.picked.clear()); };
  RC.actions['bulk-follow'] = () => { const l = Array.from(st.picked).map(RC.app).filter((a) => RC.followUp(a)); if (!l.length) { UI.toast('None of these is waiting on a follow-up.'); return; } const e = RC.recordFollowUps(l); if (!e.failed) st.picked.clear(); UI.done(e, 'Recorded ' + RC.plural(l.length, 'follow-up') + '.'); };

  RC.views.apps = (r) => {
    const view = VIEWS[r.parts[1]] ? r.parts[1] : 'all';
    const def = VIEWS[view];
    st = stateOf(view);
    const pickable = view !== 'talking';
    if (r.query.get('sort')) st.sort = [r.query.get('sort'), 1];
    if (r.query.has('q')) { st.q = r.query.get('q'); }
    if (r.query.get('group')) st.byStage = true;
    /* A gap from How it's going: exactly the jobs that were counted there. */
    if (r.query.get('gap') || r.query.get('track')) { st.gap = r.query.get('gap') || ''; st.q = st.status = ''; st.ask = {}; st.track = r.query.get('track') || ''; st.page = 1; RC.clearQuery(); }
    const [sortKey, dir] = st.sort || def.sort;
    const all = view === 'waiting' ? RC.state.apps.filter((a) => RC.group(a) === view || wentQuiet(a) || wait.held[a.key]) : pool(view);
    const q = UI.words(st.q);
    let list = all.filter((a) => (!q.length || UI.matches(haystack(a), q)) && (view !== 'all' || asked(st).every((k) => ASK[k][2](a, st.ask[k]))) && (!st.track || a.track === st.track) && (!st.gap || (a.gaps || []).some((g) => g.name === st.gap)) && (!st.quiet || heldRow(a) || (st.quiet === 'due' ? (RC.followUp(a) || {}).isDue : silent(a) >= Number(st.quiet))) && (!st.status || view !== 'all' || (st.status === 'active' ? RC.isActive(a) : st.status === 'Filtered' ? RC.isFiltered(a) : a.status === st.status && !RC.isFiltered(a))));
    const sorter = (COLS[sortKey] || COLS.role).sort || COLS.role.sort;
    list = list.slice().sort((a, b) => { const x = sorter(a), y = sorter(b); return (x < y ? -1 : x > y ? 1 : a.company.localeCompare(b.company)) * dir; });

    if (view === 'waiting' && wait.order) { const at = (a) => { const i = wait.order.indexOf(a.key); return i < 0 ? 9999 : i; }; list.sort((a, b) => at(a) - at(b)); }

    /* Those you have talked to come first. */
    const talked = view === 'waiting' && list.some(spoke);
    if (talked) list = list.filter(spoke).concat(list.filter((a) => !spoke(a)));

    let cols = def.cols.slice();
    if (view === 'all') st.extra.forEach((c) => { if (!cols.includes(c)) cols.push(c); });
    st.picked.forEach((k) => { if (!list.some((a) => a.key === k)) st.picked.delete(k); });
    const order = ['Lead', 'Shortlisted', 'Draft', 'Applied', 'Interviewing', 'Offer', 'Accepted', 'Rejected', 'Withdrawn', 'Dismissed'], grouped = view === 'all' && st.byStage;
    if (grouped) list = list.map((a, i) => [a, i]).sort((x, y) => order.indexOf(x[0].status) - order.indexOf(y[0].status) || x[1] - y[1]).map((x) => x[0]);
    const page = UI.pageOf(st, list.length), rows = list.slice(page.from, page.to);
    st.shown = rows.filter((a) => !heldRow(a)).map((a) => a.key); st.every = list.map((a) => a.key);
    const soonest = view === 'waiting' || view === 'closed' ? null : UI.soonest(list, (a) => { const n = coming(a); return n.due || !n.day ? null : n; });
    const dups = RC.duplicates(), longest = wait.order && view === 'waiting' ? wait.longest : wait.longest = Math.max(RC.state.followUpDays * 1.5, ...all.map((a) => D.diff(RC.state.today, RC.lastContact(a))));
    const ctx = (a) => {
      let hit = '';
      if (st.gap) { const g = a.gaps.find((x) => x.name === st.gap); hit = 'Gap: ' + esc(g.name + ': ' + g.detail); }
      else if (q.length && !UI.matches(a.company + ' ' + a.title, q)) {
        const text = [a.documents.notes, reasonText(a)].concat(a.events.map((e) => e.outcome)).concat(a.contacts.map((c) => c.name + ', ' + c.role)).concat((a.gaps || []).map((g) => 'Gap: ' + g.name + ': ' + g.detail), a.fit_evidence).filter(Boolean).map((t) => [t, q.filter((w) => UI.wordAt(UI.plain(t), w) > -1).length]).filter((x) => x[1]).sort((x, y) => y[1] - x[1])[0];
        if (text) hit = UI.snippet(text[0].replace(/^# Notes\s*/, '').replace(/\n+/g, ' '), q);
      }
      return { hit, longest, cols, stroke: a.key === soonest, dup: view === 'closed' ? null : dups[a.key] };
    };
    const cls = (c, i) => i === 0 ? 'when c-when' : 'c-' + c;
    const th = (c, i) => {
      const col = COLS[c];
      if (!col.label) return '<th class="c-act"><span class="sr">Action</span></th>';
      if (!col.sort) return '<th scope="col" class="' + cls(c, i) + '">' + col.label + '</th>';
      return '<th scope="col" class="' + cls(c, i) + '" aria-sort="' + (sortKey === c ? (dir > 0 ? 'ascending' : 'descending') : 'none') + '"><button type="button" data-action="sort" data-view="' + view + '" data-col="' + c + '" data-focus="sort-' + c + '">' + col.label + (sortKey === c ? icon(dir > 0 ? 'up' : 'down') : '') + '</button></th>';
    };
    const tick = (a) => pickable ? '<td class="c-check"><input type="checkbox" data-action="reg-pick" data-key="' + a.key + '" data-focus="rc-' + a.key + '" aria-label="Select ' + esc(a.company) + '"' + (st.picked.has(a.key) ? ' checked' : '') + '></td>' : '<td class="c-check"></td>';
    /* Finished here: a tick where the date was, and what happened, with Undo, under the name. */
    const doneRow = (a, h) => { const fresh = h.fresh; h.fresh = false; return '<tr class="done' + (fresh ? ' fresh' : '') + '" data-row data-key="' + a.key + '"><td class="c-check"></td><td class="when c-when">' + UI.tick + '</td><th scope="row" class="c-role" colspan="' + (cols.length - 1) + '"><a class="row-title" data-rowfocus data-focus="t-' + a.key + '" href="' + UI.url(a) + '">' + esc(a.company) + '</a><span class="sub-line">' + UI.doneBit(h, 'fu-' + a.key) + '</span></th></tr>'; };
    const tr = (a) => { const h = heldRow(a); if (h) return doneRow(a, h); const c = ctx(a); return '<tr data-row data-key="' + a.key + '" data-href="' + UI.url(a) + '"' + (st.picked.has(a.key) ? ' class="picked"' : '') + '>' + tick(a) + cols.map((k, i) => k === 'role' ? '<th scope="row" class="c-role">' + COLS[k].cell(a, c) + '</th>' : '<td class="' + (COLS[k].label ? cls(k, i) : 'c-act') + '">' + COLS[k].cell(a, c) + '</td>').join('') + '</tr>'; };

    // Grouped rows keep one heading for each Status on the page, with the count for all of it.
    const part = (title, here, n) => here.length ? '<tr class="stage-row"><th colspan="' + (cols.length + 1) + '">' + title + ' <span class="count">' + n + '</span></th></tr>' + here.map(tr).join('') : '';
    const byTalk = (yes) => (l) => l.filter((a) => spoke(a) === yes);
    const body = talked ? part('Talked, then silent', byTalk(true)(rows), byTalk(true)(list).length) + part('Applied, no answer yet', byTalk(false)(rows), byTalk(false)(list).length) : !grouped ? rows.map(tr).join('') : order.map((s) => { const here = rows.filter((a) => a.status === s); return here.length ? '<tr class="stage-row"><th colspan="' + (cols.length + 1) + '">' + s + ' <span class="count">' + list.filter((a) => a.status === s).length + '</span></th></tr>' + here.map(tr).join('') : ''; }).join('');
    const allHere = st.shown.length && st.shown.every((k) => st.picked.has(k));

    const filtering = q.length || (view === 'all' && asked(st).length) || st.track || st.gap || st.quiet || (view === 'all' && st.status);
    let content;
    if (!all.length) {
      const empties = {
        preparing: ['Nothing in preparation', 'Shortlist a Lead and it moves here, with its resume and cover letter.', '<a class="btn primary" href="#/leads">Go to Leads</a>'],
        waiting: ['Nothing waiting', 'When you record an application as sent, it waits here, and Rolecall tells you when to follow up.', UI.link('Go to Preparing', '#/apps/preparing', {})],
        talking: ['No interviews or offers yet', 'When someone asks to talk, change the application’s Status and add the date.', UI.link('Go to Waiting to hear', '#/apps/waiting', {})],
        closed: ['Nothing closed', 'Rejected and withdrawn applications are kept here with their history.', UI.link('All applications', '#/apps/all', {})],
        all: ['No applications yet', 'Add the first role you are looking at.', UI.btn('Add a Lead', 'add', {}, { kind: 'primary', icon: 'plus' })]
      };
      content = UI.empty(empties[view][0], empties[view][1], empties[view][2]);
    } else if (!list.length) {
      content = UI.empty('No matches', 'Nothing here matches. Try fewer words, or search everything.', UI.btn('Clear filters', 'reg-clear', {}, {}) + (st.q ? UI.link('Search everything for “' + st.q + '”', '#/search?q=' + encodeURIComponent(st.q), { icon: 'search' }) : ''));
    } else {
      content = '<div class="table-wrap" data-scroll="reg"><table class="grid register v-' + view + '" style="--extra:' + (cols.length - def.cols.length) + '"><caption class="sr">' + def.title + ', ' + list.length + ' rows</caption><thead><tr>' + (pickable ? '<th class="c-check"><input type="checkbox" data-action="reg-pick-all" data-focus="rc-all" aria-label="' + (page.pages > 1 ? 'Tick the ' + rows.length + ' on this page' : 'Tick all ' + rows.length) + '"' + (allHere ? ' checked' : '') + '></th>' : '<td class="c-check"></td>') + cols.map(th).join('') + '</tr></thead><tbody>' + body + '</tbody></table>' + '</div>' +
        (st.picked.size || page.pages > 1 || (st.quiet && view === 'waiting') ? '<div class="list-foot' + (st.picked.size ? ' bulk' : '') + '">' + (st.picked.size ? '<div class="foot-do" role="group" aria-label="Selection"><strong>' + st.picked.size + ' ticked</strong>' + (view === 'waiting' ? UI.btn('Followed up ' + st.picked.size, 'bulk-follow', {}, { focus: 'rb-follow' }) + UI.btn('No reply. Close ' + st.picked.size, 'bulk-noreply', {}, { focus: 'rb-close' }) : '') + UI.btn('Change Status…', 'bulk-move', {}, { focus: 'rb-move' }) + (allHere && page.pages > 1 && st.picked.size < list.length ? UI.btn('Tick all ' + list.length, 'reg-pick-every', {}, { kind: 'quiet', focus: 'rb-every' }) : '') + UI.btn('Clear', 'reg-clear-picks', {}, { kind: 'quiet', focus: 'rb-clear' }) + '</div>' : st.quiet && view === 'waiting' && st.shown.length ? '<div class="foot-do">' + UI.btn('Tick all ' + list.filter((a) => !heldRow(a)).length, 'reg-pick-every', {}, { kind: 'small', focus: 'rb-every' }) + '</div>' : '') + UI.pages(page, 'reg') + '</div>' : '');
    }

    const toolbar = !all.length ? '' : '<div class="toolbar">' +
      '<div class="search-box wide">' + icon('search') + '<input type="search" aria-label="Filter by company, title, person or your notes" placeholder="' + (view === 'closed' ? 'Filter by anything you noted' : 'Filter by name, person or note') + '" value="' + esc(st.q) + '" data-input="reg-q" data-focus="reg-q"></div>' +
      (view === 'waiting' ? '<select aria-label="Silent for" data-change="reg-quiet" data-focus="reg-quiet">' + UI.options(QUIET, st.quiet) + '</select>' : '') +
      (view === 'all' ? '<select aria-label="Status" data-change="reg-status" data-focus="reg-status">' + UI.options([['', 'Every Status'], ['active', 'Active only']].concat(RC.STATUSES.map((s) => [s, s]), [['Filtered', 'Filtered']]), st.status) + '</select>' : '') +
      '<select aria-label="Track" data-change="reg-track" data-focus="reg-track">' + UI.options([['', 'All Tracks']].concat(RC.state.tracks.map((t) => [t.name, t.name])), st.track) + '</select>' +
      (view === 'all' ? '<label class="toggle-chip"><input type="checkbox" data-change="reg-group" data-focus="reg-group"' + (st.byStage ? ' checked' : '') + '><span>Group by Status</span></label>' +
        '<details class="menu asks" data-menu="asks"><summary class="btn quiet small" data-focus="asks">Filters' + (asked(st).length ? ' (' + asked(st).length + ')' : '') + ' ' + icon('chevron') + '</summary><fieldset><legend class="sr">More filters</legend>' + Object.entries(ASK).map(([k, x]) => '<label><span>' + x[0] + '</span><select data-change="reg-ask" data-k="' + k + '" data-focus="ask-' + k + '">' + UI.options(typeof x[1] === 'function' ? x[1]() : x[1], (st.ask || {})[k]) + '</select></label>').join('') + (asked(st).length ? UI.btn('Clear these', 'reg-ask-clear', {}, { kind: 'small quiet', focus: 'ask-clear' }) : '') + '</fieldset></details>' +
        '<details class="menu cols" data-menu="cols"><summary class="btn quiet small" data-focus="cols">Columns ' + icon('chevron') + '</summary><fieldset><legend class="sr">Extra columns</legend>' + Object.entries(OPTIONAL).map(([k, l]) => '<label class="check"><input type="checkbox" data-change="reg-col" data-col="' + k + '" data-focus="col-' + k + '"' + (st.extra.has(k) ? ' checked' : '') + '> ' + l + '</label>').join('') + '</fieldset></details>' : '') +
      (st.gap ? UI.btn('Gap: ' + st.gap, 'reg-gap', {}, { kind: 'small', icon: 'x', focus: 'reg-gap', label: 'Showing the gap ' + st.gap + '. Show every application' }) : '') +
      '<span class="count-line" role="status">' + (filtering ? list.length + ' of ' + all.length : all.length) + (all.length === 1 ? ' application' : ' applications') + '</span>' +
      '</div>';
    const due = view === 'waiting' ? RC.followUps().length : 0;
    const headDo = view === 'talking' && all.length > 1 ? UI.link('Compare side by side', '#/compare', { focus: 'cmp' }) : due > 1 ? UI.btn('Go through the ' + due + ' due', 'round', {}, { focus: 'round' }) : '';

    const closedTabs = view === 'all' || view === 'closed' ? UI.tabs('Register views', [{ id: 'all', label: 'Everything', href: '#/apps/all', count: RC.state.apps.length }, { id: 'closed', label: 'Closed', href: '#/apps/closed', count: pool('closed').length }], view) : '';

    return {
      title: def.title,
      cls: 'fill',
      keys: st.every,
      html: UI.viewHead(def.title, '', closedTabs || headDo, lineOf(view, all)) + (view === 'all' && RC.state.unread.length ? '<p class="notice unread">' + icon('warn') + '<span>' + RC.count(RC.state.unread.length, 'record') + ' can’t be read, so ' + (RC.state.unread.length === 1 ? 'it is' : 'they are') + ' not in this list. <a href="#/unreadable" data-focus="unread">See why</a></span></p>' : '') + toolbar + content,
      after: (main) => {
        main.querySelectorAll('.toolbar details.menu').forEach((m) => {
          if (st.menuOpen === m.dataset.menu) m.open = true;
          m.addEventListener('toggle', () => { if (m.isConnected) st.menuOpen = m.open ? m.dataset.menu : st.menuOpen === m.dataset.menu ? null : st.menuOpen; });
        });
      }
    };
  };

  RC.actions.sort = (d) => {
    const cur = st.sort || VIEWS[d.view].sort;
    letGo(st);
    st.sort = [d.col, cur[0] === d.col ? -cur[1] : 1];
    st.page = 1; RC.clearQuery(); RC.render();
  };
  RC.actions['reg-q'] = (d, el) => { st.q = el.value; st.page = 1; if (RC.route().query.has('q')) RC.clearQuery(); RC.render(); };
  RC.actions['reg-track'] = (d, el) => { st.track = el.value; st.page = 1; RC.render(); };
  RC.actions['reg-status'] = (d, el) => { st.status = el.value; st.page = 1; RC.render(); };
  RC.actions['reg-group'] = (d, el) => { st.byStage = el.checked; st.page = 1; RC.render(); };
  RC.actions['reg-col'] = (d, el) => { if (el.checked) st.extra.add(d.col); else st.extra.delete(d.col); RC.render(); };
  RC.actions['reg-ask'] = (d, el) => { st.ask = Object.assign({}, st.ask, { [d.k]: el.value }); st.page = 1; RC.render(); };
  RC.actions['reg-ask-clear'] = () => { st.ask = {}; st.page = 1; RC.render(); const s = document.querySelector('[data-focus="asks"]'); if (s) s.focus(); };
  RC.actions['reg-quiet'] = (d, el) => { st.quiet = el.value; st.page = 1; st.picked.clear(); RC.render(); };
  RC.actions['reg-gap'] = () => { st.gap = ''; st.page = 1; RC.render(); document.querySelector('[data-focus="reg-q"]').focus(); };
  RC.actions['reg-clear'] = () => { st.q = st.track = st.status = st.gap = st.quiet = ''; st.ask = {}; RC.clearQuery(); RC.render(); };
})(window.RC);
