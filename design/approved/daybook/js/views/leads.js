/* Leads: decide. A full-width list, 20 to a page. Clicking a Lead opens a quick summary under it. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;
  const fresh = () => ({ q: '', track: '', fit: '', soon: false, sort: 'closes', picked: new Set(), last: null, shown: [] });
  const each = { decide: fresh(), dismissed: fresh(), filtered: fresh() };
  let st = each.decide; // each view keeps its own filters
  const TABS = [['decide', 'To decide'], ['dismissed', 'Dismissed'], ['filtered', 'Filtered']];

  const pool = (tab) => RC.state.apps.filter((a) => tab === 'decide' ? a.status === 'Lead' : RC.group(a) === tab);
  const weak = (a) => a.fit === 'Marginal' || a.fit === 'Poor' || a.interest === 'Low';

  function filtered(tab) {
    const t = RC.state.today;
    const q = UI.words(st.q);
    const list = pool(tab).filter((a) => (!q.length || UI.matches([a.company, a.title, a.location, a.about].join(' '), q)) &&
      (!st.track || a.track === st.track) &&
      (!st.fit || (st.fit === 'low' ? weak(a) : st.fit === 'none' ? !a.fit : a.fit === st.fit)) &&
      (!st.soon || (a.closes && a.closes >= t && D.diff(a.closes, t) <= 7)));
    const closeRank = (a) => !a.closes ? '2' : a.closes < t ? '3' + a.closes : '1' + a.closes;
    const sorts = {
      closes: (a, b) => closeRank(a).localeCompare(closeRank(b)),
      interest: (a, b) => (RC.INT_RANK[b.interest] || 0) - (RC.INT_RANK[a.interest] || 0),
      fit: (a, b) => (RC.FIT_RANK[b.fit] || 0) - (RC.FIT_RANK[a.fit] || 0),
      added: (a, b) => (b.added || '').localeCompare(a.added || ''),
      company: (a, b) => a.company.localeCompare(b.company)
    };
    return list.sort(sorts[st.sort]);
  }

  /* The date sits left of the margin: when it closes, or when it was put aside. */
  const whenCell = (a, tab, stroke) => {
    if (tab !== 'decide') return UI.whenCell(UI.dayWord(RC.statusDay(a)), D.relative(RC.statusDay(a)));
    if (!a.closes) return '<span class="muted">' + (a.closes_unclear ? 'Unclear' : 'No date') + '</span>';
    const n = D.diff(a.closes, RC.state.today);
    return UI.whenCell(UI.dayWord(a.closes), UI.inDays(a.closes), { late: n < 0, stroke });
  };
  const why = (a) => a.filter ? (RC.FILTER_REASONS[a.filter] || a.filter) : '';

  let dups = {};
  function row(a, tab, selected, stroke) {
    const decide = tab === 'decide';
    const title = '<button type="button" class="row-title" data-rowfocus data-action="select-row" data-key="' + a.key + '" data-focus="row-' + a.key + '" aria-expanded="' + selected + '" aria-controls="sum-' + a.slug + '" title="' + esc(a.company) + '">' + icon('chevron') + '<span>' + esc(a.company) + '</span></button>';
    return '<tr data-row data-select="' + a.key + '" data-key="' + a.key + '" class="' + (selected ? 'selected' : '') + (st.picked.has(a.key) ? ' picked' : '') + '" data-action="select-row">' +
      '<td class="c-check"><input type="checkbox" data-action="pick" data-key="' + a.key + '" data-focus="chk-' + a.key + '" aria-label="Select ' + esc(a.company) + '"' + (st.picked.has(a.key) ? ' checked' : '') + '></td>' +
      '<td class="when c-when">' + whenCell(a, tab, stroke) + '</td>' +
      '<th scope="row" class="c-role">' + title + '<span class="sub-line clip" title="' + esc(a.title) + '">' + (decide && RC.isNew(a) ? '<span class="new">New</span>' : '') + esc(a.title) + '</span>' +
      (dups[a.key] ? '<span class="sub-line dup">Same role as another, at ' + esc(dups[a.key].status) + '</span>' : '') +
      (decide && RC.ageLeft(a) ? '<span class="sub-line">Reaches your age limit in ' + RC.plural(RC.ageLeft(a), 'day') + '</span>' : '') +
      '<span class="folded sub-line">' + (tab === 'filtered' ? '<span class="f-why">' + esc(RC.filterWhy(a) || why(a)) + '</span>' : '') + (a.fit ? '<span class="f-fit">' + a.fit + ' fit</span>' : '') + (a.interest ? '<span class="f-int">' + a.interest + ' interest</span>' : '') + (RC.pay(a, true) ? '<span class="f-pay">' + esc(RC.pay(a, true)) + '</span>' : '') + '</span></th>' +
      (tab === 'filtered' ? '<td class="c-why">' + esc(why(a)) + (a.filter_note ? '<span class="sub-line">' + esc(RC.filterWhy(a)) + '</span>' : '') + '</td>' : '') +
      '<td class="c-fit">' + UI.fit(a) + '</td>' +
      '<td class="c-int">' + UI.interestSelect(a, true) + '</td>' +
      '<td class="c-pay">' + (RC.pay(a, true) ? esc(RC.pay(a, true)) : '<span class="muted">Not stated</span>') + '</td>' +
      '<td class="c-act"><span class="cell-actions">' + choices(a, tab, selected) + '</span></td></tr>' +
      (selected ? '<tr class="summary-row"><td colspan="8" id="sum-' + a.slug + '">' + summary(a) + '</td></tr>' : '');
  }

  RC.ui.gapList = (a) => a.gaps && a.gaps.length ? '<ul class="gaps">' + a.gaps.map((g) => '<li><strong>' + esc(g.name) + '</strong><span>' + esc(g.detail) + '</span></li>').join('') + '</ul>' : '<p class="muted">No gaps recorded.</p>';

  /* ---------- the quick summary: what the job is, how you fit, and what it does not say ---------- */
  const about = (a) => a.about || 'The ad does not describe the company.';
  const duties = (a) => { const m = String(a.documents.jd || '').split(/^## /m).find((s) => /^What you will do/i.test(s)); return m ? m.split('\n').filter((l) => /^- /.test(l)).map((l) => l.slice(2)) : []; };
  /* The choice stays in the row, open or closed, so it is always beside the name and never below the fold. */
  const choices = (a, tab, open) => tab === 'decide' ?
    UI.btn('Shortlist', 'shortlist', { key: a.key }, { kind: open ? 'small primary' : 'small', focus: 'sl-' + a.key, label: 'Shortlist ' + a.company }) + UI.btn('Dismiss', 'dismiss', { key: a.key }, { kind: 'quiet small', focus: 'ds-' + a.key, label: 'Dismiss ' + a.company })
    : UI.btn('Restore', 'restore', { key: a.key }, { kind: open ? 'small primary' : 'small', focus: 'rs-' + a.key, label: 'Restore ' + a.company });
  const facts = (a) => [a.location, a.arrangement, a.employment_type].filter(Boolean).join(', ') || 'Place not stated';
  const parts = (a) => {
    const d = duties(a), dup = dups[a.key];
    return {
      job: '<section><h3>The job</h3><p class="serif">' + esc(about(a)) + '</p>' + (d.length ? '<ul>' + d.slice(0, 3).map((x) => '<li>' + esc(x) + '</li>').join('') + '</ul>' : '<p class="muted">Only part of this ad was saved.</p>') + '</section>',
      fit: '<section><h3>' + (a.fit ? a.fit + ' fit' : 'Your fit') + '</h3>' + (a.fit_evidence ? '<p class="serif">' + esc(a.fit_evidence) + '</p>' : '<p class="muted">Not assessed yet.</p>') + (a.gaps && a.gaps.length ? '<h4>Gaps</h4>' + RC.ui.gapList(a) : '') + '</section>',
      facts: '<section><h3>Details</h3><dl class="facts"><div><dt>Where</dt><dd>' + esc(facts(a)) + '</dd></div><div><dt>Pay</dt><dd>' + (esc(RC.pay(a)) || 'Not stated') + '</dd></div><div><dt>Closes</dt><dd>' + (a.closes ? D.withDay(a.closes) + ', ' + D.relative(a.closes) : a.closes_unclear ? 'Unclear in the ad' : 'No date given') + '</dd></div><div><dt>Interest</dt><dd>' + UI.interestSelect(a, true).replace('data-focus="int-', 'data-focus="sint-') + '</dd></div><div><dt>Found</dt><dd>' + esc(RC.sourceName(a.source) || 'Not recorded') + (a.posted ? ', posted ' + D.short(a.posted) : '') + '</dd></div></dl>' + (dup ? '<p class="meta">May be the same role as <a href="' + UI.url(dup) + '">' + esc(dup.company) + ', at ' + esc(dup.status) + '</a>.</p>' : '') + '</section>'
    };
  };
  const full = (a) => UI.link('Read the whole ad', UI.url(a), { kind: 'quiet', focus: 'r-full', label: 'Read the whole ad from ' + a.company });
  function summary(a) {
    const p = parts(a);
    return '<div class="summary" role="region" aria-label="Summary of ' + esc(a.company) + '"><div class="summary-parts">' + p.job + p.fit + p.facts + '</div><div class="summary-do">' + full(a) + '</div></div>';
  }
  /* The summary spans the columns that are showing; narrow windows hide some. */
  const fitSummary = () => { const td = document.querySelector('.summary-row > td'); if (td) td.colSpan = Array.from(document.querySelectorAll('.leads thead th, .leads thead td')).filter((c) => c.offsetWidth).length; };
  window.addEventListener('resize', fitSummary);

  const lineOf = (tab, all) => {
    const t = RC.state.today; if (!all.length) return '';
    if (tab === 'dismissed') return 'You passed on these. Restore one and it goes back to be decided.';
    if (tab === 'filtered') return 'Your own rules set these aside. Restore one if a rule got it wrong.';
    const soon = all.filter((a) => a.closes && a.closes >= t && D.diff(a.closes, t) <= 7).sort((a, b) => a.closes.localeCompare(b.closes));
    return soon.length ? '<a href="' + UI.url(soon[0]) + '">' + esc(soon[0].company) + '</a> closes first, ' + (D.diff(soon[0].closes, t) < 2 ? D.relative(soon[0].closes) : 'on ' + D.withDay(soon[0].closes)) + '. ' + (soon.length > 1 ? RC.word(soon.length).replace(/^./, (c) => c.toUpperCase()) + ' close within a week.' : 'It is the only one closing within a week.') : 'None closes within a week.';
  };

  RC.views.leads = (r) => {
    const tab = each[r.parts[1]] ? r.parts[1] : 'decide';
    st = each[tab]; dups = RC.duplicates();
    const sort = r.query.get('sort'); if (sort) st.sort = sort;
    const list = filtered(tab);
    const soonest = tab === 'decide' ? UI.soonest(list, (a) => a.closes && { day: a.closes }) : null;
    const page = UI.pageOf(st, list.length), rows = list.slice(page.from, page.to);
    st.shown = rows.map((a) => a.key); st.every = list.map((a) => a.key);
    st.picked.forEach((k) => { if (!st.every.includes(k)) st.picked.delete(k); });
    const sel = r.query.get('sel') ? (RC.bySlug(r.query.get('sel')) || {}).key : RC.ui.leadSelected;
    const current = rows.find((a) => a.key === sel) || null;
    RC.ui.leadSelected = current && current.key;
    const all = pool(tab);
    const n = st.picked.size;
    const weakOnes = tab === 'decide' ? pool(tab).filter(weak) : [];
    const allPicked = rows.length && rows.every((a) => st.picked.has(a.key));
    const filtering = st.q || st.track || st.fit || st.soon;

    const counts = {}; TABS.forEach(([id]) => { counts[id] = pool(id).length; });
    let body;
    if (!all.length) {
      body = tab === 'decide' ?
        UI.empty('No Leads to decide', 'Add an ad you are looking at. If you use an AI client, the Leads it saves land here too.', UI.btn('Add a Lead', 'add', {}, { kind: 'primary', icon: 'plus' })) :
        UI.empty(tab === 'filtered' ? 'Nothing filtered' : 'Nothing dismissed', tab === 'filtered' ? 'Ads a search rule removes are listed here with the reason.' : 'Leads you dismiss are kept here, and can be restored.');
    } else {
      body = '<div class="toolbar"><div class="search-box wide">' + icon('search') + '<input type="search" aria-label="Filter Leads by company, title or place" placeholder="Filter by name or place" value="' + esc(st.q) + '" data-input="lead-q" data-focus="lead-q"></div>' +
        '<select aria-label="Track" data-change="lead-track" data-focus="lead-track">' + UI.options([['', 'All Tracks']].concat(RC.state.tracks.map((t) => [t.name, t.name])), st.track) + '</select>' +
        '<select aria-label="Fit" data-change="lead-fit" data-focus="lead-fit">' + UI.options([['', 'Any Fit'], 'Strong', 'Good', 'Marginal', 'Poor', ['none', 'Not assessed'], ['low', 'Low Fit or Interest']], st.fit) + '</select>' +
        '<select aria-label="Sort" data-change="lead-sort" data-focus="lead-sort">' + UI.options([['closes', 'Closing first'], ['interest', 'Most interest'], ['fit', 'Best fit'], ['added', 'Newest'], ['company', 'Company']], st.sort) + '</select>' +
        (tab === 'decide' ? '<label class="toggle-chip"><input type="checkbox" aria-label="Closing this week" data-change="lead-soon" data-focus="lead-soon"' + (st.soon ? ' checked' : '') + '><span>This week</span></label>' : '') +
        '<span class="count-line" role="status">' + (filtering ? list.length + ' of ' + all.length : list.length) + (all.length === 1 ? ' Lead' : ' Leads') + '</span></div>' +
        (list.length ? '<div class="table-wrap" data-scroll="leads"><table class="grid leads v-' + tab + '"><caption class="sr">' + (tab === 'decide' ? 'Leads to decide' : tab) + '</caption><thead><tr><th class="c-check"><input type="checkbox" data-action="pick-all" data-focus="chk-all" aria-label="' + (page.pages > 1 ? 'Tick the ' + rows.length + ' on this page' : 'Tick all ' + rows.length) + '"' + (allPicked ? ' checked' : '') + '></th><th scope="col" class="c-when">' + (tab === 'decide' ? 'Closes' : tab === 'filtered' ? 'Filtered' : 'Dismissed') + '</th><th scope="col" class="c-role">Role</th>' + (tab === 'filtered' ? '<th scope="col" class="c-why">Why</th>' : '') + '<th scope="col" class="c-fit">Fit</th><th scope="col" class="c-int">Interest</th><th scope="col" class="c-pay">Pay</th><th class="c-act"><span class="sr">Actions</span></th></tr></thead><tbody>' +
          rows.map((a) => row(a, tab, !!current && a.key === current.key, a.key === soonest)).join('') + '</tbody></table></div>'
          : UI.empty('No matches', 'No Lead fits these filters.', UI.btn('Clear filters', 'lead-clear', {}, {}))) +
        (!n && !filtering && !weakOnes.length && page.pages < 2 ? '' : '<div class="list-foot' + (n ? ' bulk' : '') + '" role="group" aria-label="Selection">' +
        (n ? '<strong>' + n + ' ticked</strong>' + (tab === 'decide' ? UI.btn('Dismiss ' + n, 'bulk', { to: 'Dismissed' }, { focus: 'bulk-d' }) + UI.btn('Shortlist ' + n, 'bulk', { to: 'Shortlisted' }, { focus: 'bulk-s' }) : UI.btn('Restore ' + n, 'bulk', { to: 'Lead' }, { focus: 'bulk-r' })) + (allPicked && n < list.length ? UI.btn('Tick all ' + list.length, 'pick-shown', {}, { kind: 'quiet', focus: 'pick-every' }) : '') + UI.btn('Clear', 'pick-none', {}, { kind: 'quiet', focus: 'bulk-c' })
          : (filtering ? UI.btn('Clear filters', 'lead-clear', {}, { kind: 'quiet small', focus: 'lead-clear' }) + (list.length ? UI.btn('Tick all ' + list.length, 'pick-shown', {}, { kind: 'small', focus: 'pick-shown' }) : '') : weakOnes.length ? UI.btn('Show the ' + weakOnes.length + ' with low Fit or Interest', 'show-low', {}, { kind: 'quiet small', focus: 'show-low' }) : '')) +
        UI.pages(page, 'lead') + '</div>');
    }

    return {
      title: tab === 'decide' ? 'Leads' : tab === 'dismissed' ? 'Dismissed' : 'Filtered',
      cls: 'fill',
      keys: st.every, after: fitSummary,
      html: UI.viewHead('Leads', '', UI.tabs('Lead views', TABS.map(([id, label]) => ({ id, label, count: counts[id], href: '#/leads' + (id === 'decide' ? '' : '/' + id) })), tab), lineOf(tab, all)) + body
    };
  };

  /* Keep the next one waiting after a decision. */
  RC.ui.advanceLead = (key) => {
    if (RC.route().name !== 'leads') return;
    const i = st.every.indexOf(key);
    if (i < 0) return;
    const next = st.every[i + 1] || st.every[i - 1];
    const wasFocused = document.activeElement && document.activeElement.closest('[data-key="' + key + '"], .summary');
    st.picked.delete(key);
    if (RC.ui.leadSelected === key) RC.ui.leadSelected = next;
    if (wasFocused && next) requestAnimationFrame(() => {
      const el = document.querySelector('[data-focus="row-' + next + '"]');
      if (el) el.focus();
    });
  };

  RC.actions['select-row'] = (d, el, e) => {
    if (RC.route().name !== 'leads') return;
    if (e && e.target.closest('input,select,.c-act,.c-check')) return;
    if (d.stay && !st.shown.includes(RC.ui.leadSelected)) return; // arrows only move a summary that is already open
    RC.ui.leadSelected = !d.stay && RC.ui.leadSelected === d.key ? null : d.key;
    const r = RC.route();
    if (r.query.get('sel')) RC.clearQuery();
    const keep = document.activeElement;
    RC.render();
    if (keep && keep.getAttribute && !keep.isConnected) {
      const again = document.querySelector('[data-focus="' + keep.getAttribute('data-focus') + '"]');
      if (again) again.focus({ preventScroll: true });
    }
    const open = document.querySelector('.summary-row'); if (open) { open.scrollIntoView({ block: 'nearest' }); open.previousElementSibling.scrollIntoView({ block: 'nearest' }); }
  };
  UI.pagers.lead = () => st;
  RC.actions.pick = (d, el, e) => {
    RC.ui.pickRange(st.picked, st.last, d.key, st.shown, el.checked, e && e.shiftKey);
    st.last = d.key;
    RC.render();
  };
  RC.actions['pick-all'] = (d, el) => { st.shown.forEach((k) => el.checked ? st.picked.add(k) : st.picked.delete(k)); RC.render(); };
  RC.actions['show-low'] = () => { st.fit = 'low'; st.q = st.track = ''; st.soon = false; RC.render(); const b = document.querySelector('[data-focus="pick-shown"]'); if (b) b.focus(); };
  RC.actions['pick-shown'] = () => { st.every.forEach((k) => st.picked.add(k)); RC.render(); const b = document.querySelector('[data-focus="bulk-d"], [data-focus="bulk-r"]'); if (b) b.focus(); };
  RC.actions['pick-none'] = () => { st.picked.clear(); RC.render(); };
  RC.actions.bulk = (d) => {
    const keys = Array.from(st.picked);
    if (!keys.length) return;
    const entry = RC.move(keys, d.to);
    if (entry.failed) { RC.ui.done(entry); return; }
    st.picked.clear();
    if (st.fit === 'low' && !pool('decide').some(weak)) st.fit = '';
    RC.render();
    // Leave the keyboard on the list so the next decision needs no hunting.
    const next = document.querySelector('#main [data-row].selected [data-rowfocus], #main [data-row] [data-rowfocus]');
    if (next) next.focus({ preventScroll: true });
    RC.ui.toast((d.to === 'Dismissed' ? 'Dismissed ' : d.to === 'Lead' ? 'Restored ' : 'Shortlisted ') + RC.plural(keys.length, 'Lead') + '.', entry);
  };
  RC.actions['lead-q'] = (d, el) => { st.q = el.value; st.page = 1; RC.render(); };
  RC.actions['lead-track'] = (d, el) => { st.track = el.value; st.page = 1; RC.render(); };
  RC.actions['lead-fit'] = (d, el) => { st.fit = el.value; st.page = 1; RC.render(); };
  RC.actions['lead-sort'] = (d, el) => { st.sort = el.value; st.page = 1; RC.clearQuery(); RC.render(); };
  RC.actions['lead-soon'] = (d, el) => { st.soon = el.checked; st.page = 1; RC.render(); };
  RC.actions['lead-clear'] = () => { st.q = st.track = st.fit = ''; st.soon = false; RC.render(); };

  /* Notes are Markdown. A new line is added under today's date; nothing is overwritten. */
  RC.ui.noteForm = (a) => '<form class="note-add" data-submit="note" data-key="' + a.key + '"><label class="sr" for="note-' + a.key + '">Add a note about ' + esc(a.company) + '</label><textarea id="note-' + a.key + '" class="input" rows="1" placeholder="Add a note" data-focus="note-' + a.key + '"></textarea><button type="submit" class="btn small">Add note</button></form>';
  RC.actions.note = (d, form) => {
    const a = RC.app(d.key), input = form.querySelector('textarea'), v = input.value.trim();
    if (!v) { input.focus(); RC.ui.toast('Type the note first.', null, { error: true }); return; }
    const entry = RC.change('Added a note on ' + a.company, () => {
      const before = a.documents.notes;
      a.documents.notes = (before ? before.replace(/\s*$/, '\n') : '# Notes\n\n') + '- ' + D.short(RC.state.today) + ': ' + v.replace(/\n+/g, ' ') + '\n';
      return () => { a.documents.notes = before; };
    });
    if (!entry.failed) input.value = '';
    RC.ui.done(entry, 'Note added.');
  };
})(window.RC);
