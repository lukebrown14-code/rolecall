/* Today. What is booked and what closes, then what slipped, then what is coming. Follow-ups at the side. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;

  /* What you finish on this visit stays where it was, ticked, until you leave. */
  const visit = { done: {}, seen: {} };
  RC.today = {
    arrive: () => { visit.done = {}; visit.seen = {}; },
    finish: (id, text, entry) => {
      const app = RC.app(id.split('-')[0]), status = app && app.status;
      visit.done[id] = { text, entry: entry.id, fresh: true, key: app && app.key, status };
      RC.state.doneToday.push({ id: entry.id, key: app && app.key, text, status });
    },
    unfinish: (entryId) => Object.keys(visit.done).forEach((k) => { if (String(visit.done[k].entry) === String(entryId)) delete visit.done[k]; })
  };
  /* What a finished row says is read from the job as it is now. If its Status has moved on since, the row says so,
     and loses its Undo, which would undo the later step too. If the job has since closed, there is nothing to say. */
  const settle = (d) => {
    const a = RC.app(d.key);
    if (!a || a.status === d.status) return d;
    if (['Rejected', 'Withdrawn', 'Dismissed'].includes(a.status)) return null;
    const f = RC.followUp(a);
    return Object.assign({}, d, { entry: null, text: a.status === 'Applied' ? 'Applied.' + (f ? ' Follow up from ' + D.withDay(f.due) + '.' : '') : { Lead: 'Back in Leads.', Shortlisted: 'It is now in Preparing.', Draft: 'It is now in Preparing.', Interviewing: 'They want to talk.', Offer: 'They made an offer.', Accepted: 'You accepted.' }[a.status] });
  };
  /* Put finished rows back into a list at the place they held. */
  function hold(name, list, idOf) {
    const seen = visit.seen[name] || [];
    const now = list.map((x) => ({ id: idOf(x), x }));
    const out = now.filter((n) => !visit.done[n.id]);
    seen.forEach((s, i) => { const d = visit.done[s.id] && settle(visit.done[s.id]); if (d) out.splice(Math.min(i, out.length), 0, { id: s.id, x: s.x, done: d }); });
    visit.seen[name] = out.map((o) => ({ id: o.id, x: o.x }));
    return out;
  }

  const mins = (t) => { const [h, m] = t.split(':').map(Number); return h * 60 + m; };
  const nowTime = () => RC.state.now.slice(11, 16);
  UI.until = (item) => {
    if (item.day !== RC.state.today || !item.time) return '';
    const n = mins(item.time) - mins(nowTime());
    if (n <= 0 && !RC.underway(item)) return 'earlier today';
    if (n <= 0) return n > -1 ? 'starting now' : 'started ' + -n + '\u00a0min ago';
    const h = Math.floor(n / 60), m = n % 60;
    return 'in ' + [h ? h + '\u00a0h' : '', m ? m + '\u00a0min' : ''].filter(Boolean).join('\u00a0');
  };

  const missing = (a) => ['resume', 'cover'].filter((s) => (s === 'resume' || RC.needsLetter(a)) && !['built', 'attached'].includes(RC.docState(a, s))).map((s) => s === 'resume' ? 'a resume' : 'a cover letter').join(' and ');
  UI.missingFiles = missing;

  function detail(item) {
    const a = item.app;
    if (item.kind === 'interview' || item.kind === 'assessment') {
      const names = a.contacts.map((c) => c.name.split(' ')[0]);
      const who = names.length > 1 ? names.slice(0, -1).join(', ') + ' and ' + names[names.length - 1] : names[0];
      return [item.place, who && !names.some((n) => (item.place || '').includes(n)) ? 'With ' + who : ''].filter(Boolean).map((t) => '<span>' + esc(t) + '</span>').join('');
    }
    if (item.kind === 'closes') {
      if (RC.isReady(a)) return '<span>Both files are ready.</span>'.replace('Both files are', RC.needsLetter(a) ? 'Both files are' : 'The resume is');
      if (a.status === 'Lead') return '<span>' + [a.fit ? a.fit + ' fit' : 'Fit not assessed', a.interest ? a.interest.toLowerCase() + ' interest' : '', RC.pay(a, true)].filter(Boolean).map(esc).join(', ') + '</span>';
      return '<span>Still needs ' + missing(a) + '.</span>';
    }
    if (item.kind === 'reply') return '<span>' + esc(a.offer_pay ? '$' + a.offer_pay.toLocaleString('en-AU') + ' offered' : RC.pay(a) + ' advertised') + '</span>';
    return '';
  }

  /* A reply due within a week is the next step. Before that, weighing it up is. */
  UI.replyNow = (a) => !!a.next_step && D.diff(a.next_step.at.slice(0, 10), RC.state.today) <= 7;

  const idOf = (item) => item.app.key + '-' + item.kind + (item.event ? '-' + item.event.id : item.deadline ? '-due' : '');
  function actions(item, main) {
    const a = item.app, row = idOf(item), key = a.key, p = main ? 'primary' : '';
    const move = UI.btn('Reschedule', 'reschedule', { key, event: item.event ? item.event.id : '', row }, { kind: 'quiet', label: 'Reschedule with ' + a.company, focus: 'mv-' + row });
    const owed = a.next_step && /^send/i.test(a.next_step.what) && item.event && a.next_step.at === item.event.at;
    if (item.kind === 'send' || owed) return UI.btn('Mark as sent', 'sendwork', { key, row }, { kind: p, focus: 'do-' + row, label: 'Mark as sent: ' + item.title }) + move;
    if (item.kind === 'interview' || item.kind === 'assessment') {
      if (RC.passed(item) && item.event) return UI.btn('Record how it went', 'outcome', { key, event: item.event.id, row }, { kind: p, focus: 'do-' + row, label: 'Record how it went with ' + a.company }) + move;
      return UI.link('Briefing', UI.url(a, 'brief'), { kind: p, label: 'Briefing for ' + a.company, focus: 'do-' + row }) + (RC.underway(item) && item.event ? UI.btn('How did it go?', 'outcome', { key, event: item.event.id, row }, { kind: 'quiet', focus: 'oc-' + row, label: 'Record how it went with ' + a.company }) : move);
    }
    if (item.kind === 'closes') {
      if (RC.isReady(a)) return UI.btn('Record as applied', 'applied', { key, row }, { kind: p, focus: 'do-' + row }) + UI.menu('More for ' + a.company, [a.url ? ['Open ad', 'open-ad', { key }] : null, [RC.needsLetter(a) ? 'Download both files' : 'Download the resume', 'download-both', { key }], ['Change the closing date…', 'edit', { key, row }]], 'mm-' + row, { kind: '' });
      if (a.status === 'Lead') return UI.btn('Shortlist', 'shortlist', { key, row }, { kind: p, focus: 'do-' + row, label: 'Shortlist ' + a.company }) + UI.btn('Dismiss', 'dismiss', { key, row }, { kind: 'quiet', focus: 'ds-' + row, label: 'Dismiss ' + a.company });
      return UI.link('Open', UI.url(a), { kind: p, label: 'Open ' + a.company, focus: 'do-' + row });
    }
    if (item.kind === 'reply') return UI.btn('Record your reply', 'move', { key, reply: 1, row }, { kind: p, focus: 'do-' + row }) + UI.link('Compare', '#/compare', { kind: 'quiet', focus: 'rr-' + row });
    if (item.title === 'Follow up') return UI.btn('Followed up', 'followup', { key, row }, { kind: p, focus: 'do-' + row, label: 'Record a follow-up with ' + a.company }) + move;
    return UI.link('Open', UI.url(a), { kind: p, label: 'Open ' + a.company, focus: 'do-' + row }) + (item.deadline ? '' : move);
  }

  const freshly = (h) => { const d = visit.done[h.id], f = d.fresh; d.fresh = false; return f; };
  const doneBit = UI.doneBit = (done, focus) => RC.saving && String(done.entry) === RC.saving ? '<span class="done-text pending">Saving…</span>' : '<span class="done-text">' + esc(done.text) + '</span>' + (!done.entry ? '' : ' <button type="button" class="text-btn" data-action="undo" data-id="' + done.entry + '" data-focus="' + focus + '">Undo</button>');
  const tick = UI.tick = '<svg class="tick" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 13.5l5.2 5.3L20 5.5" pathLength="1"/></svg>';

  const WHAT = { closes: 'closes', reply: 'reply due', send: 'to send', assessment: 'assessment due' };
  /* One entry: when, what, and the one thing to do about it. */
  function entry(h, opts) {
    opts = opts || {};
    const item = h.x, a = item.app, k = UI.kind[item.kind], id = h.id;
    const late = item.day < RC.state.today;
    /* The day or the time is always on top, and what happens then is under it. */
    const word = WHAT[item.kind] || k.word.toLowerCase();
    const top = opts.when || (late ? D.short(item.day) : item.time || (item.day === RC.state.today ? 'Today' : 'Tomorrow'));
    const sub = opts.when ? word + (item.time ? ' at ' + item.time : '') : late ? word + ', ' + D.relative(item.day) : item.time && opts.big ? UI.until(item) || word : word;
    const row = 'data-row data-key="' + a.key + '" data-href="' + UI.url(a) + '"';
    if (h.done) { const fresh = freshly(h); return '<li class="entry done' + (opts.big ? ' big' : '') + (fresh ? ' fresh' : '') + '" ' + row + '><div class="when">' + tick + '</div><div class="what"><h3><a href="' + UI.url(a) + '" data-rowfocus data-focus="e-' + id + '">' + esc(a.company) + '</a></h3><p class="meta">' + doneBit(h.done, 'do-' + id) + '</p></div></li>'; }
    const more = detail(item);
    return '<li class="entry kind-' + item.kind + (opts.big ? ' big' : '') + (opts.now ? ' is-next' : '') + (late ? ' late' : '') + '" ' + row + '>' +
      '<div class="when"><strong' + (opts.now ? ' class="stroke"' : '') + '>' + esc(top) + '</strong>' + (sub ? '<span>' + esc(sub) + '</span>' : '') + '</div>' +
      '<div class="what"><h3><a href="' + UI.url(a) + '" data-rowfocus data-focus="e-' + id + '">' + esc(a.company) + '</a></h3>' +
      '<p class="title">' + esc(item.kind === 'closes' ? a.title : item.title) + '</p>' + (more ? '<p class="meta">' + more + '</p>' : '') + '</div>' +
      '<div class="do">' + actions(item, opts.primary) + '</div></li>';
  }

  const group = (id, title, body, note) => '<section class="day-group" id="' + id + '" tabindex="-1" aria-label="' + esc(title) + '"><h2>' + title + (note ? ' <span class="muted">' + note + '</span>' : '') + '</h2>' + body + '</section>';
  const entries = (held, opts) => '<ol class="entries">' + held.map((h, i) => entry(h, opts(h, i))).join('') + '</ol>';

  function followList(held) {
    return '<ol class="follow">' + held.map((h) => {
      const { a, f } = h.x, row = h.id;
      if (h.done) { const fresh = freshly(h); return '<li class="done' + (fresh ? ' fresh' : '') + '" data-row data-key="' + a.key + '" data-href="' + UI.url(a) + '">' + tick + '<div><a href="' + UI.url(a) + '" data-rowfocus data-focus="f-' + a.key + '">' + esc(a.company) + '</a><span class="meta">' + doneBit(h.done, 'fu-' + a.key) + '</span></div></li>'; }
      return '<li data-row data-key="' + a.key + '" data-href="' + UI.url(a) + '"><div><a href="' + UI.url(a) + '" data-rowfocus data-focus="f-' + a.key + '">' + esc(a.company) + '</a>' +
        '<span class="meta">' + D.diff(RC.state.today, f.base) + ' days since ' + (a.followed_up === f.base ? 'you followed up' : a.status === 'Interviewing' ? 'the last step' : 'you applied') + '</span></div>' +
        '<div class="do">' + UI.btn('Followed up', 'followup', { key: a.key, row }, { kind: 'small', focus: 'fu-' + a.key, label: 'Followed up with ' + a.company }) + UI.followMenu(a, row) + '</div></li>';
    }).join('') + '</ol>';
  }

  /* The day in a sentence or two. Names first, numbers only when there are too many to name. */
  const jump = (to, html) => '<a href="#' + to + '" data-action="jump" data-to="' + to + '">' + html + '</a>';
  function sentence(todays, late, expired, follow, next, offers) {
    const out = [], timed = todays.filter((x) => x.time), rest = todays.filter((x) => !x.time);
    const list = (l) => l.length > 1 ? l.slice(0, -1).join(', ') + ' and ' + l[l.length - 1] : l[0];
    /* Only names and numbers are links. A name opens the job; a number goes to its place on this page. */
    const name = (x) => '<a href="' + UI.url(x.app) + '">' + esc(x.app.company) + '</a>';
    const bits = [];
    if (timed.length > 2) bits.push(jump('g-today', RC.count(timed.length, 'interview')) + ', the first at ' + timed[0].time);
    else if (timed.length) bits.push(list(timed.map((x) => name(x) + (RC.passed(x) ? ' was at ' : RC.underway(x) ? ' started at ' : ' at ') + x.time)));
    const closing = rest.filter((x) => x.kind === 'closes'), other = rest.filter((x) => x.kind !== 'closes' && !offers.includes(x));
    late = late.filter((x) => !offers.includes(x));
    if (closing.length) bits.push(closing.length > 2 ? jump('g-today', RC.count(closing.length, 'ad')[bits.length ? 'toLowerCase' : 'toString']()) + ' close today' : list(closing.map(name)) + (closing.length > 1 ? ' close today' : ' closes today'));
    if (other.length) bits.push(other.length > 1 ? jump('g-today', RC.count(other.length, 'other thing').toLowerCase()) + ' due' : name(other[0]) + ': ' + esc(other[0].title.charAt(0).toLowerCase() + other[0].title.slice(1)));
    const nextUp = next ? ' Next is ' + name(next) + ', ' + D.relative(next.day) + (next.time ? ' at ' + next.time : '') + '.' : '';
    if (bits.length && todays.every((x) => RC.passed(x))) out.push('Nothing else is booked today.' + nextUp);
    else if (bits.length) out.push(bits.join(bits.length > 2 ? '; ' : ', and ') + '.');
    else out.push('Nothing is booked today.' + nextUp);
    const won = RC.won(), open = won ? RC.stillOpen(won).length : 0;
    if (open) out.unshift('You accepted <a href="' + UI.url(won) + '">' + esc(won.company) + '</a>. ' + '<a href="' + UI.url(won) + '">' + RC.count(open, 'other application') + '</a>' + (open > 1 ? ' are' : ' is') + ' still open.');
    /* An offer with a reply due within a week is said here, whatever else the day holds. */
    const by = (x) => { const n = D.diff(x.day, RC.state.today); return n < 0 ? 'by ' + D.withDay(x.day) : n === 0 ? 'today' : n === 1 ? 'tomorrow' : 'by ' + (n < 7 ? D.long(x.day).split(' ')[0] : D.withDay(x.day)); };
    if (offers.length) out.push('<strong>' + (offers.length > 1 ? RC.count(offers.length, 'offer') + ' need your reply, the first ' : name(offers[0]) + (offers[0].day < RC.state.today ? ' needed your reply ' : ' needs your reply ')) + by(offers[0]) + '.</strong>');
    if (late.length === 1) out.push(late[0].kind === 'interview' ? 'You have not said how ' + name(late[0]) + ' went.' : name(late[0]) + ' was due ' + D.relative(late[0].day) + '.');
    else if (late.length) out.push(jump('g-late', RC.count(late.length, 'thing')) + ' are late.');
    else if (expired.length && !bits.length) out.push(jump('g-closed', RC.count(expired.length, 'ad')) + ' closed before you applied.');
    /* The follow-ups have their own list beside this. They are said here only on a day with little else to say. */
    if (follow.length && out.length < 2) out.push(jump('g-follow', RC.count(follow.length, 'follow-up')) + (follow.length > 1 ? ' are' : ' is') + ' due.');
    return out.join(' ').replace(/^((?:<a[^>]*>)?)([a-z])/, (m, tag, c) => tag + c.toUpperCase());
  }

  const FOLLOW = 5;
  RC.views.today = () => {
    const t = RC.state.today;
    if (!RC.state.apps.length) return RC.views.welcome();
    const agenda = RC.agenda(), follow = RC.followUps(), expired = RC.expired();
    const byId = (x) => x.a ? x.a.key + '-follow' : x.app ? idOf(x) : x.key + '-expired';
    const tomorrow = D.add(t, 1), horizon = D.add(t, 6);
    const on = (fn) => agenda.filter(fn);
    const todays = on((x) => x.day === t), late = on((x) => x.day < t), toms = on((x) => x.day === tomorrow), week = on((x) => x.day > tomorrow && x.day <= horizon), later = on((x) => x.day > horizon);
    const hToday = hold('today', todays, byId), hLate = hold('late', late, byId), hTom = hold('tom', toms, byId), hGone = hold('gone', expired, byId);
    const upcoming = todays.find((x) => !RC.passed(x) && x.time) || todays.find((x) => !RC.passed(x));
    const next = !todays.length ? agenda.find((x) => x.day > t) : null, after = agenda.find((x) => x.day > t);

    let html = '';
    if (hToday.length) html += group('g-today', 'Today', entries(hToday, (h) => ({ big: true, primary: !h.done, now: h.x === upcoming })));
    if (next) html += group('g-next', 'Next', '<ol class="entries">' + entry({ id: idOf(next), x: next }, { big: true, when: D.withDay(next.day), primary: true }) + '</ol>', D.relative(next.day));
    if (hLate.length) html += group('g-late', 'Late', entries(hLate, () => ({})));
    const restTom = hTom.filter((h) => h.x !== next);
    if (restTom.length) html += group('g-tomorrow', 'Tomorrow', entries(restTom, () => ({})), D.withDay(tomorrow));
    const byDay = {};
    week.filter((x) => x !== next).forEach((x) => { (byDay[x.day] = byDay[x.day] || []).push(x); });
    if (Object.keys(byDay).length) html += group('g-week', 'This week', Object.keys(byDay).map((d) => '<ol class="dated">' + byDay[d].map((x, i) => '<li data-row data-key="' + x.app.key + '" data-href="' + UI.url(x.app) + '"><div class="when"><strong' + (i ? ' class="sr"' : '') + '>' + D.weekday(d) + ' ' + D.dayNum(d) + '</strong><span>' + (x.time || UI.kind[x.kind].word) + '</span></div><div class="what"><a href="' + UI.url(x.app) + '" data-rowfocus data-focus="w-' + idOf(x) + '">' + esc(x.app.company) + '</a><span class="muted clip">' + esc(x.kind === 'closes' ? x.app.title : x.title) + '</span></div></li>').join('') + '</ol>').join(''), 'to ' + D.withDay(horizon));
    if (later.filter((x) => x !== next).length) html += '<p class="later"><a href="#/apps/all?sort=next">' + RC.count(later.length, 'more date') + ' after ' + D.withDay(horizon) + '</a></p>';
    if (hGone.length) html += '<details class="day-group gone" id="g-closed" tabindex="-1" data-keep="gone"' + (visit.goneOpen ? ' open' : '') + '><summary><span>Missed</span><span class="muted">' + RC.count(expired.length || hGone.length, 'ad') + ' closed before you applied</span></summary><ol class="entries">' + hGone.map((h) => {
      const a = h.x, row = h.id;
      if (h.done) { const fresh = freshly(h); return '<li class="entry done' + (fresh ? ' fresh' : '') + '" data-row data-key="' + a.key + '" data-href="' + UI.url(a) + '"><div class="when">' + tick + '</div><div class="what"><h3><a href="' + UI.url(a) + '" data-rowfocus>' + esc(a.company) + '</a></h3><p class="meta">' + doneBit(h.done, 'ds-' + row) + '</p></div></li>'; }
      return '<li class="entry late" data-row data-key="' + a.key + '" data-href="' + UI.url(a) + '"><div class="when"><strong>' + D.short(a.closes) + '</strong><span>' + D.relative(a.closes) + '</span></div><div class="what"><h3><a href="' + UI.url(a) + '" data-rowfocus data-focus="x-' + a.key + '">' + esc(a.company) + '</a></h3><p class="title">' + esc(a.title) + '</p></div><div class="do">' + UI.btn('Dismiss', 'dismiss', { key: a.key, row }, { focus: 'ds-' + row, label: 'Dismiss ' + a.company }) + UI.btn('Change date', 'edit', { key: a.key }, { kind: 'quiet', focus: 'cd-' + a.key, label: 'Change the closing date for ' + a.company }) + '</div></li>';
    }).join('') + '</ol></details>';
    const before = RC.state.doneToday.filter((x, i, l) => x.key && !l.slice(i + 1).some((y) => y.key === x.key) && !Object.values(visit.done).some((v) => v.key === x.key)).map(settle).filter(Boolean);
    if (before.length) html += group('g-done', 'Done today', '<ul class="done-list">' + before.map((x) => '<li>' + icon('check') + '<a href="' + UI.url(RC.app(x.key)) + '">' + esc(RC.app(x.key).company) + '</a><span class="muted">' + esc(x.text) + '</span></li>').join('') + '</ul>');

    const hFollow = hold('follow', follow, byId);
    const cut = hFollow.slice(0, FOLLOW);
    const ready = RC.state.apps.filter((a) => a.status === 'Draft' && RC.isReady(a) && !RC.over(a) && !(a.closes && a.closes <= t));
    const leads = RC.state.apps.filter((a) => a.status === 'Lead' && !RC.over(a));
    const soon = leads.filter((a) => a.closes && a.closes >= t && D.diff(a.closes, t) <= 7).length;
    const fresh = leads.filter(RC.isNew).length;
    const offers = agenda.filter((x) => x.kind === 'reply' && x.app.status === 'Offer' && UI.replyNow(x.app));
    const ahead = RC.offers().filter((a) => !a.next_step || a.next_step.at.slice(0, 10) !== t); // one due today already leads the page
    const won = RC.won(), openOnes = won ? RC.stillOpen(won) : [], unsent = won ? RC.unsentLeft(won) : [];
    const aside = '<aside class="beside" aria-label="When you have a moment">' +
      (ahead.length ? '<section id="g-offer"><h2>' + (ahead.length > 1 ? 'Offers' : 'Offer') + ' to answer</h2><ul class="follow">' + ahead.map((a) => { const day = a.next_step && a.next_step.at.slice(0, 10); return '<li data-row data-key="' + a.key + '" data-href="' + UI.url(a) + '"><div><a href="' + UI.url(a) + '" data-rowfocus data-focus="of-' + a.key + '">' + esc(a.company) + '</a><span class="meta">' + (day ? (day < t ? 'Reply was due ' : 'Reply by ') + D.withDay(day) + ', ' + D.relative(day) : 'No reply date recorded') + '</span></div><div class="do">' + (day ? UI.link('Compare', '#/compare', { kind: 'small', focus: 'oc-' + a.key, label: 'Compare ' + a.company + ' with the others' }) : UI.btn('Add reply date', 'replydate', { key: a.key }, { kind: 'small', focus: 'oc-' + a.key, label: 'Add the reply date for ' + a.company })) + '</div></li>'; }).join('') + '</ul></section>' : '') +
      (openOnes.length || unsent.length ? '<section id="g-open"><h2>Still open <span class="count">' + (openOnes.length + unsent.length) + '</span></h2><p>' + [openOnes.length ? RC.count(openOnes.length, 'application') + ' you sent' : '', unsent.length ? RC.count(unsent.length, 'other') [openOnes.length ? 'toLowerCase' : 'toString']() + ' you never sent' : ''].filter(Boolean).join(', and ') + '. Rolecall has stopped asking about them.</p>' + UI.btn('Close the search', 'close-search', {}, { focus: 'close-search' }) + '</section>' : '') +
      (won && !follow.length && !hFollow.length ? '' :
      '<section id="g-follow" tabindex="-1" aria-label="Follow-ups due"><h2>Follow-ups due' + (follow.length ? ' <span class="count">' + follow.length + '</span>' : '') + '</h2>' +
      (cut.length ? followList(cut) + (hFollow.length > FOLLOW ? '<p class="see-all"><a href="#/apps/waiting" data-focus="follow-all">See all ' + follow.length + ' in Waiting to hear</a></p>' : '') + (follow.length > 2 ? UI.btn('Go through them one by one', 'round', {}, { kind: 'small quiet', focus: 'round' }) : '') : '<p class="muted">None. One falls due ' + RC.state.followUpDays + ' days after you apply.</p>') + '</section>') +
      (ready.length ? '<section><h2>Ready to send</h2><ul class="plain">' + ready.slice(0, 5).map((a) => '<li><a href="' + UI.url(a) + '">' + esc(a.company) + '</a><span class="meta">' + (RC.needsLetter(a) ? 'Both files ready. ' : 'Resume ready. ') + (a.closes ? 'Closes ' + D.withDay(a.closes) : 'No closing date') + '</span></li>').join('') + '</ul></section>' : '') +
      (leads.length && leads.length < 4 ? '<section><h2>Leads to decide</h2><ul class="plain">' + leads.map((a) => '<li><a href="' + UI.url(a) + '">' + esc(a.company) + '</a><span class="meta">' + esc(a.title) + (a.closes ? '. Closes ' + D.withDay(a.closes) : '. No closing date') + '</span></li>').join('') + '</ul></section>' : leads.length ? '<section><h2>Leads to decide</h2><p><a href="#/leads">' + RC.count(leads.length, 'Lead') + '</a>' + (soon ? ', ' + soon + ' closing within a week' : '') + '.' + (fresh ? ' <a href="#/leads?sort=added">' + RC.count(fresh, 'is', 'are') + ' new since yesterday</a>.' : '') + '</p></section>' : '') +
      (RC.state.profile.contact.Name && RC.state.profile.contact.Email ? '' : '<section><h2>Before you send one</h2><p>Your name and email go on every resume.</p>' + UI.link('Add your details', '#/profile/contact', { kind: 'small', focus: 'add-details' }) + '</section>') +
      '</aside>';

    return {
      title: 'Today',
      html: '<div class="today"><header class="day-title"><h1>' + D.long(t) + '</h1><p class="day-line">' + sentence(todays, late, expired, follow, after, offers) + '</p></header>' +
        '<div class="today-body">' + (html ? '<div class="agenda">' + html + '</div>' : '<p class="muted no-dates">Nothing is dated. A closing date or an interview shows here.</p>') + aside + '</div></div>',
      after: (main) => { const d = main.querySelector('[data-keep=gone]'); if (d) d.addEventListener('toggle', () => { visit.goneOpen = d.open; }); }
    };
  };
  /* New to you: a job you typed in yourself is not. */
  RC.isNew = (a) => a.status === 'Lead' && a.source !== 'by hand' && a.added >= D.add(RC.state.today, -1);
})(window.RC);
