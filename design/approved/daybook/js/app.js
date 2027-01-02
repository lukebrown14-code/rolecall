/* Shell, routing, and keeping your place. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;

  const view = { theme: null, textSize: 100 };
  RC.prefs = view;

  RC.route = () => {
    const raw = location.hash.replace(/^#\/?/, '');
    let [path, query] = raw.split('?');
    /* One page about your AI, in Settings. Its old address in Profile still opens it. */
    if (path === 'profile/ai') path = 'settings/ai';
    const parts = path.split('/').filter(Boolean).map(decodeURIComponent);
    return { parts, name: parts[0] || 'today', query: new URLSearchParams(query || ''), path };
  };
  RC.go = (hash) => { if (location.hash === hash) RC.render(); else location.hash = hash; };
  /* Drop a ?dialog= from the address without adding a history step. */
  RC.clearQuery = () => {
    const r = RC.route();
    history.replaceState(null, '', location.pathname + location.search + '#/' + r.path);
  };

  const slugify = (s) => String(s).normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/ø/gi, 'o').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
  RC.assignSlugs = () => {
    const taken = {};
    RC.state.apps.forEach((a) => {
      if (a.slug) { taken[a.slug] = 1; return; }
      let base = slugify(a.company) || 'application', s = base, i = 2;
      while (taken[s]) s = base + '-' + i++;
      a.slug = s; taken[s] = 1;
    });
  };
  RC.bySlug = (slug) => RC.state.apps.find((a) => a.slug === slug);

  /* ---------- shell: a contents page, in words. "short" is used when the window is narrow. ---------- */
  const NAV = [
    { id: 'today', label: 'Today', href: '#/today' },
    { id: 'leads', label: 'Leads', href: '#/leads' },
    { id: 'preparing', label: 'Preparing', href: '#/apps/preparing' },
    { id: 'waiting', label: 'Waiting to hear', short: 'Waiting', href: '#/apps/waiting' },
    { id: 'talking', label: 'Interviews & offers', short: 'Interviews', href: '#/apps/talking' },
    { id: 'all', label: 'All applications', short: 'All', href: '#/apps/all' }
  ];
  const NAV2 = [
    { id: 'review', label: 'How it’s going', short: 'Going', href: '#/review' },
    { id: 'profile', label: 'Profile', href: '#/profile' },
    { id: 'settings', label: 'Settings', href: '#/settings' },
    { id: 'help', label: 'Help', href: '#/help' }
  ];

  function currentNav(r) {
    if (r.name === 'app') {
      const a = RC.bySlug(r.parts[1]);
      if (!a) return 'all';
      const g = RC.group(a);
      return g === 'closed' ? 'all' : g === 'dismissed' || g === 'filtered' ? 'leads' : g;
    }
    if (r.name === 'apps') return r.parts[1] === 'closed' ? 'all' : (r.parts[1] || 'all');
    if (r.name === 'compare') return 'talking';
    if (r.name === 'unreadable') return 'all';
    return r.name;
  }

  /* A task handed to an AI client, and where it has got to. The client works in its own window. */
  const PHASE = { working: ['is working on', '', 'working'], answer: ['needs your answer on', 'Go to its window.', 'needs an answer'], signin: ['needs you to sign in for', 'Go to its window.', 'needs a sign-in'], approval: ['needs your approval for', 'Go to its window.', 'needs approval'], finished: ['finished', '', 'finished'], interrupted: ['stopped during', 'Check the record before you start again.', 'stopped'] };
  const task = () => {
    const t = RC.state.handoff, a = t && RC.app(t.key); if (!a) return '';
    const p = PHASE[t.phase];
    const end = t.phase === 'working' ? '' : ' <button type="button" class="text-btn" data-action="task-clear" data-focus="task-clear">Clear</button>', name = '<a href="' + UI.url(a) + '">' + esc(a.company) + '</a>';
    return '<span class="long"><strong>' + esc(RC.state.client ? RC.state.client.name : 'Your AI client') + '</strong> ' + p[0] + ' “' + esc(t.label) + '” for ' + name + '.' + (p[1] ? ' ' + p[1] : '') + '</span><span class="short">AI: ' + p[2] + ', ' + name + '</span>' + end;
  };
  RC.setTask = (t) => { RC.state.handoff = t; const e = document.getElementById('task'); if (e) { e.hidden = !t; e.innerHTML = task(); } };
  RC.actions['task-clear'] = () => { RC.setTask(null); document.getElementById('main').focus({ preventScroll: true }); };

  function spine(r) {
    /* Nothing is open yet, so there is nowhere to go and nothing to count. */
    if (r.name === 'recovery' || r.name === 'state') return '<span class="brand">' + RC.mark() + '<span class="wordmark">Rolecall</span></span><div class="spine-foot"><p class="private">Stays on this computer.</p></div>';
    /* Only what is yours to act on carries a number. */
    const counts = {
      today: RC.agenda().filter((x) => x.day <= RC.state.today).length,
      leads: RC.state.apps.filter((a) => a.status === 'Lead').length
    };
    const what = { today: 'due today or late', leads: 'to decide' };
    const cur = currentNav(r);
    const item = (n) => '<li><a href="' + n.href + '"' + (n.id === cur ? ' aria-current="page"' : '') + ' data-focus="nav-' + n.id + '"><span class="long">' + esc(n.label) + '</span><span class="short">' + esc(n.short || n.label) + '</span>' +
      (n.id === 'settings' && RC.state.updates.found ? '<span class="nav-note">Update ready</span>' : '') + (counts[n.id] ? '<span class="nav-count" aria-label="' + counts[n.id] + ' ' + what[n.id] + '">' + counts[n.id] + '</span>' : '') + '</a></li>';
    const last = RC.state.undo.filter((e) => String(e.id) !== RC.saving).pop();
    const backup = RC.state.machine.lastBackup;
    return '<a class="brand" href="#/today" aria-label="Rolecall, go to Today">' + RC.mark() + '<span class="wordmark">Rolecall</span></a>' +
      '<div class="spine-actions">' +
      '<button type="button" class="btn add" data-action="add" data-focus="add" aria-label="Add a Lead">' + icon('plus') + '<span class="long">Add a Lead</span><span class="short">Add</span></button>' +
      '<a class="btn find" href="#/search" data-focus="find"' + (r.name === 'search' ? ' aria-current="page"' : '') + '>' + icon('search') + '<span>Search</span></a>' +
      '</div>' +
      '<ul class="nav">' + NAV.map(item).join('') + '</ul>' +
      '<ul class="nav nav-second">' + NAV2.map(item).join('') + '</ul>' +
      '<div class="spine-foot"><p class="task" id="task" role="status"' + (RC.state.handoff ? '' : ' hidden') + '>' + task() + '</p>' + (last ? '<button type="button" class="undo-last" data-action="undo" data-focus="undo-last" aria-label="Undo: ' + esc(last.label) + '">' + icon('undo') + '<span class="long">Undo: ' + esc(last.label) + '</span><span class="short">Undo</span></button>' : '') +
      '<p class="private">Stays on this computer. <a href="#/settings/backup">' + (backup ? 'Backed up today' : 'No backup yet') + '</a></p></div>';
  }

  /* ---------- keeping your place ----------
     RC.trail is the list or page a record was opened from: its name, its order, and where you were in it. */
  let lastPath = null, lastHash = null, lastTitle = '', lastKeys = [];
  RC.trail = null;
  RC.cameFrom = null;
  const place = (main) => ({ top: main.scrollTop, scrolls: Array.from(document.querySelectorAll('#main [data-scroll]')).map((e) => [e.getAttribute('data-scroll'), e.scrollTop, e.scrollLeft]) });
  const putBack = (main, p) => { main.scrollTop = p.top; p.scrolls.forEach(([k, t, l]) => { const e = main.querySelector('[data-scroll="' + k + '"]'); if (e) { e.scrollTop = t; e.scrollLeft = l; } }); };

  /* In a read-only Workspace, whatever would change a record is off. Reading, filtering, copying and printing still work. */
  const READS = /^(undo|dismiss-toast|jump|page|sort|find|print|copy|prompt|handoff|task-clear|open-ad|open-editor|download-both|download-word|view-doc|view-file|cv-download|versions|select-row|pick|pick-.*|show-low|lead-.*|reg-.*|search-.*|review-track|board-filter|board-check|compare-toggle|hide-answers|show-answer|client|theme|textsize|trouble|reload-files|export|retry|got-it|unread-reload|update-check|choose-folder|new-workspace|backup|backup-restore|copy-default|skip-q)$/;
  const lockWrites = (root) => {
    root.querySelectorAll('[data-action],[data-change]').forEach((e) => { if (!READS.test(e.dataset.action || e.dataset.change)) { if ('disabled' in e) e.disabled = true; else e.removeAttribute('data-action'); } });
    root.querySelectorAll('form[data-submit]').forEach((f) => { if (!READS.test(f.dataset.submit)) f.querySelectorAll('input,textarea,select,button').forEach((e) => { e.disabled = true; }); });
  };

  /* Where the keyboard was, and the nearest thing still there: the same control, then its row's Undo or name,
     then the row that took its place. Focus never falls to the top of the page. */
  RC.placeOf = (el) => {
    if (!el || !el.closest) return null;
    const row = el.closest('#main [data-row]');
    return { focus: el.getAttribute('data-focus'), row: row && row.dataset.key, at: row ? rowList().indexOf(row) : -1, in: el.closest('main') ? 'main' : '' };
  };
  RC.backToPlace = (p) => {
    const seen = (e) => e && e.getClientRects().length && !e.disabled;
    const all = (s) => Array.from(document.querySelectorAll(s)).filter(seen);
    const inRow = (r) => Array.from(r.querySelectorAll('[data-rowfocus]')).find(seen) || null;
    const rows = p && p.row ? rowList() : [], same = rows.filter((r) => r.dataset.key === p.row);
    const el = p && (p.focus && all('[data-focus="' + p.focus + '"]')[0] ||
      same.map((r) => Array.from(r.querySelectorAll('[data-action=undo]')).find(seen)).find(Boolean) || same.map(inRow).find(Boolean) ||
      (p.at > -1 && rows.length ? inRow(rows[Math.min(p.at, rows.length - 1)]) : null) ||
      (/^(rb|bulk)-/.test(p.focus || '') ? all('.table-wrap [data-rowfocus]')[0] : null));
    (el || document.getElementById('main')).focus({ preventScroll: true });
    return el;
  };

  let focusBefore = null;
  RC.render = function () {
    const r = RC.route();
    const main = document.getElementById('main'), nav = document.getElementById('spine');
    const samePath = lastPath === r.path;
    const active = document.activeElement;
    const focusKey = active && active.getAttribute && active.getAttribute('data-focus');
    const was = active && active !== document.body ? RC.placeOf(active) : null;
    const sel = active && active.selectionStart != null ? [active.selectionStart, active.selectionEnd] : null;
    const here = place(main);
    const fromName = lastPath === null ? null : (lastPath.split('/')[0] || 'today');

    if (!samePath && lastPath !== null) {
      RC.cameFrom = { href: lastHash, label: lastTitle, path: lastPath };
      if (r.name === 'app' && fromName !== 'app') RC.trail = { href: lastHash, path: lastPath, label: lastTitle, keys: lastKeys, place: here, focus: focusBefore };
      if (r.name === 'today' && RC.today) RC.today.arrive();
      if (RC.waiting) RC.waiting.arrive();
      UI.clearToast();
    }
    const returning = !samePath && RC.trail && RC.trail.path === r.path && fromName === 'app';

    RC.assignSlugs();
    /* The stroke is drawn only when it moves, never on a plain redraw. */
    nav.classList.toggle('moved', !samePath && !!document.body.dataset.booted);
    nav.innerHTML = spine(r);
    const fn = RC.views[r.name] || RC.views.missing;
    let out;
    try { out = fn(r); } catch (e) { console.error(e); out = RC.views.broke(e); }
    main.innerHTML = (RC.trouble === 'readonly' ? '<div class="band" role="status">' + icon('lock') + '<p><strong>This Workspace is read-only.</strong> You can read everything. The buttons that change something are off. <a href="#/settings/folders">Folder settings</a></p></div>' : '') + RC.ui.notices() + out.html;
    if (RC.trouble === 'readonly') lockWrites(main), lockWrites(nav);
    main.className = 'page page-' + r.name + (samePath ? '' : ' arrived') + (out.cls ? ' ' + out.cls : '');
    document.title = out.title + ' · Rolecall';
    lastKeys = out.keys || Array.from(main.querySelectorAll('[data-row]')).map((e) => e.dataset.key).filter((k, i, l) => k && l.indexOf(k) === i);

    if (samePath) putBack(main, here);
    else if (returning) putBack(main, RC.trail.place);
    else main.scrollTop = 0;

    const want = samePath ? focusKey : returning ? RC.trail.focus : focusKey;
    if (want) {
      const el = document.querySelector('[data-focus="' + want + '"]');
      if (el) { el.focus({ preventScroll: true }); if (samePath && sel && el.setSelectionRange && /text|search|^$/.test(el.type || '')) { try { el.setSelectionRange(sel[0], sel[1]); } catch (e) { /* not a text field */ } } }
      else if (samePath) RC.backToPlace(was);
      else if (returning) main.focus({ preventScroll: true });
    } else if (!samePath && document.body.dataset.booted && !document.querySelector('dialog[open]')) main.focus({ preventScroll: true });

    lastPath = r.path; lastHash = location.hash || '#/today'; lastTitle = out.back || out.title;
    if (out.after) out.after(main, !samePath);
    /* A menu the page has just opened again could not take the keyboard until now. */
    if (samePath && focusKey && !document.querySelector('dialog[open]')) { const el = main.querySelector('[data-focus="' + focusKey + '"]'); if (el && el !== document.activeElement && el.getClientRects().length) el.focus({ preventScroll: true }); }
    openFromQuery(r);
  };
  /* Remember what was focused when a link was followed, so Back can return to it. */
  document.addEventListener('focusin', (e) => { const k = e.target.getAttribute && e.target.closest('#main') && e.target.getAttribute('data-focus'); if (k) focusBefore = k; });

  function openFromQuery(r) {
    const d = r.query.get('dialog');
    if (!d || document.querySelector('dialog[open]')) return;
    const a = r.name === 'app' ? RC.bySlug(r.parts[1]) : r.query.get('app') ? RC.bySlug(r.query.get('app')) : null;
    const act = RC.actions[d];
    if (act) act({ key: a && a.key, to: r.query.get('to') || undefined, slot: r.query.get('slot') || undefined, fromAddress: true });
  }

  /* ---------- global actions ---------- */
  RC.actions.undo = (d) => {
    const e = RC.undo(d && d.id);
    if (!e) { UI.toast('Nothing to undo.'); return; }
    if (RC.today) RC.today.unfinish(e.id);
    if (RC.waiting) RC.waiting.unfinish(e.id);
    UI.clearToast();
    RC.render();
    UI.toast('Undone: ' + e.label.charAt(0).toLowerCase() + e.label.slice(1) + '.', null, { ms: 4000 });
  };
  RC.actions['dismiss-toast'] = UI.clearToast;
  RC.actions.jump = (d) => {
    const t = document.getElementById(d.to);
    if (!t) return;
    const quiet = matchMedia('(prefers-reduced-motion: reduce)').matches;
    t.scrollIntoView({ block: 'start', behavior: quiet ? 'auto' : 'smooth' });
    t.focus({ preventScroll: true });
  };
  RC.actions.trouble = (d) => {
    /* Some troubles belong to one later moment, not to every save. */
    if (d.kind === 'unread') { RC.state.unread = [{ file: 'applications/windrow/platform-engineer/meta.yml', line: 12, why: 'The date “2026-13-04” is not a real day.' }, { file: 'applications/corella-pay/backend/notes.md', line: 1, why: 'The file is not plain text.' }]; RC.go('#/apps/all'); return; }
    if (d.kind === 'updated') { RC.state.notices = ['backup', 'privacy']; RC.go('#/today'); return; }
    if (/^task-/.test(d.kind)) { const a = RC.state.apps.find((x) => x.status === 'Draft') || RC.state.apps[0]; if (a) RC.setTask({ key: a.key, label: 'Draft documents', phase: d.kind.slice(5) }); return; }
    if (d.kind === 'clash' || d.kind === 'nodownloads') { RC[d.kind === 'clash' ? 'clash' : 'noDownloads'] = true; UI.toast(d.kind === 'clash' ? 'Edit any application. Your save will meet a newer version.' : 'Download any files. The folder will be missing.'); return; }
    RC.trouble = d.kind;
    if (d.kind === 'readonly') RC.render();
    UI.toast({ full: 'The next save will fail.', locked: 'The next save will wait for your AI client.', readonly: 'The Workspace is now read-only.', '': 'Saving works again.' }[d.kind]);
    if (!d.kind) { RC.trouble = null; RC.render(); }
  };

  const closeMenus = (except) => document.querySelectorAll('details[data-menu][open]').forEach((m) => { if (m !== except) m.open = false; });
  /* A menu opens where there is room, and is never cut off by the list it belongs to. */
  function placeMenu(m) {
    const box = m.querySelector('.menu-list, fieldset'), by = m.querySelector('summary').getBoundingClientRect();
    Object.assign(box.style, { position: 'fixed', right: 'auto', left: '0px', top: '0px' });
    const b = box.getBoundingClientRect();
    const x = m.classList.contains('right') ? by.right - b.width : by.left, y = by.bottom + 4 + b.height > innerHeight - 8 && by.top - 4 - b.height > 8 ? by.top - 4 - b.height : by.bottom + 4;
    box.style.left = Math.max(8, Math.min(innerWidth - b.width - 8, x)) - b.left + 'px'; box.style.top = Math.max(8, y) - b.top + 'px';
  }
  /* The second click of a double-click never acts on the row that moved up into its place. */
  let lastAct = { t: 0, name: '' };
  const ONCE = ['followup', 'shortlist', 'dismiss', 'restore', 'sendwork', 'noreply', 'withdraw'];
  function onClick(e) {
    const inMenu = e.target.closest('details[data-menu]');
    closeMenus(inMenu);
    const el = e.target.closest('[data-action]');
    if (el) {
      const name = el.dataset.action;
      if (ONCE.includes(name) && e.detail > 0) {
        const now = performance.now();
        if (name === lastAct.name && now - lastAct.t < 500) { e.preventDefault(); return; }
        lastAct = { t: now, name };
      }
      if (inMenu && el.closest('.menu-list')) { inMenu.open = false; inMenu.querySelector('summary').focus({ preventScroll: true }); }
      if (el.tagName === 'INPUT' && el.type === 'checkbox') { RC.actions[name](el.dataset, el, e); return; }
      e.preventDefault();
      if (RC.actions[name]) RC.actions[name](el.dataset, el, e);
      return;
    }
    const row = e.target.closest('[data-href]');
    if (row && !e.target.closest('a,button,input,select,label,textarea,summary,details')) {
      if (String(window.getSelection())) return;
      const t = row.querySelector('[data-rowfocus]'); if (t) focusBefore = t.getAttribute('data-focus');
      RC.go(row.dataset.href);
    }
  }
  function onChange(e) {
    const el = e.target.closest('[data-change]');
    if (el && RC.actions[el.dataset.change]) RC.actions[el.dataset.change](el.dataset, el, e);
  }
  function onInput(e) {
    const el = e.target.closest('[data-input]');
    if (el && RC.actions[el.dataset.input]) RC.actions[el.dataset.input](el.dataset, el, e);
  }
  function onSubmit(e) {
    const f = e.target.closest('form[data-submit]');
    if (!f) return;
    e.preventDefault();
    RC.actions[f.dataset.submit](f.dataset, f, e);
  }

  /* ---------- keyboard: only what any desktop app does ----------
     Tab, Enter, Space, Escape. Arrows, Home and End inside a list. Ctrl or Cmd with F and Z. */
  const rowList = () => Array.from(document.querySelectorAll('#main [data-row]')).filter((r) => r.offsetParent !== null);
  function moveRow(e) {
    const row = document.activeElement.closest('[data-row]');
    if (!row) return;
    const rows = rowList().filter((r) => r.parentElement.closest('table,.follow,.agenda,.results') === row.parentElement.closest('table,.follow,.agenda,.results'));
    const i = rows.indexOf(row);
    const to = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: rows.length - 1 }[e.key];
    const next = rows[Math.max(0, Math.min(rows.length - 1, to))];
    e.preventDefault();
    if (!next || next === row) return;
    const key = document.activeElement.getAttribute('data-focus') || '';
    const same = next.querySelector('[data-focus^="' + key.split('-')[0] + '-"]');
    (same || next.querySelector('[data-rowfocus]') || next).focus({ preventScroll: true });
    next.scrollIntoView({ block: 'nearest' });
    if (next.dataset.select) RC.actions['select-row']({ key: next.dataset.select, stay: true });
  }
  function onKey(e) {
    const mod = e.ctrlKey || e.metaKey, t = e.target, k = e.key.toLowerCase();
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) && !(t.type === 'checkbox' || t.type === 'radio');
    if (document.querySelector('dialog[open]')) return;
    if (mod && k === 'f') {
      e.preventDefault();
      const f = document.querySelector('#main input[type=search]');
      if (f) { f.focus(); f.select(); } else RC.go('#/search');
      return;
    }
    if (mod && k === 'z' && !e.shiftKey && !typing) { e.preventDefault(); RC.actions.undo({}); return; }
    if (mod || e.altKey) return;
    if (e.key === 'Escape') {
      const open = document.querySelector('details[data-menu][open]');
      if (open) { open.open = false; open.querySelector('summary').focus(); return; }
      if (typing && t.type === 'search' && t.value) { t.value = ''; t.dispatchEvent(new Event('input', { bubbles: true })); }
      return;
    }
    const menu = document.activeElement.closest && document.activeElement.closest('details[data-menu][open]');
    if (menu && /^(ArrowDown|ArrowUp|Home|End)$/.test(e.key)) {
      const items = Array.from(menu.querySelectorAll('.menu-list button, fieldset input')), i = items.indexOf(document.activeElement);
      const to = { ArrowDown: i + 1, ArrowUp: i < 0 ? items.length - 1 : i - 1, Home: 0, End: items.length - 1 }[e.key];
      e.preventDefault(); if (items.length) items[(to + items.length) % items.length].focus();
      return;
    }
    if (!typing && /^(ArrowDown|ArrowUp|Home|End)$/.test(e.key) && document.activeElement.closest) moveRow(e);
  }

  RC.setTheme = (mode) => {
    view.theme = mode;
    const dark = mode === 'dark' || (mode === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches);
    document.documentElement.classList.toggle('dark', dark);
  };
  RC.setTextSize = (n) => { view.textSize = n; document.documentElement.style.fontSize = n === 100 ? '' : n + '%'; };

  RC.start = function () {
    const q = new URLSearchParams(location.search);
    RC.setTheme(q.get('theme') || 'system');
    RC.setTextSize(Number(q.get('text')) === 120 ? 120 : 100);
    RC.load(window.ROLECALL_SCENARIOS[RC.scenarioName]);
    /* Demonstration switches: a later time of day, no AI client, and a Workspace that will not save. */
    if (/^\d\d:\d\d$/.test(q.get('now') || '')) RC.state.now = RC.state.today + 'T' + q.get('now');
    if (q.get('client') === 'none') RC.state.client = null;
    if (['full', 'locked', 'readonly'].includes(q.get('save'))) RC.trouble = q.get('save');
    RC.assignSlugs();
    document.addEventListener('click', onClick);
    document.addEventListener('toggle', (e) => { if (e.target.matches && e.target.matches('details[data-menu]') && e.target.open) placeMenu(e.target); }, true);
    document.addEventListener('scroll', (e) => { if (!(e.target.closest && e.target.closest('.menu-list'))) closeMenus(); }, true);
    document.addEventListener('change', onChange);
    document.addEventListener('input', onInput);
    document.addEventListener('submit', onSubmit);
    document.addEventListener('keydown', onKey);
    window.addEventListener('hashchange', () => { UI.closeDialog(true); RC.render(); });
    if (!location.hash) history.replaceState(null, '', location.pathname + location.search + (RC.state.apps.length ? '#/today' : '#/welcome'));
    if (RC.today) RC.today.arrive();
    RC.render();
    document.body.dataset.booted = '1';
  };
})(window.RC);
