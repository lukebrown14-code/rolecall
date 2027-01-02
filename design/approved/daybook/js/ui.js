/* Shared interface pieces: status, buttons, menus, messages, dialogs, fields. */
(function (RC) {
  'use strict';
  const D = RC.date, esc = RC.esc, icon = RC.icon;
  const UI = RC.ui = {};
  RC.views = {};
  RC.actions = {};

  UI.stageClass = (status) => ({ Lead: 'lead', Shortlisted: 'prep', Draft: 'prep', Applied: 'sent', Interviewing: 'talk', Offer: 'offer', Accepted: 'offer', Rejected: 'closed', Withdrawn: 'closed', Dismissed: 'aside' })[status];
  UI.status = (a) => '<span class="st st-' + UI.stageClass(a.status) + '">' + esc(RC.isFiltered(a) ? 'Filtered' : a.status) + '</span>';
  UI.url = (a, sub) => '#/app/' + a.slug + (sub ? '/' + sub : '');

  /* Fit is a judgement in words. It is not a meter. */
  UI.fit = (a) => a.fit ? '<span class="fit fit-' + a.fit.toLowerCase() + '">' + a.fit + '</span>' : '<span class="muted">Not assessed</span>';

  UI.interestSelect = (a, compact) => '<select class="interest' + (compact ? ' compact' : '') + '" data-change="interest" data-key="' + a.key + '" data-focus="int-' + a.key + '" aria-label="Interest in ' + esc(a.company) + '">' +
    ['', 'High', 'Medium', 'Low'].map((v) => '<option value="' + v + '"' + ((a.interest || '') === v ? ' selected' : '') + '>' + (v || (!compact && a.predicted && !a.interest ? a.predicted.interest + ', suggested' : 'Not set')) + '</option>').join('') + '</select>' + (compact && a.predicted && !a.interest ? '<span class="sub-line suggested">' + esc(a.predicted.interest) + ' suggested</span>' : '');

  UI.when = (day, time) => D.withDay(day) + (time ? ', ' + time : '');

  /* The word says how firm a date is. Nothing else needs to. */
  UI.kind = {
    interview: { word: 'Interview', firm: true },
    assessment: { word: 'Assessment', firm: true },
    send: { word: 'Send' },
    reply: { word: 'Reply due' },
    closes: { word: 'Closes' },
    step: { word: 'Next step', own: true }
  };

  /* The first column of every list is the margin: a date on the left of the double line, the work on the right.
     The stroke marks one row at most: the soonest date, and only when it is today or tomorrow. */
  UI.dayWord = (day) => { const n = D.diff(day, RC.state.today); return n === 0 ? 'Today' : n === 1 ? 'Tomorrow' : day.slice(0, 4) === RC.state.today.slice(0, 4) ? D.withDay(day) : D.short(day); };
  UI.inDays = (day) => { const n = D.diff(day, RC.state.today); return n === 0 || n === 1 ? D.short(day) : D.relative(day); };
  UI.whenCell = (top, sub, opts) => { opts = opts || {}; return '<strong class="' + (opts.stroke ? 'stroke' : '') + (opts.late ? ' late' : '') + '">' + esc(top) + '</strong>' + (sub ? '<span class="sub-line">' + esc(sub) + '</span>' : ''); };
  UI.soonest = (list, dateOf) => {
    let best = null, key = '';
    list.forEach((a) => { const n = dateOf(a); if (n && D.diff(n.day, RC.state.today) >= 0 && D.diff(n.day, RC.state.today) < 2) { const k = n.day + (n.time || '99'); if (!best || k < key) { best = a; key = k; } } });
    return best && best.key;
  };

  UI.empty = (title, body, actions) => '<div class="empty"><h2>' + esc(title) + '</h2><p>' + body + '</p>' + (actions ? '<div class="row">' + actions + '</div>' : '') + '</div>';

  const dataAttrs = (data) => Object.keys(data || {}).map((k) => ' data-' + k + '="' + esc(data[k]) + '"').join('');
  UI.btn = (label, action, data, opts) => {
    opts = opts || {};
    return '<button type="button" class="btn ' + (opts.kind || '') + '" data-action="' + action + '"' + dataAttrs(data) +
      (opts.label ? ' aria-label="' + esc(opts.label) + '"' : '') + (opts.disabled ? ' disabled' : '') +
      (opts.focus ? ' data-focus="' + opts.focus + '"' : '') + '>' +
      (opts.icon ? icon(opts.icon) : '') + (label ? '<span>' + esc(label) + '</span>' : '') + '</button>';
  };
  UI.link = (label, href, opts) => {
    opts = opts || {};
    return '<a class="btn ' + (opts.kind || '') + '" href="' + href + '"' + (opts.label ? ' aria-label="' + esc(opts.label) + '"' : '') + (opts.focus ? ' data-focus="' + opts.focus + '"' : '') + '>' + (opts.icon ? icon(opts.icon) : '') + '<span>' + esc(label) + '</span></a>';
  };

  /* A menu of less common actions. items: [label, action, data] */
  UI.menu = (label, items, focus, opts) => {
    opts = opts || {};
    items = items.filter(Boolean);
    if (!items.length) return '';
    return '<details class="menu' + (opts.right === false ? '' : ' right') + '" data-menu><summary class="btn quiet ' + (opts.text ? '' : 'icon ') + (opts.kind || 'small') + '" aria-label="' + esc(label) + '" data-focus="' + focus + '">' + (opts.text ? '<span>' + esc(opts.text) + '</span>' + icon('chevron') : icon('dots')) + '</summary><ul class="menu-list">' +
      items.map(([l, action, data, kind]) => '<li><button type="button" class="' + (kind || '') + '" data-action="' + action + '"' + dataAttrs(data) + '>' + esc(l) + '</button></li>').join('') + '</ul></details>';
  };

  /* ---------- messages: one at a time, each with its way back ---------- */
  let timer = null;
  UI.clearToast = () => { clearTimeout(timer); const h = document.getElementById('toasts'); h.replaceChildren(); };
  UI.toast = (message, entry, opts) => {
    opts = opts || {};
    const host = document.getElementById('toasts');
    UI.clearToast();
    const el = document.createElement('div');
    el.className = 'toast' + (opts.error ? ' error' : '');
    if (opts.error) el.setAttribute('role', 'alert');
    el.innerHTML = icon(opts.error ? 'warn' : opts.busy ? 'clock' : 'check') + '<span>' + esc(message) + '</span>' +
      (opts.link ? '<a class="btn quiet" href="' + opts.link[1] + '">' + esc(opts.link[0]) + '</a>' : '') +
      (opts.act ? '<button type="button" class="btn quiet" id="toast-act">' + esc(opts.act[0]) + '</button>' : '') +
      (entry ? '<button type="button" class="btn quiet" data-action="undo" data-id="' + entry.id + '" data-focus="toast-undo">Undo</button>' : '') +
      '<button type="button" class="btn quiet icon" data-action="dismiss-toast" aria-label="Dismiss message">' + icon('x') + '</button>';
    host.appendChild(el);
    if (opts.act) el.querySelector('#toast-act').addEventListener('click', () => { UI.clearToast(); opts.act[1](); });
    const go = (ms) => { clearTimeout(timer); if (!opts.sticky) timer = setTimeout(UI.clearToast, ms); };
    go(opts.ms || 9000);
    el.addEventListener('mouseenter', () => clearTimeout(timer));
    el.addEventListener('focusin', () => clearTimeout(timer));
    el.addEventListener('mouseleave', () => go(4000));
    return el;
  };
  UI.say = (message) => { const l = document.getElementById('live'); l.textContent = ''; setTimeout(() => { l.textContent = message; }, 60); };

  /* ---------- finding: every word, in any order, from the start of a word. Accents are optional. ---------- */
  const plain = UI.plain = (s) => String(s || '').toLowerCase().replace(/[^\x00-\x7f]/g, (c) => c === 'ø' ? 'o' : c.normalize('NFD')[0]);
  UI.words = (q) => plain(q).split(/[\s,]+/).filter(Boolean);
  UI.wordAt = (text, w) => { let i = text.indexOf(w); while (i > 0 && /[\p{L}\p{N}]/u.test(text[i - 1])) i = text.indexOf(w, i + 1); return i; };
  UI.matches = (text, words) => { const t = plain(text); return words.every((w) => UI.wordAt(t, w) > -1); };
  UI.snippet = (text, words) => {
    const t = plain(text), at = words.map((w) => UI.wordAt(t, w)).filter((i) => i > -1);
    if (!at.length) return '';
    const start = Math.max(0, Math.min(...at) - 40), end = Math.min(text.length, start + 130);
    let out = '', i = start;
    while (i < end) {
      const w = words.find((x) => t.startsWith(x, i) && UI.wordAt(t.slice(Math.max(0, i - 1)), x) === (i ? 1 : 0));
      if (w) { out += '<mark>' + esc(text.slice(i, i + w.length)) + '</mark>'; i += w.length; } else { out += esc(text[i]); i++; }
    }
    return (start ? '…' : '') + out + (end < text.length ? '…' : '');
  };

  /* Every change ends here: it is drawn, then said once, with its Undo or its reason for failing.
     opts.row: on Today and Waiting to hear the change answers in its own row, so no message is needed. */
  UI.done = (entry, message, opts) => {
    opts = opts || {};
    message = message || entry.label + '.';
    const failed = RC.failedNow; RC.failedNow = null;
    if (entry.failed) {
      const open = document.querySelector('dialog.dialog');
      if (open && failed) { UI.saveFailed(open, entry.failed); return entry; }
      /* A page form keeps what was typed. Everything else is redrawn as it was. */
      if (!(document.activeElement && document.activeElement.closest('form[data-submit]'))) RC.render();
      if (entry.failed === 'readonly') UI.toast('Not saved. This Workspace is read-only.', null, { error: true, link: ['Folder settings', '#/settings/folders'] });
      else UI.toast('Not saved. The disk is full, and nothing changed.', null, { error: true, sticky: true, act: ['Try again', () => UI.done(entry.retry(), message, opts)] });
      return entry;
    }
    const where = RC.route(), home = !opts.row ? null : where.name === 'today' ? RC.today : where.path === 'apps/waiting' ? RC.waiting : null;
    if (home) home.finish(opts.row, opts.short || message, entry);
    if (RC.trouble === 'locked') {
      /* Until it is saved, nothing says that it is. */
      RC.trouble = null; RC.saving = String(entry.id);
      RC.render();
      UI.toast('Waiting to save. Your AI client is writing to the Workspace.', null, { busy: true, sticky: true });
      setTimeout(() => { RC.saving = null; RC.render(); if (home) { UI.clearToast(); UI.say(message); } else UI.toast(message, entry); }, 2600);
      return entry;
    }
    if (home) { RC.render(); UI.say(message); }
    else { RC.render(); UI.toast(message, entry, opts.toast); }
    return entry;
  };

  /* ---------- dialogs: the native element keeps focus inside. Typing is never thrown away in silence. ---------- */
  let spot = null; // where to return the keyboard; it survives one dialog leading to another
  const readForm = (form) => Array.from(form.querySelectorAll('input,select,textarea')).map((e) => e.type === 'checkbox' || e.type === 'radio' ? e.checked : e.value).join('\u0001');
  UI.dialog = ({ title, body, actions, onOpen, onSubmit, wide, kind }) => {
    UI.closeDialog(true);
    const from = document.activeElement;
    if (from && from !== document.body) spot = RC.placeOf(from);
    const dlg = document.createElement('dialog');
    dlg.className = 'dialog' + (wide ? ' wide' : '') + (kind ? ' ' + kind : '');
    dlg.setAttribute('aria-labelledby', 'dlg-title');
    dlg.innerHTML = '<form method="dialog" novalidate><header><h2 id="dlg-title">' + esc(title) + '</h2>' +
      '<button type="button" class="btn quiet icon" data-close aria-label="Close">' + icon('x') + '</button></header>' +
      '<div class="dialog-body">' + body + '</div><div class="save-failed" role="alert" tabindex="-1" hidden></div>' + (actions ? '<footer>' + actions + '</footer>' : '') +
      '<div class="discard" role="alertdialog" aria-label="Discard what you typed?" hidden><p><strong>Discard what you typed?</strong></p><button type="button" class="btn primary" data-keep>Keep editing</button><button type="button" class="btn danger" data-discard>Discard</button></div></form>';
    document.body.appendChild(dlg);
    const form = dlg.querySelector('form'), ask = dlg.querySelector('.discard');
    let clean = null, left = null;
    const leave = () => {
      if (clean !== null && readForm(form) !== clean && ask.hidden) { left = document.activeElement; ask.hidden = false; dlg.classList.add('asking'); dlg.querySelector('.dialog-body').inert = true; ask.querySelector('[data-keep]').focus(); return; }
      if (!ask.hidden) { keep(); return; }
      UI.closeDialog();
    };
    const keep = () => { ask.hidden = true; dlg.classList.remove('asking'); dlg.querySelector('.dialog-body').inert = false; if (left && left.isConnected) left.focus(); };
    dlg.querySelectorAll('[data-close]').forEach((b) => b.addEventListener('click', leave));
    dlg.querySelector('[data-keep]').addEventListener('click', keep);
    dlg.querySelector('[data-discard]').addEventListener('click', () => UI.closeDialog());
    form.addEventListener('submit', (e) => { e.preventDefault(); dlg.querySelector('.save-failed').hidden = true; if (onSubmit) onSubmit(form, e.submitter, dlg); });
    dlg.addEventListener('cancel', (e) => { e.preventDefault(); leave(); });
    dlg.addEventListener('close', () => {
      dlg.remove();
      if (RC.route().query.get('dialog')) RC.clearQuery();
      if (document.querySelector('dialog.dialog')) return;
      RC.backToPlace(spot); spot = null;
    });
    dlg.showModal();
    /* The first thing you can fill in, once the dialog has built itself. A field that is not showing cannot take the keyboard. */
    if (onOpen) onOpen(form, dlg);
    const showing = (s) => Array.from(dlg.querySelectorAll(s)).find((e) => e.getClientRects().length && !e.disabled);
    const first = showing('[autofocus]') || showing('.dialog-body input:not([type=hidden]),.dialog-body select,.dialog-body textarea') || showing('footer .primary');
    if (first) first.focus();
    clean = readForm(form); dlg.typed = () => readForm(form) !== clean;
    return dlg;
  };
  /* The form stays open with the reason inside it, so nothing typed is lost. Its own button tries again. */
  UI.saveFailed = (dlg, why) => {
    const box = dlg.querySelector('.save-failed');
    box.innerHTML = icon('warn') + '<p><strong>Not saved.</strong> ' + (why === 'readonly' ? 'This Workspace is read-only.' : 'The disk is full, and nothing changed. ' + (dlg.typed && dlg.typed() ? 'What you typed is still here. ' : '') + 'Free some space, then try again.') + '</p>';
    box.hidden = false; box.focus();
  };
  UI.closeDialog = (silent) => {
    const d = document.querySelector('dialog.dialog');
    if (!d || (RC.failedNow && !silent)) return false;
    if (silent) d.remove(); else d.close();
    return true;
  };

  /* A dialog about one job opens as its record does: the date that matters, the double line, the job. */
  UI.about = (a, top, sub) => { const m = top ? { top, sub } : RC.moment(a); return '<div class="about"><div class="when"><strong>' + esc(m.top) + '</strong><span>' + esc(m.sub) + '</span></div><div class="what"><strong>' + esc(a.company) + '</strong><span>' + esc(a.title) + '</span></div></div>'; };

  UI.confirm = (title, body, yes, onYes, danger) => UI.dialog({
    title, body: '<p>' + body + '</p>',
    actions: '<button type="button" class="btn" data-close autofocus>Cancel</button><button type="submit" class="btn ' + (danger ? 'danger solid' : 'primary') + '">' + esc(yes) + '</button>',
    onSubmit: () => { UI.closeDialog(); onYes(); }
  });

  /* Something wider than its window: it can be reached with the keyboard, it has a name, and its cut edges fade. */
  UI.sideways = (wrap, label, onCut) => {
    if (!wrap) return;
    const look = () => {
      const more = wrap.scrollWidth - wrap.clientWidth, on = more > 1;
      if (on) { wrap.tabIndex = 0; wrap.setAttribute('role', 'region'); wrap.setAttribute('aria-label', label); } else ['tabindex', 'role', 'aria-label'].forEach((n) => wrap.removeAttribute(n));
      wrap.classList.toggle('cut-left', on && wrap.scrollLeft > 1); wrap.classList.toggle('cut-right', on && wrap.scrollLeft < more - 1);
      if (onCut) onCut(wrap);
    };
    wrap.addEventListener('scroll', look); new ResizeObserver(look).observe(wrap); look();
  };

  UI.copy = (text, what) => {
    const done = () => UI.toast('Copied ' + what + '.');
    const fallback = () => {
      const at = document.activeElement, t = document.createElement('textarea'); t.value = text; document.body.appendChild(t); t.select();
      let ok = false; try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
      t.remove(); if (at) at.focus({ preventScroll: true });
      if (ok) done(); else UI.dialog({ title: 'Copy by hand', body: '<p>This window cannot reach the clipboard. Select the text and copy it.</p><textarea class="input mono" rows="5" readonly>' + esc(text) + '</textarea>' });
    };
    if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).then(done, fallback); else fallback();
  };

  /* A labelled form row. */
  UI.field = (label, control, opts) => {
    opts = opts || {};
    const id = opts.id;
    return '<div class="field' + (opts.span ? ' span' : '') + '"><label for="' + id + '">' + esc(label) + (opts.optional ? ' <span class="muted">optional</span>' : '') + '</label>' + control +
      (opts.hint ? '<p class="hint" id="' + id + '-hint">' + opts.hint + '</p>' : '') +
      '<p class="error-text" id="' + id + '-error" hidden></p></div>';
  };
  UI.fieldError = (form, id, message) => {
    const input = form.querySelector('#' + id), p = form.querySelector('#' + id + '-error');
    if (!input || !p) return;
    p.hidden = !message;
    p.innerHTML = message ? icon('warn') + '<span>' + esc(message) + '</span>' : '';
    if (message) { input.setAttribute('aria-invalid', 'true'); input.setAttribute('aria-describedby', id + '-error'); input.focus(); }
    else { input.removeAttribute('aria-invalid'); input.removeAttribute('aria-describedby'); }
  };
  UI.options = (list, selected) => list.map((o) => {
    const [v, l] = Array.isArray(o) ? o : [o, o];
    return '<option value="' + esc(v) + '"' + (String(selected || '') === String(v) ? ' selected' : '') + '>' + esc(l) + '</option>';
  }).join('');

  /* A radio group drawn as joined buttons. */
  UI.segmented = (name, legend, choices, value, attrs) => '<fieldset class="seg"><legend class="sr">' + esc(legend) + '</legend>' +
    choices.map((c) => {
      const [v, l] = Array.isArray(c) ? c : [c, c];
      return '<label><input type="radio" name="' + name + '" value="' + esc(v) + '"' + (v === value ? ' checked' : '') + ' ' + (attrs || '') + ' data-focus="' + name + '-' + esc(v) + '"><span>' + esc(l) + '</span></label>';
    }).join('') + '</fieldset>';

  /* line: one true sentence about the list, which changes when the list does. Nothing to say, nothing said. */
  UI.viewHead = (title, sub, actions, line) => '<header class="view-head"><div><h1>' + title + '</h1>' + (sub ? '<p class="sub">' + sub + '</p>' : '') + '</div>' + (actions ? '<div class="row">' + actions + '</div>' : '') + (line ? '<p class="list-line">' + line + '</p>' : '') + '</header>';

  UI.tabs = (label, items, current) => '<nav class="views" aria-label="' + esc(label) + '">' + items.map((i) =>
    '<a href="' + i.href + '"' + (i.id === current ? ' aria-current="page"' : '') + '>' + esc(i.label) + (i.count != null ? ' <span class="count">' + i.count + '</span>' : '') + '</a>').join('') + '</nav>';

  /* Tick rows, with a range: hold Shift on the second one. */
  /* Lists are read 20 at a time. Filters, sorting and counts still cover all of it. */
  UI.PAGE = 20;
  UI.pageOf = (st, n) => { const pages = Math.max(1, Math.ceil(n / UI.PAGE)); st.page = Math.min(Math.max(1, st.page || 1), pages); return { page: st.page, pages, from: (st.page - 1) * UI.PAGE, to: Math.min(n, st.page * UI.PAGE), n }; };
  UI.pages = (p, list) => {
    if (p.pages < 2) return '';
    const near = [1, p.pages, p.page - 1, p.page, p.page + 1].concat(p.page < 4 ? [2, 3, 4] : [], p.page > p.pages - 3 ? [p.pages - 1, p.pages - 2, p.pages - 3] : []);
    const nums = Array.from(new Set(near)).filter((x) => x > 0 && x <= p.pages).sort((a, b) => a - b);
    const go = (to, label, off) => '<button type="button" class="btn quiet small" data-action="page" data-list="' + list + '" data-to="' + to + '" data-focus="pg-' + label.toLowerCase() + '"' + (off ? ' aria-disabled="true" data-off' : '') + '>' + label + '</button>';
    return '<nav class="pages" aria-label="Pages"><span class="page-count">' + (p.from + 1) + ' to ' + p.to + ' of ' + p.n + '</span>' + go(p.page - 1, 'Previous', p.page === 1) +
      '<span class="page-nums">' + nums.map((x, i) => (i && x - nums[i - 1] > 1 ? '<span class="gap" aria-hidden="true">…</span>' : '') + '<button type="button" data-action="page" data-list="' + list + '" data-to="' + x + '" data-focus="pg-' + x + '" aria-label="Page ' + x + '"' + (x === p.page ? ' aria-current="page"' : '') + '>' + x + '</button>').join('') + '</span>' + go(p.page + 1, 'Next', p.page === p.pages) + '</nav>';
  };
  UI.pagers = {};
  RC.actions.page = (d) => {
    const st = UI.pagers[d.list](), to = Number(d.to);
    if (d.off !== undefined || to < 1) return;
    st.page = to; RC.render();
    document.querySelectorAll('#main, #main .table-wrap, #main .section-body').forEach((e) => { e.scrollTop = 0; });
    UI.say('Page ' + st.page + '.');
  };

  UI.pickRange = (set, last, key, shown, on, shift) => {
    const a = shown.indexOf(last), b = shown.indexOf(key);
    const keys = shift && a > -1 && b > -1 ? shown.slice(Math.min(a, b), Math.max(a, b) + 1) : [key];
    keys.forEach((k) => on ? set.add(k) : set.delete(k));
  };
})(window.RC);
