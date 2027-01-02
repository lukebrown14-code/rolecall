/* Workflows that open from anywhere: add, applied, move, edit, dates, follow-up, documents. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date, A = RC.actions;
  const today = () => RC.state.today;
  /* A saved day, shown the way it can be typed back. */
  const asWords = UI.asWords = (iso) => (iso ? D.dayNum(iso) + ' ' + D.month(iso) + ' ' + iso.slice(0, 4) : '');
  const primary = (label) => '<button type="submit" class="btn primary">' + esc(label) + '</button>';
  const cancel = '<button type="button" class="btn" data-close>Cancel</button>';

  /* Show what plain words resolve to, before anything is saved. */
  function echoDate(form, id, past) {
    const input = form.querySelector('#' + id), out = form.querySelector('#' + id + '-echo');
    const run = () => {
      const v = input.value.trim();
      const d = D.fromWords(v, today(), past);
      out.className = 'echo' + (v && !d ? ' bad' : '');
      out.textContent = !v ? '' : d ? D.long(d) + ', ' + D.relative(d) + '.' : past ? 'Not a date yet. Try “yesterday”, “tue” or “8 dec”.' : 'Not a date yet. Try “friday”, “+7d” or “30 nov”.';
      const other = d && !past && D.otherReading(v, today());
      if (other) {
        const b = document.createElement('button');
        b.type = 'button'; b.className = 'text-btn'; b.textContent = 'Or this ' + D.long(other) + '?';
        b.addEventListener('click', () => { input.value = asWords(other); input.dispatchEvent(new Event('input')); input.focus(); });
        out.append(' ', b);
      }
      if (input.getAttribute('aria-invalid')) UI.fieldError(form, id, '');
      return d;
    };
    input.addEventListener('input', run);
    run();
    return run;
  }
  UI.echoDate = echoDate;
  const dateInput = UI.dateInput = (id, value, ph) => '<input class="input" id="' + id + '" autocomplete="off" value="' + esc(value || '') + '" placeholder="' + (ph || 'friday, or 18 dec') + '"><p class="echo" id="' + id + '-echo" aria-live="polite"></p>';
  const text = (id, value, ph, extra) => '<input class="input" id="' + id + '" value="' + esc(value || '') + '" placeholder="' + esc(ph || '') + '" autocomplete="off" ' + (extra || '') + '>';
  const select = (id, list, value) => '<select class="input" id="' + id + '">' + UI.options(list, value) + '</select>';
  const val = (f, id) => (f.querySelector('#' + id) || { value: '' }).value.trim();
  const trackNames = () => RC.state.tracks.map((t) => t.name);

  /* ---------- add a Lead ----------
     One typed line is read into the boxes, so it can be checked before it is saved:
     "Backend Engineer at Curlew Bay, closes next friday, https://…" or "Curlew Bay, Backend Engineer". */
  UI.readLine = (line) => {
    const out = {}, rest = [];
    const url = String(line).match(/https?:\/\/\S+\.\S+/);
    if (url) { out.url = url[0].replace(/[,;]+$/, ''); line = line.replace(url[0], ' '); }
    line.split(/[,;]/).map((x) => x.trim()).filter(Boolean).forEach((x) => {
      const c = x.match(/^clos(?:es|ing)(?: on)? (.+)$/i);
      if (c || (!out.closes && D.fromWords(x, today()))) out.closes = c ? c[1] : x; else rest.push(x);
    });
    const at = (rest[0] || '').match(/^(.+?) (?:at|@) (.+)$/i);
    if (at) { out.title = at[1]; out.company = at[2]; } else { out.company = rest[0]; out.title = rest[1]; }
    return out;
  };
  A.add = (d) => {
    const tracks = trackNames();
    let link = null;
    UI.dialog({
      title: 'Add a Lead',
      body: '<div class="grid2">' +
        '<div class="field span one-line"><label for="f-line">In one line, or a link to the ad <span class="muted">optional</span></label><div class="joined">' + text('f-line', '', 'Backend Engineer at Curlew Bay, closes next friday') + '<button type="button" class="btn" id="f-fetch" hidden>Fetch the ad</button></div><p class="echo" id="f-line-echo" role="status">Or fill in the boxes. Company and title are enough.</p></div>' +
        UI.field('Company', text('f-company', '', 'Who is hiring', 'required'), { id: 'f-company' }) +
        UI.field('Title', text('f-title', '', 'The job title', 'required'), { id: 'f-title' }) +
        '<div class="span notice warn" id="f-dup" hidden></div>' +
        UI.field('Closes', dateInput('f-closes', ''), { id: 'f-closes', optional: true }) +
        UI.field('Track', tracks.length ? select('f-track', tracks, tracks[0]) : text('f-track', '', 'Backend'), { id: 'f-track', hint: tracks.length ? '' : 'A Track groups similar roles. Name your first one, or leave it as General.' }) +
        '<details class="span more"><summary>More details: place, work arrangement, Fit, Interest, cover letter, ad text</summary><div class="grid2">' +
        UI.field('Location', text('f-location', '', 'Melbourne, VIC'), { id: 'f-location', optional: true }) +
        UI.field('Work arrangement', select('f-arr', [['', 'Not recorded'], ['on-site', 'On-site'], ['hybrid', 'Hybrid'], ['remote', 'Remote']], ''), { id: 'f-arr' }) +
        UI.field('Fit', select('f-fit', [['', 'Not assessed'], 'Strong', 'Good', 'Marginal', 'Poor'], ''), { id: 'f-fit' }) +
        UI.field('Interest', select('f-int', [['', 'Not set'], 'High', 'Medium', 'Low'], ''), { id: 'f-int' }) +
        UI.field('Cover letter', select('f-cover', [['', 'Unclear'], ['required', 'Required'], ['requested', 'Requested'], ['omitted', 'Not needed (resume only)']], ''), { id: 'f-cover' }) +
        UI.field('The ad', '<textarea class="input" id="f-jd" rows="4" placeholder="Paste the text. Ads get taken down."></textarea>', { id: 'f-jd', optional: true, span: true }) +
        '</div></details></div>',
      actions: cancel + primary('Add Lead'),
      wide: true,
      onOpen: (form) => {
        echoDate(form, 'f-closes');
        const dup = () => {
          const hit = RC.duplicateOf(val(form, 'f-company'), val(form, 'f-title'));
          const box = form.querySelector('#f-dup');
          box.hidden = !hit;
          if (hit) box.innerHTML = icon('warn') + '<p>This looks like <a href="' + UI.url(hit) + '" data-close-link>' + esc(hit.company) + ', ' + esc(hit.title) + '</a> (' + esc(hit.status) + '). <label class="check"><input type="checkbox" id="f-different"> It is a different role</label></p>';
          const link = box.querySelector('[data-close-link]');
          if (link) link.addEventListener('click', () => UI.closeDialog(true));
        };
        form.querySelector('#f-company').addEventListener('input', dup);
        form.querySelector('#f-title').addEventListener('input', dup);
        const fetchBtn = form.querySelector('#f-fetch'), line = form.querySelector('#f-line'), mine = new Set();
        ['f-company', 'f-title', 'f-closes'].forEach((id) => form.querySelector('#' + id).addEventListener('input', (e) => { if (e.isTrusted) mine.add(id); }));
        line.addEventListener('input', () => {
          const x = UI.readLine(line.value), out = form.querySelector('#f-line-echo');
          fetchBtn.hidden = !x.url; link = x.url || link;
          [['f-company', x.company], ['f-title', x.title], ['f-closes', x.closes]].forEach(([id, v]) => { if (mine.has(id)) return; const e = form.querySelector('#' + id); e.value = v || ''; e.dispatchEvent(new Event('input')); });
          out.className = 'echo';
          out.textContent = !line.value.trim() ? 'Or fill in the boxes. Company and title are enough.' : x.company && x.title ? 'Read as the ' + x.title + ' role at ' + x.company + '. Check the boxes below.' : x.url && !x.company ? 'A link. Fetch the ad, or type the company and title.' : 'Now the ' + (x.company ? 'title' : 'company') + ': “Backend Engineer at Curlew Bay”.';
        });
        fetchBtn.addEventListener('click', () => {
          const out = form.querySelector('#f-line-echo');
          const url = UI.readLine(line.value).url || '';
          if (!/^https?:\/\/\S+\.\S+/.test(url)) { out.className = 'echo bad'; out.textContent = 'Paste a full link that starts with https://'; return; }
          out.className = 'echo'; out.innerHTML = '<span class="spinner" aria-hidden="true"></span>Reading the page…';
          fetchBtn.disabled = true;
          setTimeout(() => {
            fetchBtn.disabled = false;
            out.className = 'echo bad';
            out.textContent = 'Couldn’t read that page. The link is kept; type the company and title below.';
            form.querySelector('#f-company').focus();
          }, 1400);
        });
      },
      onSubmit: (form) => {
        const company = val(form, 'f-company'), title = val(form, 'f-title'), closesText = val(form, 'f-closes');
        UI.fieldError(form, 'f-company', ''); UI.fieldError(form, 'f-title', ''); UI.fieldError(form, 'f-closes', '');
        if (!title) UI.fieldError(form, 'f-title', 'Add the job title.');
        if (!company) UI.fieldError(form, 'f-company', 'Add the company name.');
        if (!company || !title) return null;
        const closes = closesText ? D.fromWords(closesText, today()) : null;
        if (closesText && !closes) return UI.fieldError(form, 'f-closes', '“' + closesText + '” is not a date. Try “friday” or “18 dec”.');
        const dup = RC.duplicateOf(company, title);
        const diff = form.querySelector('#f-different');
        if (dup && !(diff && diff.checked)) { form.querySelector('#f-dup').hidden = false; if (diff) diff.focus(); return null; }
        const { app, entry } = RC.addApplication({ company, title, closes, track: val(form, 'f-track') || 'General', url: link, fit: val(form, 'f-fit') || null, documents: val(form, 'f-jd') ? { jd: val(form, 'f-jd') } : {}, location: val(form, 'f-location') || null, arrangement: val(form, 'f-arr') || null, interest: val(form, 'f-int') || null, cover_letter_requirement: val(form, 'f-cover') || null });
        if (entry.failed) return UI.done(entry);
        /* The first Track is made with the first job, and goes with it if you undo. */
        if (!tracks.length) { const inner = entry.undo, t = { name: app.track, searching: true, roles: [], positioning: null }; RC.state.tracks.push(t); entry.undo = () => { inner(); RC.state.tracks = RC.state.tracks.filter((x) => x !== t); }; }
        RC.assignSlugs();
        UI.closeDialog();
        const r = RC.route();
        if (r.name === 'welcome') { RC.go('#/today'); RC.render(); }
        else if (r.name === 'leads') { RC.ui.leadSelected = app.key; RC.render(); }
        else RC.render();
        UI.toast('Added ' + app.company + (closes ? '. It closes ' + D.withDay(closes) + '.' : '. No closing date yet.'), entry, { link: ['Open it', UI.url(app)] });
        return null;
      }
    });
  };

  /* ---------- record as applied ---------- */
  A.applied = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const slots = ['resume', 'cover'].filter((s) => s === 'resume' || RC.needsLetter(a) || RC.docState(a, s) !== 'missing');
    const files = slots.map((s) => {
      const state = RC.docState(a, s), label = s === 'resume' ? 'Resume' : 'Cover letter';
      if (state === 'built' || state === 'attached') {
        const src = a.documents[s === 'resume' ? 'resume' : 'cover_letter'];
        return '<li class="sent-file">' + icon('file') + '<div><strong>' + label + '</strong><span class="filename">' + esc(RC.fileName(a, s)) + '</span>' +
          (src && state === 'built' ? '<details><summary>Read it</summary><div class="doc-preview prose">' + RC.md(src) + '</div></details>' : '') + '</div><span class="tag ok">' + (state === 'attached' ? 'Your file' : 'PDF') + '</span></li>';
      }
      return '<li class="sent-file missing">' + icon('warn') + '<div><strong>' + label + '</strong><span class="muted">' + (state === 'written' ? 'Written, but no PDF. Nothing is kept for this one.' : 'No file. Nothing is kept for this one.') + '</span></div></li>';
    }).join('');
    UI.dialog({
      title: 'Record that you applied to ' + a.company,
      body: UI.about(a) + '<p class="lead-in">Rolecall sends nothing: record this once you have sent it yourself.</p>' +
        (files.includes('missing') ? '<p class="notice">' + icon('info') + '<span>You can record this without a saved file. The record will say that no copy was kept.</span></p>' : '') + '<h3>Kept as the copy you sent</h3><ul class="sent-files">' + files + '</ul>' +
        '<div class="grid2">' + UI.field('Sent on', dateInput('f-day', 'today', 'yesterday, tue or 8 dec'), { id: 'f-day' }) + UI.field('Employer’s application ID', text('f-empid', ''), { id: 'f-empid', optional: true }) + '</div>',
      actions: cancel + '<button type="submit" class="btn primary" autofocus>Record as applied</button>',
      wide: true,
      onOpen: (form) => { echoDate(form, 'f-day', true); },
      onSubmit: (form) => {
        const day = D.fromWords(val(form, 'f-day'), today(), true);
        if (!day) return UI.fieldError(form, 'f-day', 'Say when you sent it, such as “yesterday”, “tue” or “8 dec”.');
        if (day > today()) return UI.fieldError(form, 'f-day', 'That day is in the future. Record it after you send.');
        const entry = RC.move([a.key], 'Applied', { day: day === today() ? undefined : day, employerId: val(form, 'f-empid') });
        UI.closeDialog();
        const due = D.withDay(D.add(day, RC.state.followUpDays));
        UI.done(entry, 'Recorded: you applied to ' + a.company + '. Follow up from ' + due + '.', { row: d.row || a.key + '-closes', short: 'Applied. Follow up from ' + due + '.', toast: { link: ['What you sent', UI.url(a)] } });
        return null;
      }
    });
  };

  /* ---------- change the Status ---------- */
  const MOVES = {
    Lead: ['Shortlisted', 'Draft', 'Applied', 'Dismissed'],
    Shortlisted: ['Draft', 'Applied', 'Lead', 'Dismissed'],
    Draft: ['Applied', 'Shortlisted', 'Dismissed'],
    Applied: ['Interviewing', 'Offer', 'Rejected', 'Withdrawn'],
    Interviewing: ['Offer', 'Rejected', 'Withdrawn', 'Applied'],
    Offer: ['Accepted', 'Withdrawn', 'Rejected', 'Interviewing'],
    Accepted: ['Withdrawn', 'Offer'],
    Rejected: ['Interviewing', 'Applied'],
    Withdrawn: ['Applied', 'Interviewing'],
    Dismissed: ['Lead']
  };
  const MEANS = {
    Lead: 'Worth a look; not decided', Shortlisted: 'You mean to apply', Draft: 'Preparing documents', Applied: 'You sent it',
    Interviewing: 'They asked to talk', Offer: 'They made an offer', Accepted: 'You said yes', Rejected: 'They said no, or never replied',
    Withdrawn: 'You pulled out', Dismissed: 'Not pursuing; kept and restorable'
  };
  /* What a new Status needs to know, asked in the same place. */
  const MORE = {
    Interviewing: () => '<h3>When do you talk? <span class="muted">optional</span></h3><div class="grid2">' + UI.field('Day', dateInput('m-day', '', 'tuesday'), { id: 'm-day' }) + UI.field('Time', text('m-time', '', '10:00'), { id: 'm-time' }) + UI.field('What it is', text('m-what', '', 'Phone screen'), { id: 'm-what' }) + UI.field('Place or link', text('m-place', ''), { id: 'm-place' }) + '</div>',
    Offer: () => '<h3>The offer <span class="muted">optional</span></h3><div class="grid2">' + UI.field('Reply by', dateInput('m-day', '', 'monday'), { id: 'm-day', hint: 'Leave it empty if they gave no date.' }) + UI.field('Offered pay, a year', text('m-pay', '', '172,000', 'inputmode="numeric"'), { id: 'm-pay' }) + '</div>',
    ended: () => '<div class="grid2">' + UI.field('Why did it end?', select('f-reason', [['', 'Not recorded']].concat(Object.entries(RC.CLOSE_REASONS)), ''), { id: 'f-reason', optional: true, span: true }) + '<div class="span" id="f-own-wrap" hidden>' + UI.field('The reason, in your own words', text('f-own', ''), { id: 'f-own' }) + '</div>' + UI.field('A note for later', '<textarea class="input" id="f-note" rows="3" placeholder="What happened, in your words"></textarea>', { id: 'f-note', optional: true, span: true }) + '</div>'
  };
  const ends = (s) => s === 'Rejected' || s === 'Withdrawn';
  const REPLY = { Accepted: 'You said yes', Withdrawn: 'You said no' };
  /* "Other" alone says nothing, so it asks for your words. They are kept as the reason. */
  const ownReason = (form) => { const s = form.querySelector('#f-reason'), w = form.querySelector('#f-own-wrap'); if (s && w) { const sync = () => { w.hidden = s.value !== 'other'; }; s.addEventListener('change', sync); sync(); } };
  const reasonOf = (form) => (val(form, 'f-reason') === 'other' && val(form, 'f-own')) || val(form, 'f-reason') || null;
  const choicesHtml = (list, to, means, rest) => '<fieldset class="choices"><legend class="sr">New Status</legend>' + list.map((s, i) => choice(s, i, to, means)).join('') + (rest && rest.length ? '<details class="more"><summary>Another Status</summary><div class="choices">' + rest.map((s) => choice(s, 1, to, means)).join('') + '</div></details>' : '') + '</fieldset><p class="error-text" id="status-error" hidden></p>';
  const choice = (s, i, to, means) => '<label><input type="radio" name="status" value="' + s + '"' + (s === to ? ' checked autofocus' : !to && i === 0 ? ' autofocus' : '') + '><span><strong>' + s + '</strong><span class="muted">' + (means || MEANS)[s] + '</span></span></label>';
  const pickedStatus = (form) => { const r = form.querySelector('input[name=status]:checked'); return r && r.value; };
  /* Nothing is chosen for you unless the button you pressed named it, and nothing saves until you choose. */
  const waitForChoice = (form) => { const b = form.querySelector('footer [type=submit]'); b.disabled = !pickedStatus(form); };
  const needStatus = (form) => { const p = form.querySelector('#status-error'); p.hidden = false; p.innerHTML = icon('warn') + '<span>Choose a Status first.</span>'; form.querySelector('input[name=status]').focus(); };

  A.move = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const no = d.to === 'Rejected', back = RC.beforeThis(a);
    UI.dialog({
      title: d.reply ? 'Your reply to ' + a.company : no ? a.company + ' said no' : 'Change Status: ' + a.company,
      body: UI.about(a) + (d.reply ? '<p class="lead-in">Tell them yourself. Rolecall only records it.</p>' + choicesHtml(['Accepted', 'Withdrawn'], '', REPLY)
        : '<p class="lead-in">It is at ' + esc(a.status) + '. The history keeps every step.</p>' + (no ? '<div hidden>' + choicesHtml(['Rejected'], d.to).replace(' autofocus', '') + '</div>' : choicesHtml(MOVES[a.status], d.to, null, RC.STATUSES.filter((s) => s !== a.status && !MOVES[a.status].includes(s))))) + '<div id="m-more" class="more-for" hidden></div>' +
        (back && !d.reply && !d.to ? '<p class="mistake">Recorded ' + esc(a.status) + ' by mistake? <button type="button" class="text-btn" id="m-back">Put it back to ' + esc(back) + '</button></p>' : ''),
      actions: cancel + primary('Save'),
      onOpen: (form) => {
        const box = form.querySelector('#m-more'), undo = form.querySelector('#m-back');
        if (undo) undo.addEventListener('click', () => { const e = RC.correct(a); UI.closeDialog(); UI.done(e, a.company + ' is back at ' + a.status + '. The history shows both steps.', { row: d.row }); });
        const sync = () => {
          waitForChoice(form);
          const s = pickedStatus(form), make = s && (ends(s) ? MORE.ended : MORE[s]);
          form.querySelector('#status-error').hidden = true;
          box.hidden = !make; box.innerHTML = make ? make() : '';
          if (box.querySelector('#m-day')) echoDate(form, 'm-day');
          ownReason(form);
        };
        form.querySelectorAll('input[name=status]').forEach((r) => r.addEventListener('change', sync));
        sync();
      },
      onSubmit: (form) => {
        const s = pickedStatus(form);
        if (!s) return needStatus(form);
        if (s === 'Applied' && RC.UNSENT.includes(a.status)) { UI.closeDialog(true); A.applied({ key: a.key }); return null; }
        const extra = { reason: reasonOf(form), saidNo: no };
        if (s === 'Interviewing' || s === 'Offer') {
          const words = val(form, 'm-day'), day = words ? D.fromWords(words, today()) : null;
          if (words && !day) return UI.fieldError(form, 'm-day', '“' + words + '” is not a date.');
          if (s === 'Interviewing') {
            const time = D.timeFromWords(val(form, 'm-time'));
            if (time === null) return UI.fieldError(form, 'm-time', 'Use a time such as 11:00 or 2pm.');
            if (time && !day) return UI.fieldError(form, 'm-day', 'Say which day.');
            if (day) { const what = val(form, 'm-what') || 'Interview', at = day + (time ? 'T' + time : ''); extra.event = { kind: 'interview', title: what, at, place: val(form, 'm-place'), people: '', outcome: '' }; extra.next = { at, what }; }
          } else {
            if (day) extra.next = { at: day, what: 'Reply to the offer' };
            const pay = val(form, 'm-pay').replace(/[$,\s]/g, '');
            if (pay && !/^\d+$/.test(pay)) return UI.fieldError(form, 'm-pay', 'Pay is a number, such as 172,000.');
            if (pay) extra.offerPay = Number(pay) < 1000 ? Number(pay) * 1000 : Number(pay);
          }
        }
        const note = val(form, 'f-note');
        const entry = RC.move([a.key], s, extra);
        if (note && !entry.failed) {
          const inner = entry.undo, before = a.documents.notes;
          a.documents.notes = (before ? before.trim() + '\n' : '') + '- ' + D.short(today()) + ': ' + note + '\n';
          entry.undo = () => { inner(); a.documents.notes = before; };
        }
        UI.closeDialog();
        UI.done(entry, null, { row: d.row });
        return null;
      }
    });
  };

  /* An offer is answered by a date that they give and you record. Rolecall never guesses it. */
  A.replydate = (d) => {
    const a = RC.app(d.key); if (!a) return;
    UI.dialog({
      title: 'When does ' + a.company + ' need your reply?',
      body: UI.about(a) + UI.field('Reply by', dateInput('r-day', a.next_step ? asWords(a.next_step.at.slice(0, 10)) : '', 'monday'), { id: 'r-day', hint: 'It shows on Today, and splits Compare into before and after.' }),
      actions: cancel + primary('Save'),
      onOpen: (form) => echoDate(form, 'r-day'),
      onSubmit: (form) => {
        const day = D.fromWords(val(form, 'r-day'), today());
        if (!day) return UI.fieldError(form, 'r-day', 'Say which day, such as “monday” or “18 dec”.');
        if (day < today()) return UI.fieldError(form, 'r-day', 'That day has passed.');
        UI.closeDialog();
        UI.done(RC.setField(a, 'next_step', { at: day, what: 'Reply to the offer' }, 'Set the reply date for ' + a.company), a.company + ' needs your reply by ' + D.withDay(day) + '.');
        return null;
      }
    });
  };

  /* Move several at once: offer only the Statuses every one of them can move to. */
  UI.bulkMove = (keys, done) => {
    const apps = keys.map(RC.app).filter(Boolean);
    const shared = apps.reduce((list, a) => list.filter((s) => MOVES[a.status].includes(s)), RC.STATUSES.slice()).filter((s) => s !== 'Applied' || apps.every((a) => RC.UNSENT.includes(a.status)));
    const bare = apps.filter((a) => !RC.isReady(a));
    if (!shared.length) return UI.confirm('No Status in common', 'These ' + apps.length + ' applications cannot all go to the same Status. Tick fewer, or change them one at a time.', 'Close', () => {});
    UI.dialog({
      title: 'Change Status of ' + RC.plural(apps.length, 'application'),
      body: '<p class="lead-in">' + esc(apps.slice(0, 6).map((a) => a.company).join(', ')) + (apps.length > 6 ? ' and ' + (apps.length - 6) + ' more' : '') + '.</p>' + choicesHtml(shared, '') +
        '<div class="field" id="f-reason-wrap" hidden><label for="f-reason">Why did they end? <span class="muted">optional</span></label>' + select('f-reason', [['', 'Not recorded']].concat(Object.entries(RC.CLOSE_REASONS)), '') + '</div>' +
        '<div id="bulk-sent" hidden>' + (bare.length ? '<p class="notice">' + icon('info') + '<span>No copy will be kept for ' + esc(bare.slice(0, 4).map((a) => a.company).join(', ')) + (bare.length > 4 ? ' and ' + (bare.length - 4) + ' more' : '') + '. ' + (bare.length === 1 ? 'Its' : 'Their') + ' files are not ready.</span></p>' : '') + UI.field('Sent on', dateInput('f-day', 'today', 'yesterday, tue or 8 dec'), { id: 'f-day' }) + UI.field('A note for each', text('f-bulk-note', ''), { id: 'f-bulk-note', optional: true }) + '</div>',
      actions: cancel + primary('Change ' + apps.length),
      onOpen: (form) => { waitForChoice(form); echoDate(form, 'f-day', true); form.querySelectorAll('input[name=status]').forEach((r) => r.addEventListener('change', () => { waitForChoice(form); form.querySelector('#status-error').hidden = true; form.querySelector('#f-reason-wrap').hidden = !ends(pickedStatus(form)); form.querySelector('#bulk-sent').hidden = pickedStatus(form) !== 'Applied'; })); },
      onSubmit: (form) => {
        const s = pickedStatus(form);
        if (!s) return needStatus(form);
        const extra = { reason: val(form, 'f-reason') || null };
        if (s === 'Applied') {
          const day = D.fromWords(val(form, 'f-day'), today(), true);
          if (!day || day > today()) return UI.fieldError(form, 'f-day', day ? 'That day is in the future.' : 'Say when you sent them, such as “yesterday” or “8 dec”.');
          extra.day = day === today() ? undefined : day; extra.note = val(form, 'f-bulk-note');
        }
        const entry = RC.move(apps.map((a) => a.key), s, extra);
        if (!entry.failed) done();
        UI.closeDialog();
        UI.done(entry);
        return null;
      }
    });
  };

  A.shortlist = (d) => {
    const a = RC.app(d.key); if (!a) return;
    if (RC.ui.advanceLead) RC.ui.advanceLead(a.key);
    UI.done(RC.move([a.key], 'Shortlisted'), 'Shortlisted ' + a.company + '. It is now in Preparing.', { row: d.row, short: 'Shortlisted. It is now in Preparing.' });
  };
  A.dismiss = (d) => {
    const a = RC.app(d.key); if (!a) return;
    if (RC.ui.advanceLead) RC.ui.advanceLead(a.key);
    UI.done(RC.move([a.key], 'Dismissed'), 'Dismissed ' + a.company + '. Kept under Dismissed.', { row: d.row, short: 'Dismissed. Kept under Leads, Dismissed.' });
  };
  A.restore = (d) => {
    const a = RC.app(d.key); if (!a) return;
    UI.done(RC.move([a.key], 'Lead'), 'Restored ' + a.company + ' to Leads.');
  };
  A.interest = (d, el) => {
    const a = RC.app(d.key); if (!a) return;
    const v = el.value || null;
    UI.done(RC.setField(a, 'interest', v, v ? 'Set Interest in ' + a.company + ' to ' + v : 'Cleared Interest in ' + a.company));
  };
  A.followup = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const due = D.withDay(D.add(today(), RC.state.followUpDays));
    UI.done(RC.recordFollowUp(a), 'Recorded a follow-up with ' + a.company + '. Next due ' + due + '.', { row: d.row, short: 'Followed up today. Next due ' + due + '.' });
  };
  /* A follow-up can be put off, or the silence can be taken as an answer. Rolecall never decides that itself. */
  A.later = (d) => {
    const a = RC.app(d.key); if (!a) return;
    UI.dialog({
      title: 'Follow up with ' + a.company + ' later',
      body: UI.about(a) + UI.field('Remind me on', dateInput('l-day', '+3d', 'monday'), { id: 'l-day', hint: 'It comes back to Today on that day.' }),
      actions: cancel + primary('Remind me'),
      onOpen: (form) => echoDate(form, 'l-day'),
      onSubmit: (form) => {
        const day = D.fromWords(val(form, 'l-day'), today());
        if (!day) return UI.fieldError(form, 'l-day', 'Say which day, such as “monday” or “+5d”.');
        if (day <= today()) return UI.fieldError(form, 'l-day', 'Choose a day after today.');
        UI.closeDialog();
        UI.done(RC.setField(a, 'next_step', { at: day, what: 'Follow up' }, 'Put off the follow-up with ' + a.company), 'Rolecall will remind you about ' + a.company + ' on ' + D.withDay(day) + '.', { row: d.row, short: 'Put off to ' + D.withDay(day) + '.' });
        return null;
      }
    });
  };
  A.noreply = (d) => {
    const a = RC.app(d.key); if (!a) return;
    UI.done(RC.move([a.key], 'Rejected', { reason: 'no-response' }), 'Closed ' + a.company + ': no response.', { row: d.row, short: 'Closed: no response.' });
  };
  A.withdraw = (d) => {
    const a = RC.app(d.key); if (!a) return;
    UI.done(RC.move([a.key], 'Withdrawn', { reason: RC.over(a) ? 'took-offer' : null }), 'Withdrew from ' + a.company + '. Tell them yourself.');
  };
  /* The last thing a search needs: who to tell, and everything else put away in one step. */
  A['close-search'] = () => {
    const won = RC.won(); if (!won) return;
    const sent = RC.stillOpen(won), unsent = RC.unsentLeft(won), tell = sent.filter((a) => a.status !== 'Applied');
    if (!sent.length && !unsent.length) return;
    const bits = [sent.length ? 'withdraw from the ' + sent.length + ' you sent' : '', unsent.length ? 'dismiss the ' + unsent.length + ' you never sent' : ''].filter(Boolean);
    UI.dialog({
      title: 'Close the search',
      body: '<p class="lead-in">You accepted ' + esc(won.company) + '. This will ' + bits.join(' and ') + '. Nothing is deleted, and one Undo brings it all back.</p>' +
        (tell.length ? '<div><h3>Write to these yourself. They are expecting you.</h3><ul class="tell">' + tell.map((a) => { const c = a.contacts[0], n = RC.nextDated(a); return '<li><div><strong>' + esc(a.company) + '</strong><span class="meta">' + esc([a.status === 'Offer' ? 'Made you an offer' : n ? n.title + ', ' + D.withDay(n.day) : 'Interviewing', c && c.name].filter(Boolean).join('. ')) + '</span></div>' + (c && c.email ? '<button type="button" class="btn small" data-mail="' + esc(c.email) + '" aria-label="Copy the email address of ' + esc(c.name) + ' at ' + esc(a.company) + '">Copy email address</button>' : '') + '</li>'; }).join('') + '</ul><p class="echo" id="tell-echo" role="status"></p></div>' : ''),
      actions: cancel + primary('Close the search'),
      onOpen: (form) => form.querySelectorAll('[data-mail]').forEach((b) => b.addEventListener('click', () => { UI.copy(b.dataset.mail, 'the email address'); form.querySelector('#tell-echo').textContent = 'Copied ' + b.dataset.mail + '.'; })),
      onSubmit: () => { UI.closeDialog(); UI.done(RC.closeSearch(won), 'Search closed. ' + [sent.length ? 'Withdrew from ' + sent.length : '', unsent.length ? 'dismissed ' + unsent.length : ''].filter(Boolean).join(', ').replace(/^d/, 'D') + '.'); }
    });
  };
  UI.followMenu = (a, row) => UI.menu('More for ' + a.company, [
    ['They said no…', 'move', { key: a.key, to: 'Rejected', row }],
    a.contacts[0] && a.contacts[0].email ? ['Copy ' + a.contacts[0].name.split(' ')[0] + '’s email address', 'copy', { text: a.contacts[0].email, what: a.contacts[0].name.split(' ')[0] + '’s email address' }] : null,
    ['Remind me later…', 'later', { key: a.key, row }],
    ['No reply. Close it', 'noreply', { key: a.key, row }]
  ], 'fm-' + a.key);

  /* ---------- follow-ups, one company at a time ---------- */
  A.round = () => {
    const list = RC.followUps(), total = list.length, tally = [];
    if (!total) return;
    let i = 0, last = null, busy = 0, ask = null;
    const dlg = UI.dialog({ title: 'Follow-ups', body: '<div id="round"></div>' });
    const box = dlg.querySelector('#round');
    const act = (word, make, why) => {
      if (performance.now() - busy < 350) return; // a double-click never answers for the next company
      busy = performance.now();
      const e = make && make();
      if (e && e.failed) { UI.done(e); return; }
      dlg.querySelector('.save-failed').hidden = true;
      last = e || null; ask = why ? { key: list[i].a.key, company: list[i].a.company } : null; if (word) tally.push(word);
      i++; if (e) RC.render(); draw();
    };
    const draw = () => {
      if (i >= total) {
        const count = (w) => tally.filter((x) => x === w).length, bits = [['followed up', 'followed up'], ['put off', 'put off'], ['closed', 'closed']].filter((x) => count(x[0])).map((x) => count(x[0]) + ' ' + x[1]);
        box.innerHTML = '<p class="round-name">That is all ' + total + '.</p><p class="lead-in">' + (bits.length ? bits.join(', ') + (tally.length < total ? ', ' + (total - tally.length) + ' left as they were' : '') + '.' : 'Nothing changed.') + '</p><div class="row"><button type="button" class="btn primary" data-r="done">Done</button>' + (last ? '<button type="button" class="btn quiet" data-r="undo">Undo the last one</button>' : '') + '</div>';
      } else {
        const { a, f } = list[i], c = a.contacts[0], notes = String(a.documents.notes || '').split('\n').filter((l) => /^- /.test(l)), note = notes[notes.length - 1];
        box.innerHTML = '<p class="meta">' + (i + 1) + ' of ' + total + '</p>' + UI.about(a, RC.plural(D.diff(today(), f.base), 'day'), 'silent since ' + D.short(f.base)).replace('<strong>' + esc(a.company) + '</strong>', '<strong class="round-name"><a href="' + UI.url(a) + '">' + esc(a.company) + '</a></strong>') +
          '<dl class="facts">' +
          (!c ? '<div><dt>Write to</dt><dd class="muted">No one recorded. <a href="' + UI.url(a) + '">Add a person</a>' + (a.url ? ', or <button type="button" class="text-btn" data-r="ad">open the ad</button>' : '') + '</dd></div>' : '<div><dt>Write to</dt><dd>' + esc(c.name) + (c.email ? ', <button type="button" class="text-btn" data-r="copy">' + esc(c.email) + '</button>' : '') + '</dd></div>') +
          (note ? '<div><dt>Last note</dt><dd class="serif">' + esc(note.slice(2)) + '</dd></div>' : '') + '</dl>' +
          '<div class="row"><button type="button" class="btn primary" data-r="follow">Followed up</button><button type="button" class="btn" data-r="later">Remind me in 3 days</button><button type="button" class="btn" data-r="no">They said no</button><button type="button" class="btn" data-r="quiet">No reply. Close it</button><button type="button" class="btn quiet" data-r="skip">Skip</button></div>' +
          (last ? '<p class="hint"><button type="button" class="text-btn" data-r="undo">Undo ' + esc(list[i - 1].a.company) + '</button></p>' : '');
      }
      /* They said no: why is asked after, so it never slows the next one. */
      if (ask) box.insertAdjacentHTML('beforeend', '<div class="field round-why"><label for="round-why">Why did ' + esc(ask.company) + ' say no? <span class="muted">optional</span></label>' + select('round-why', [['', 'Not recorded']].concat(Object.entries(RC.CLOSE_REASONS).filter((x) => x[0] !== 'no-response' && x[0] !== 'took-offer')), (RC.app(ask.key) || {}).close_reason) + '</div>');
      const whyBox = box.querySelector('#round-why');
      if (whyBox) whyBox.addEventListener('change', () => { RC.undo(last.id); last = RC.move([ask.key], 'Rejected', { reason: whyBox.value || null, saidNo: true }); RC.render(); });
      const cur = list[i] && list[i].a;
      box.querySelectorAll('[data-r]').forEach((b) => b.addEventListener('click', () => ({
        follow: () => act('followed up', () => RC.recordFollowUp(cur)),
        later: () => act('put off', () => RC.setField(cur, 'next_step', { at: D.add(today(), 3), what: 'Follow up' }, 'Put off the follow-up with ' + cur.company)),
        no: () => act('closed', () => RC.move([cur.key], 'Rejected', { saidNo: true }), true),
        quiet: () => act('closed', () => RC.move([cur.key], 'Rejected', { reason: 'no-response' })),
        ad: () => A['open-ad'](),
        skip: () => act('', null),
        undo: () => { RC.undo(last.id); last = null; ask = null; tally.pop(); i--; RC.render(); draw(); },
        why: () => {},
        copy: () => UI.copy(cur.contacts[0].email, 'the email address'),
        done: () => UI.closeDialog()
      })[b.dataset.r]()));
      const first = box.querySelector('.btn.primary'); if (first) first.focus();
      UI.say(i < total ? list[i].a.company + ', ' + (i + 1) + ' of ' + total : 'All done.');
    };
    draw();
  };

  /* ---------- how did it go? Asked once the time has passed. ---------- */
  A.outcome = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const ev = a.events.find((e) => e.id === d.event);
    if (!ev) return A.event(d);
    UI.dialog({
      title: 'How did it go with ' + a.company + '?',
      body: UI.about(a, ev.at.length > 10 ? ev.at.slice(11, 16) : D.short(ev.at.slice(0, 10)), ev.at.length > 10 ? D.withDay(ev.at.slice(0, 10)) : D.weekday(ev.at.slice(0, 10))) + '<p class="lead-in">' + esc(ev.title) + '.</p>' +
        UI.field('In your words', '<textarea class="input" id="o-out" rows="4" autofocus></textarea>', { id: 'o-out', hint: 'What they asked, what you would say next time, what they said happens next.' }) +
        '<div class="grid2">' + UI.field('What happens next', text('o-what', '', 'They call by Friday'), { id: 'o-what', optional: true }) + UI.field('By', dateInput('o-day', ''), { id: 'o-day', optional: true }) + '</div>',
      actions: cancel + primary('Save'),
      onOpen: (form) => echoDate(form, 'o-day'),
      onSubmit: (form) => {
        const out = val(form, 'o-out'), what = val(form, 'o-what'), words = val(form, 'o-day'), day = words ? D.fromWords(words, today()) : null;
        if (!out) return UI.fieldError(form, 'o-out', 'A few words are enough.');
        if (words && !day) return UI.fieldError(form, 'o-day', '“' + words + '” is not a date.');
        if (what && !day) return UI.fieldError(form, 'o-day', 'Say by when, so it shows on Today.');
        const entry = RC.change('Recorded how “' + ev.title + '” went', () => {
          const events = JSON.stringify(a.events), next = a.next_step;
          ev.outcome = out;
          if (next && next.at === ev.at) a.next_step = null;
          if (day) a.next_step = { at: day, what: what || 'Next step' };
          return () => { a.events = JSON.parse(events); a.next_step = next; };
        });
        UI.closeDialog();
        UI.done(entry, 'Saved how it went with ' + a.company + '.', { row: d.row, short: 'Saved how it went.' });
        return null;
      }
    });
    return null;
  };
  A.sendwork = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const what = a.next_step ? a.next_step.what : 'the work';
    const entry = RC.change('Recorded “' + what + '” as done for ' + a.company, () => {
      const next = a.next_step, events = JSON.stringify(a.events), hist = a.history.slice();
      const ev = a.events.find((e) => !e.outcome && next && e.at === next.at);
      if (ev) ev.outcome = 'Sent ' + D.short(today());
      a.next_step = null;
      a.history = a.history.concat({ day: today(), text: 'Done: ' + what });
      return () => { a.next_step = next; a.events = JSON.parse(events); a.history = hist; };
    });
    UI.done(entry, null, { row: d.row, short: 'Sent today.' });
  };

  /* ---------- edit every field ---------- */
  A.edit = (d) => {
    const a = RC.app(d.key); if (!a) return;
    UI.dialog({
      title: 'Edit ' + a.company, wide: true,
      body: '<div class="grid2">' +
        UI.field('Company', text('f-company', a.company, '', 'autofocus required'), { id: 'f-company' }) +
        UI.field('Title', text('f-title', a.title, '', 'required'), { id: 'f-title' }) +
        UI.field('Track', select('f-track', trackNames().length ? trackNames() : [a.track], a.track), { id: 'f-track' }) +
        UI.field('Closes', dateInput('f-closes', asWords(a.closes)), { id: 'f-closes', optional: true }) +
        UI.field('Fit', select('f-fit', [['', 'Not assessed'], 'Strong', 'Good', 'Marginal', 'Poor'], a.fit), { id: 'f-fit' }) +
        UI.field('Interest', select('f-int', [['', 'Not set'], 'High', 'Medium', 'Low'], a.interest), { id: 'f-int' }) +
        UI.field('Location', text('f-location', a.location), { id: 'f-location', optional: true }) +
        UI.field('Work arrangement', select('f-arr', [['', 'Not recorded'], ['on-site', 'On-site'], ['hybrid', 'Hybrid'], ['remote', 'Remote']], a.arrangement), { id: 'f-arr' }) +
        UI.field('Pay from', text('f-min', a.pay_min, '', 'inputmode="numeric"'), { id: 'f-min', optional: true }) +
        UI.field('Pay to', text('f-max', a.pay_max, '', 'inputmode="numeric"'), { id: 'f-max', optional: true }) +
        UI.field('Pay is per', select('f-unit', ['year', 'month', 'week', 'day', 'hour'], a.pay_unit || 'year'), { id: 'f-unit' }) +
        UI.field('Cover letter', select('f-cover', [['', 'Unclear'], ['required', 'Required'], ['requested', 'Requested'], ['omitted', 'Not needed (resume only)']], a.cover_letter_requirement), { id: 'f-cover' }) +
        (a.status === 'Offer' || a.offer_pay ? UI.field('Offered pay, a year', text('f-offer', a.offer_pay, '', 'inputmode="numeric"'), { id: 'f-offer', optional: true, span: true }) : '') +
        (a.status === 'Offer' ? UI.field('Reply by', dateInput('f-nday', a.next_step ? asWords(a.next_step.at.slice(0, 10)) : ''), { id: 'f-nday', optional: true, span: true }) : UI.field('Next step date', dateInput('f-nday', a.next_step ? asWords(a.next_step.at.slice(0, 10)) : ''), { id: 'f-nday', optional: true }) +
        UI.field('Next step time', text('f-ntime', a.next_step && a.next_step.at.length > 10 ? a.next_step.at.slice(11, 16) : '', '14:00'), { id: 'f-ntime', optional: true }) +
        UI.field('Next step', text('f-nwhat', a.next_step ? a.next_step.what : '', 'Phone screen'), { id: 'f-nwhat', span: true, optional: true })) +
        UI.field('Ad link', text('f-url', a.url, 'https://…', 'type="url"'), { id: 'f-url', span: true, optional: true }) +
        (a.status === 'Rejected' || a.status === 'Withdrawn' ? UI.field('Why it ended', select('f-reason', [['', 'Not recorded']].concat(Object.entries(RC.CLOSE_REASONS), a.close_reason && !RC.CLOSE_REASONS[a.close_reason] ? [[a.close_reason, a.close_reason]] : []), a.close_reason), { id: 'f-reason', span: true }) + '<div class="span" id="f-own-wrap" hidden>' + UI.field('The reason, in your own words', text('f-own', ''), { id: 'f-own' }) + '</div>' : '') +
        '<details class="span more"><summary>More from the ad: source, contract, visa, the text</summary><div class="grid2">' +
        UI.field('Found on', text('f-source', a.source, 'seek'), { id: 'f-source', optional: true }) +
        UI.field('Recruiter', text('f-recruiter', a.recruiter), { id: 'f-recruiter', optional: true }) +
        UI.field('Employment', select('f-emp', [['', 'Not recorded'], ['permanent', 'Permanent'], ['contract', 'Contract'], ['fixed-term', 'Fixed term'], ['casual', 'Casual'], ['part-time', 'Part time']], a.employment_type), { id: 'f-emp' }) +
        UI.field('Length in months', text('f-term', a.term_months, '', 'inputmode="numeric"'), { id: 'f-term', optional: true }) +
        UI.field('Can it be extended?', select('f-ext', [['', 'Not stated'], ['yes', 'Yes'], ['possible', 'Possible'], ['no', 'No']], a.extension), { id: 'f-ext' }) +
        UI.field('Visa sponsorship', select('f-visa', [['', 'Not stated'], ['offered', 'Offered'], ['not offered', 'Not offered']], a.visa), { id: 'f-visa' }) +
        UI.field('Currency', text('f-cur', a.currency || 'AUD', 'AUD', 'maxlength="3"'), { id: 'f-cur' }) +
        UI.field('How much of the ad is saved', select('f-part', [['', 'Not recorded'], ['full', 'All of it'], ['summary', 'A summary'], ['blurb', 'A few lines']], a.jd_completeness), { id: 'f-part' }) +
        UI.field('The ad', '<textarea class="input" id="f-jd" rows="6">' + esc(a.documents.jd || '') + '</textarea>', { id: 'f-jd', optional: true, span: true }) + '</div></details>' +
        '<details class="span more"><summary>The pay you asked for</summary><div class="grid2">' +
        UI.field('What you told them', text('f-asked', a.asked_pay, '$165,000'), { id: 'f-asked', optional: true }) +
        UI.field('That covers', select('f-covers', [['', 'As you wrote it'], ['base', 'Base pay only'], ['super', 'Pay including super']], a.asked_covers), { id: 'f-covers' }) + '</div></details>' +
        '</div>',
      actions: cancel + primary('Save changes'),
      onOpen: (form) => { echoDate(form, 'f-closes'); echoDate(form, 'f-nday'); ownReason(form); },
      onSubmit: (form) => {
        const company = val(form, 'f-company'), title = val(form, 'f-title');
        if (!company) return UI.fieldError(form, 'f-company', 'Add the company name.');
        if (!title) return UI.fieldError(form, 'f-title', 'Add the job title.');
        const c = val(form, 'f-closes'), closes = c ? D.fromWords(c, today()) : null;
        if (c && !closes) return UI.fieldError(form, 'f-closes', '“' + c + '” is not a date.');
        const nd = val(form, 'f-nday'), nday = nd ? D.fromWords(nd, today()) : null;
        if (nd && !nday) return UI.fieldError(form, 'f-nday', '“' + nd + '” is not a date.');
        const nt = D.timeFromWords(val(form, 'f-ntime'));
        if (nt === null) return UI.fieldError(form, 'f-ntime', 'Use a time such as 11:00 or 2pm.');
        const num = (id) => { const v = val(form, id).replace(/[$, ]/g, ''); return v === '' ? undefined : Number(v); };
        const lo = num('f-min'), hi = num('f-max');
        if (Number.isNaN(lo)) return UI.fieldError(form, 'f-min', 'Pay is a number.');
        if (Number.isNaN(hi)) return UI.fieldError(form, 'f-max', 'Pay is a number.');
        if (lo != null && hi != null && hi < lo) return UI.fieldError(form, 'f-max', 'This is lower than “Pay from”.');
        const offer = num('f-offer');
        if (Number.isNaN(offer)) return UI.fieldError(form, 'f-offer', 'Pay is a number.');
        const term = num('f-term');
        const cur = val(form, 'f-cur').toUpperCase();
        /* A field inside a closed part has to be showing before it can say what is wrong. */
        const inside = (id, m) => { form.querySelector('#' + id).closest('details').open = true; return UI.fieldError(form, id, m); };
        if (Number.isNaN(term)) return inside('f-term', 'Use a number of months, such as 12.');
        if (!/^[A-Z]{3}$/.test(cur)) return inside('f-cur', 'Use three letters, such as AUD.');
        /* Someone else saved first. Yours is neither thrown away nor saved over theirs without asking. */
        if (RC.clash) {
          const box = form.querySelector('.save-failed');
          box.innerHTML = icon('warn') + '<div><p><strong>Not saved.</strong> ' + esc(a.company) + ' changed while this was open. Your AI client may have saved first.</p><p class="row"><button type="button" class="btn small" id="cl-reload">Load the new version</button><button type="submit" class="btn small" id="cl-mine">Save mine over it</button></p></div>';
          RC.clash = false; box.hidden = false; box.focus();
          box.querySelector('#cl-reload').addEventListener('click', () => { UI.closeDialog(true); A.edit(d); UI.toast('Loaded the new version. Nothing you typed was saved.'); });
          return null;
        }
        const jd = val(form, 'f-jd');
        const entry = RC.change('Edited ' + a.company, () => {
          const before = JSON.parse(JSON.stringify(a));
          Object.assign(a, { company, title, track: val(form, 'f-track'), closes, fit: val(form, 'f-fit') || null, interest: val(form, 'f-int') || null, location: val(form, 'f-location') || null, arrangement: val(form, 'f-arr') || null, pay_min: lo, pay_max: hi, pay_unit: val(form, 'f-unit'), cover_letter_requirement: val(form, 'f-cover') || null, url: val(form, 'f-url') || null, offer_pay: offer,
            source: val(form, 'f-source') || null, recruiter: val(form, 'f-recruiter') || null, employment_type: val(form, 'f-emp') || null, term_months: term || null, extension: val(form, 'f-ext') || null, visa: val(form, 'f-visa') || null, currency: cur, jd_completeness: val(form, 'f-part') || null, asked_pay: val(form, 'f-asked') || null, asked_covers: val(form, 'f-covers') || null });
          if (jd !== String(a.documents.jd || '').trim()) a.documents.jd = jd || undefined;
          a.next_step = nday ? { at: nday + (nt ? 'T' + nt : ''), what: val(form, 'f-nwhat') || (a.status === 'Offer' ? 'Reply to the offer' : 'Next step') } : null;
          if (form.querySelector('#f-reason')) a.close_reason = reasonOf(form);
          return () => Object.assign(a, before);
        });
        UI.closeDialog();
        UI.done(entry, 'Saved changes to ' + company + '.', { row: d.row, short: closes ? 'Saved. It closes ' + D.withDay(closes) + '.' : 'Saved.' });
        return null;
      }
    });
  };

  /* ---------- move a booked date ---------- */
  A.reschedule = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const items = RC.dated(a).filter((x) => x.kind !== 'closes');
    const item = items.find((x) => x.event && x.event.id === d.event) || items.find((x) => x.day >= today()) || items[0];
    if (!item) return;
    UI.dialog({
      title: 'Reschedule with ' + a.company,
      body: UI.about(a, item.time || D.short(item.day), item.time ? D.withDay(item.day) : D.relative(item.day)) + '<p class="lead-in">' + esc(item.title) + '.</p><div class="grid2">' +
        UI.field('New day', dateInput('f-day', '', 'monday'), { id: 'f-day' }) +
        UI.field('Time', text('f-time', item.time, '11:00'), { id: 'f-time' }) + '</div><div class="notice" id="f-clash" hidden></div>' +
        '<p class="hint">Rolecall only records the date. Tell them yourself.</p>',
      actions: cancel + primary('Reschedule'),
      onOpen: (form) => {
        const input = form.querySelector('#f-day');
        const run = echoDate(form, 'f-day');
        const clash = () => {
          const day = run(), box = form.querySelector('#f-clash');
          const others = day ? RC.agenda().filter((x) => x.day === day && !(x.app === a && x.title === item.title)) : [];
          box.hidden = !others.length;
          box.innerHTML = others.length ? icon('calendar') + '<div><p>Also on ' + esc(D.withDay(day)) + ':</p><ul>' + others.map((x) => '<li>' + (x.time ? x.time + ' ' : '') + esc(x.app.company) + ': ' + esc(x.kind === 'closes' ? 'closes' : x.title) + '</li>').join('') + '</ul></div>' : '';
        };
        input.addEventListener('input', clash);
        input.focus();
      },
      onSubmit: (form) => {
        const day = D.fromWords(val(form, 'f-day'), today());
        if (!day) return UI.fieldError(form, 'f-day', 'Say which day, such as “monday” or “15 dec”.');
        const time = D.timeFromWords(val(form, 'f-time'));
        if (time === null) return UI.fieldError(form, 'f-time', 'Use a time such as 11:00 or 2pm.');
        if (day < today()) return UI.fieldError(form, 'f-day', 'That day has passed.');
        const entry = RC.reschedule(a, item, day, time);
        UI.closeDialog();
        UI.done(entry, 'Moved ' + a.company + ' to ' + D.withDay(day) + (time ? ', ' + time : '') + '.', { row: d.row, short: 'Moved to ' + D.withDay(day) + (time ? ', ' + time : '') + '.' });
        return null;
      }
    });
  };

  /* ---------- add or edit an interview or assessment ---------- */
  A.event = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const ev = d.event ? a.events.find((e) => e.id === d.event) : null;
    UI.dialog({
      title: ev ? 'Edit ' + ev.title : 'Add a date for ' + a.company, wide: true,
      body: '<div class="grid2">' +
        UI.field('Kind', select('f-kind', [['interview', 'Interview'], ['assessment', 'Assessment'], ['other', 'Something else']], ev && ev.kind), { id: 'f-kind' }) +
        UI.field('What it is', text('f-title', ev && ev.title, 'Phone screen', 'autofocus'), { id: 'f-title' }) +
        UI.field('Day', dateInput('f-day', ev ? asWords(ev.at.slice(0, 10)) : ''), { id: 'f-day' }) +
        UI.field('Time', text('f-time', ev && ev.at.length > 10 ? ev.at.slice(11, 16) : '', '10:00'), { id: 'f-time', optional: true }) +
        UI.field('Place or link', text('f-place', ev && ev.place), { id: 'f-place', span: true, optional: true }) +
        UI.field('Who is there', text('f-people', ev ? ev.people || '' : a.contacts.map((c) => c.name).join(', ')), { id: 'f-people', span: true, optional: true }) +
        UI.field('Work due', dateInput('f-due', ev ? asWords(ev.deadline) : '', 'the day before'), { id: 'f-due', optional: true, hint: 'Something to hand in, apart from the day itself.' }) +
        UI.field('Notes', text('f-enotes', ev && ev.notes, 'Bring a laptop'), { id: 'f-enotes', optional: true }) +
        UI.field('How it went', '<textarea class="input" id="f-out" rows="3">' + esc(ev && ev.outcome) + '</textarea>', { id: 'f-out', span: true, optional: true }) +
        UI.field('Next step after it', text('f-nwhat', '', 'Send the take-home exercise'), { id: 'f-nwhat', optional: true }) +
        UI.field('By', dateInput('f-nday', ''), { id: 'f-nday', optional: true }) +
        (ev && ev.was ? '<details class="span more"><summary>Before your edits</summary><ol class="log">' + ev.was.slice().reverse().map((w) => '<li><time datetime="' + w.day + '">' + D.short(w.day) + '</time><span>' + esc([w.title, D.withDay(w.at.slice(0, 10)) + (w.at.length > 10 ? ', ' + w.at.slice(11, 16) : ''), w.place, w.outcome].filter(Boolean).join('. ')) + '</span></li>').join('') + '</ol></details>' : '') +
        '</div>',
      actions: (ev ? '<button type="button" class="btn danger quiet push" id="f-remove">Remove this date</button>' : '') + cancel + primary(ev ? 'Save' : 'Add date'),
      onOpen: (form) => {
        echoDate(form, 'f-day');
        echoDate(form, 'f-nday');
        echoDate(form, 'f-due');
        const rm = form.querySelector('#f-remove');
        if (rm) rm.addEventListener('click', () => {
          const entry = RC.change('Removed “' + ev.title + '” from ' + a.company, () => {
            const events = a.events.slice(), next = a.next_step;
            a.events = a.events.filter((x) => x !== ev);
            if (next && next.at === ev.at) a.next_step = null;
            return () => { a.events = events; a.next_step = next; };
          });
          UI.closeDialog(); UI.done(entry);
        });
      },
      onSubmit: (form) => {
        const title = val(form, 'f-title'), day = D.fromWords(val(form, 'f-day'), today()), time = D.timeFromWords(val(form, 'f-time'));
        if (!title) return UI.fieldError(form, 'f-title', 'Name it, such as “Phone screen”.');
        if (!day) return UI.fieldError(form, 'f-day', 'Say which day.');
        if (time === null) return UI.fieldError(form, 'f-time', 'Use a time such as 11:00 or 2pm.');
        const nwhat = val(form, 'f-nwhat'), nday = D.fromWords(val(form, 'f-nday'), today());
        if (nwhat && !nday) return UI.fieldError(form, 'f-nday', 'Say by when.');
        const dueWords = val(form, 'f-due'), due = dueWords ? D.fromWords(dueWords, today()) : null;
        if (dueWords && !due) return UI.fieldError(form, 'f-due', '“' + dueWords + '” is not a date.');
        const data = { kind: val(form, 'f-kind'), deadline: due, notes: val(form, 'f-enotes'), title, at: day + (time ? 'T' + time : ''), place: val(form, 'f-place'), people: val(form, 'f-people'), outcome: val(form, 'f-out') };
        const entry = RC.change((ev ? 'Edited “' : 'Added “') + title + '” for ' + a.company, () => {
          const events = JSON.stringify(a.events), next = a.next_step;
          if (ev) {
            if (next && next.at === ev.at) a.next_step = Object.assign({}, next, { at: data.at });
            ev.was = (ev.was || []).concat({ day: today(), title: ev.title, at: ev.at, place: ev.place, outcome: ev.outcome });
            Object.assign(ev, data);
          } else {
            a.events = a.events.concat(Object.assign({ id: 'e' + RC.state.nextEvent++ }, data));
            if (!data.outcome && day >= today() && (!next || next.at > data.at)) a.next_step = { at: data.at, what: title };
          }
          if (nwhat) a.next_step = { at: nday, what: nwhat };
          return () => { a.events = JSON.parse(events); a.next_step = next; };
        });
        UI.closeDialog();
        UI.done(entry);
        return null;
      }
    });
  };

  /* ---------- documents ---------- */
  A['view-doc'] = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const cover = d.slot === 'cover';
    const src = d.sent && a.sentCopy ? a.sentCopy[cover ? 'cover' : 'resume'] : a.documents[cover ? 'cover_letter' : 'resume'];
    const label = cover ? 'Cover letter' : 'Resume';
    UI.dialog({
      title: label + ' for ' + a.company, wide: true, kind: 'reader',
      body: (RC.wasSent(a) && d.sent ? '<p class="notice">' + icon('lock') + '<span>The copy you sent. It does not change.</span></p>' : '') +
        '<article class="doc-page prose">' + RC.md(src || '_Nothing written yet._', { headingBase: 3 }) + '</article>',
      actions: '<button type="button" class="btn" id="f-dl">' + icon('download') + '<span>Download</span></button><button type="button" class="btn" data-close autofocus>Done</button>',
      onOpen: (form) => form.querySelector('#f-dl').addEventListener('click', () => RC.download(RC.fileName(a, d.slot).replace(/\.pdf$/, '.md'), src || ''))
    });
  };
  RC.download = (name, body) => {
    const link = document.createElement('a');
    link.href = URL.createObjectURL(new Blob([body], { type: 'text/plain' }));
    link.download = name;
    document.body.appendChild(link); link.click(); link.remove();
    UI.toast('Downloaded ' + name + ' (the prototype saves the text, not a PDF).');
  };
  /* Attach from the picker or by dropping a file on the slot. The file it replaces is kept. */
  const attachFile = (a, slot, file) => {
    if (!/\.(pdf|docx|odt|md|txt)$/i.test(file.name)) { UI.toast(file.name + ' is not a PDF, Word, OpenDocument, Markdown or text file.', null, { error: true }); return; }
    if (!file.size) { UI.toast(file.name + ' is empty. Nothing was attached.', null, { error: true }); return; }
    if (file.size > 20 * 1024 * 1024) { UI.toast(file.name + ' is over 20 MB. Attach a smaller file.', null, { error: true }); return; }
    const entry = RC.change('Attached ' + file.name + ' to ' + a.company, () => {
      const before = a.attached[slot], versions = a.versions.slice();
      if (before || a.documents[slot === 'cover' ? 'cover_letter' : 'resume']) a.versions = a.versions.concat({ slot, day: today(), why: 'Replaced by ' + file.name, name: before, text: before ? '' : a.documents[slot === 'cover' ? 'cover_letter' : 'resume'] });
      a.attached[slot] = file.name;
      return () => { a.versions = versions; if (before) a.attached[slot] = before; else delete a.attached[slot]; };
    });
    UI.done(entry, 'Attached ' + file.name + '.', { toast: a.status === 'Shortlisted' && !entry.failed ? { act: ['Change to Draft', () => UI.done(RC.move([a.key], 'Draft'))] } : {} });
  };
  UI.attachFile = attachFile;
  /* Line by line: what the latest dropped, and what it added. Said in a sign as well as a colour. */
  const diff = (was, now) => {
    const x = was.split('\n').filter((l) => l.trim()), y = now.split('\n').filter((l) => l.trim()), m = Array.from({ length: x.length + 1 }, () => new Array(y.length + 1).fill(0));
    for (let i = x.length - 1; i >= 0; i--) for (let j = y.length - 1; j >= 0; j--) m[i][j] = x[i] === y[j] ? m[i + 1][j + 1] + 1 : Math.max(m[i + 1][j], m[i][j + 1]);
    let i = 0, j = 0, out = ''; const line = (t, s, l) => '<' + t + '><span aria-hidden="true">' + s + '</span><span class="sr">' + (t === 'del' ? 'Removed: ' : 'Added: ') + '</span>' + esc(l) + '</' + t + '>';
    while (i < x.length || j < y.length) { if (i < x.length && j < y.length && x[i] === y[j]) { out += '<p>' + esc(x[i]) + '</p>'; i++; j++; } else if (j >= y.length || (i < x.length && m[i + 1][j] >= m[i][j + 1])) out += line('del', '−', x[i++]); else out += line('ins', '+', y[j++]); }
    return out;
  };
  A.versions = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const list = a.versions.filter((v) => v.slot === d.slot);
    UI.dialog({
      title: 'Earlier versions', wide: true,
      body: '<p class="lead-in">' + (d.slot === 'cover' ? 'Cover letter' : 'Resume') + ' for ' + esc(a.company) + '. Putting one back keeps the current one here.</p><ol class="versions">' + list.slice().reverse().map((v) => '<li><div><strong>' + D.withDay(v.day) + '</strong><span class="muted">' + esc(v.why) + '</span></div>' + (v.text ? '<details><summary>Read it</summary><div class="doc-preview prose">' + RC.md(v.text) + '</div></details>' : '') + (v.text && a.documents[d.slot === 'cover' ? 'cover_letter' : 'resume'] ? '<details><summary>What is different now</summary><div class="doc-preview diff">' + diff(v.text, a.documents[d.slot === 'cover' ? 'cover_letter' : 'resume']) + '</div></details>' : '') + '<button type="button" class="btn small" data-v="' + a.versions.indexOf(v) + '">Put this one back</button></li>').join('') + '</ol>',
      actions: '<button type="button" class="btn" data-close autofocus>Done</button>',
      onOpen: (form) => form.querySelectorAll('[data-v]').forEach((b) => b.addEventListener('click', () => {
        const v = a.versions[Number(b.dataset.v)], field = d.slot === 'cover' ? 'cover_letter' : 'resume';
        const entry = RC.change('Put back an earlier ' + (d.slot === 'cover' ? 'cover letter' : 'resume') + ' for ' + a.company, () => {
          const docs = Object.assign({}, a.documents), att = Object.assign({}, a.attached), vs = a.versions.slice(), built = a.built;
          a.versions = vs.filter((x) => x !== v).concat({ slot: d.slot, day: today(), why: 'Replaced by the version of ' + D.short(v.day), text: att[d.slot] ? '' : docs[field], name: att[d.slot] });
          if (v.name) a.attached[d.slot] = v.name; else { delete a.attached[d.slot]; a.documents[field] = v.text; a.built = false; }
          return () => { a.documents = docs; a.attached = att; a.versions = vs; a.built = built; };
        });
        UI.closeDialog(); UI.done(entry);
      }))
    });
  };
  A.attach = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const input = document.createElement('input');
    input.type = 'file'; input.accept = '.pdf,.docx,.odt,.md,.txt';
    input.addEventListener('change', () => {
      if (input.files[0]) attachFile(a, d.slot, input.files[0]);
    });
    input.click();
  };
  A.detach = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const name = a.attached[d.slot];
    UI.done(RC.change('Removed ' + name + ' from ' + a.company, () => { delete a.attached[d.slot]; return () => { a.attached[d.slot] = name; }; }));
  };

  /* Outside the app: simulated, because a prototype should not open anything. */
  A['open-ad'] = (d) => UI.toast('The ad opens in your browser (simulated).');
  const toDownloads = (names, what, again) => {
    const S = RC.state, where = S.machine.downloads.split('/').pop();
    if (RC.noDownloads) return UI.dialog({
      title: 'Couldn’t find your Downloads folder', body: '<p><code>' + esc(S.machine.downloads) + '</code> is not there. It may have moved, or a drive is not connected. Nothing was saved.</p>',
      actions: cancel + primary('Choose another folder'),
      onSubmit: () => { RC.noDownloads = false; S.machine.downloads = '~/Documents/Applications'; UI.closeDialog(); again(); }
    });
    const done = (list, skipped) => { list.forEach((n) => { S.downloaded[n] = 1; }); UI.toast((list.length ? 'Saved ' + (list.length === 1 ? what : list.length + ' files') + ' to ' + where + ' (simulated).' : 'Nothing saved.') + (skipped ? ' Left ' + (skipped === 1 ? 'the one' : 'the ' + skipped) + ' already there.' : ''), null, list.length ? { act: ['Show in folder', () => UI.toast('The folder opens here (simulated).')] } : {}); };
    const there = names.filter((n) => S.downloaded[n]), fresh = names.filter((n) => !S.downloaded[n]);
    if (!there.length) return done(names);
    return UI.dialog({
      title: there.length === 1 ? 'This file is already in ' + where : 'These files are already in ' + where,
      body: '<ul class="plain-list">' + there.map((n) => '<li class="filename-line">' + esc(n) + '</li>').join('') + '</ul><p>Replacing overwrites ' + (there.length === 1 ? 'it' : 'them') + ', with anything you changed there.</p>',
      actions: '<button type="button" class="btn" data-close autofocus>Cancel</button>' + (fresh.length ? '<button type="button" class="btn" id="dl-skip">Save only the new one</button>' : '') + primary('Replace ' + (there.length === 1 ? 'it' : 'both')),
      onOpen: (form) => { const s = form.querySelector('#dl-skip'); if (s) s.addEventListener('click', () => { UI.closeDialog(); done(fresh, there.length); }); },
      onSubmit: () => { UI.closeDialog(); done(names); }
    });
  };
  A['download-both'] = (d) => {
    const a = RC.app(d.key);
    toDownloads(['resume', 'cover'].filter((s) => ['built', 'attached'].includes(RC.docState(a, s))).map((s) => RC.fileName(a, s)), '1 file for ' + a.company, () => A['download-both'](d));
  };
  A['download-word'] = (d) => { const a = RC.app(d.key); toDownloads([RC.fileName(a, d.slot).replace(/\.pdf$/, '.docx')], 'a Word copy', () => A['download-word'](d)); };
  UI.sendTools = (a) => (a.url ? UI.btn('Open ad', 'open-ad', { key: a.key }, { focus: 'ad-' + a.key, label: 'Open the ad for ' + a.company }) : '') + UI.btn(RC.needsLetter(a) ? 'Download both files' : 'Download the resume', 'download-both', { key: a.key }, { focus: 'dl-' + a.key });
  A['use-offer'] = (d) => {
    const a = RC.app(d.key), o = RC.offerInNote(a);
    if (o) UI.done(RC.setField(a, 'offer_pay', o.pay, 'Recorded the offer from ' + a.company), 'Recorded the offer: $' + o.pay.toLocaleString('en-AU') + ' a year.');
    /* The button has gone. The figure it recorded takes its place. */
    const paid = document.querySelector('[data-focus="paid-' + a.key + '"]'); if (paid) paid.focus({ preventScroll: true });
  };

  /* ---------- prompts for an AI client, which works outside Rolecall ---------- */
  RC.prompts = (a) => {
    const id = a.company + ', ' + a.title + ' (' + (a.id || a.key) + ')';
    const list = [['fit', 'Judge my fit', 'Use Rolecall to assess Fit for ' + id + '. Record evidence and gaps from my Profile only.']];
    if (!RC.wasSent(a)) list.push(['draft', 'Draft documents', 'Use Rolecall to write a resume and cover letter for ' + id + ' from my Profile, then build the PDFs.']);
    if (a.status === 'Interviewing' || a.status === 'Offer') list.push(['prep', 'Prepare for the interview', 'Use Rolecall to prepare practice questions for ' + id + ', with an example or an honest gap for each.']);
    if (a.status === 'Applied' || a.status === 'Interviewing') list.push(['follow', 'Draft a follow-up', 'Draft a short follow-up email for ' + id + '. Do not send it.']);
    return list;
  };
  A.prompt = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const p = RC.prompts(a).find((x) => x[0] === d.which);
    if (p) UI.copy(p[2], 'the “' + p[1] + '” prompt. Paste it into your AI client');
  };
  A.handoff = (d) => {
    const a = RC.app(d.key); if (!a) return;
    const list = RC.prompts(a), name = RC.state.client ? RC.state.client.name : 'your AI client';
    UI.dialog({
      title: 'Send a task to ' + name,
      body: UI.about(a) + '<fieldset class="choices"><legend class="sr">Task</legend>' + list.map((p, i) => '<label><input type="radio" name="task" value="' + p[0] + '"' + (i ? '' : ' checked autofocus') + '><span><strong>' + p[1] + '</strong></span></label>').join('') + '</fieldset><p class="hint">Rolecall passes the task and which job it is, nothing else. ' + esc(name) + ' does the work in its own window, and asks you there.</p>',
      actions: cancel + primary('Send task'),
      onSubmit: (form) => {
        const p = list.find((x) => x[0] === form.querySelector('input[name=task]:checked').value);
        UI.closeDialog();
        RC.setTask({ key: a.key, label: p[1], phase: 'working' });
        UI.toast('Sent (simulated). Its progress shows at the foot of the side bar.');
        setTimeout(() => { const t = RC.state.handoff; if (t && t.key === a.key && t.phase === 'working') RC.setTask(Object.assign({}, t, { phase: 'finished' })); }, 8000);
      }
    });
  };
  A.copy = (d) => UI.copy(d.text, d.what);
})(window.RC);
