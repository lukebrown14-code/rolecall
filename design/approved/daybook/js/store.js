/* In-memory model of the Workspace. A reload resets it. */
(function (RC) {
  'use strict';
  const D = RC.date;

  const SENT = ['Applied', 'Interviewing', 'Offer', 'Accepted', 'Rejected', 'Withdrawn'];
  const UNSENT = ['Lead', 'Shortlisted', 'Draft'];
  RC.STATUSES = ['Lead', 'Shortlisted', 'Draft', 'Applied', 'Interviewing', 'Offer', 'Accepted', 'Rejected', 'Withdrawn', 'Dismissed'];
  RC.SENT = SENT; RC.UNSENT = UNSENT;
  RC.CLOSE_REASONS = { 'no-response': 'No response', 'after-screen': 'After the screen', 'after-interview': 'After an interview', 'role-closed': 'Role closed', salary: 'Salary', 'took-offer': 'Took another offer', other: 'Other' };
  RC.FILTER_REASONS = { duplicate: 'Likely duplicate', blocker: 'You ruled it out', location: 'Outside the search area', applicant_cap: 'Too many applicants', expired: 'Too old' };
  /* Why a rule set an ad aside, as a sentence. The rule's own shorthand never reaches the page. */
  RC.filterWhy = (a) => {
    const n = String(a.filter_note || '').replace(/\.\s*$/, ''); if (!n) return '';
    let m;
    if (a.filter === 'blocker') return 'The ad requires ' + n.split(/;\s*/).map((x) => x.replace(/^requires /i, '')).join(' and ') + '.';
    if (a.filter === 'applicant_cap' && (m = n.match(/^(\d+) applicants; limit (\d+)(?: on (.+))?$/i))) return 'It had ' + m[1] + ' applicants, over your limit of ' + m[2] + (m[3] ? ' on ' + RC.sourceName(m[3]) : '') + '.';
    if (a.filter === 'expired' && (m = n.match(/^Posted (.+); limit (\d+) days$/i))) return /\+/.test(m[1]) ? 'The ad only says “' + m[1] + '”, so it may be past your limit of ' + m[2] + ' days.' : 'It was posted ' + m[1] + ', past your limit of ' + m[2] + ' days.';
    if (a.filter === 'location') return n.replace(/the Search area/, 'your search area') + '.';
    if (a.filter === 'duplicate') return n.replace(/^Same role as/, 'It is the same role as') + '.';
    return n.charAt(0).toUpperCase() + n.slice(1) + '.';
  };
  RC.FIT_RANK = { Strong: 4, Good: 3, Marginal: 2, Poor: 1 };
  RC.INT_RANK = { High: 3, Medium: 2, Low: 1 };

  const clone = (v) => JSON.parse(JSON.stringify(v));

  /* ---------- Profile parsing ---------- */
  function sections(md) {
    const out = {}; let cur = null;
    String(md || '').split('\n').forEach((l) => {
      const m = l.match(/^##\s+(.*)$/);
      if (m) { cur = m[1].replace(/\s*\(.*\)$/, '').trim(); out[cur] = []; }
      else if (cur) out[cur].push(l);
    });
    return out;
  }
  const bullets = (lines) => {
    const out = [];
    (lines || []).forEach((l) => {
      const m = l.match(/^\s*-\s+(.*)$/);
      if (m) out.push(m[1]);
      else if (out.length && /^\s{2,}\S/.test(l)) out[out.length - 1] += ' ' + l.trim();
    });
    return out;
  };
  const rows = (lines) => (lines || []).filter((l) => /^\|/.test(l) && !/^\|[\s:|-]+\|$/.test(l)).map((l) => l.split('|').slice(1, -1).map((c) => c.trim())).slice(1);
  function blocks(lines) {
    const out = []; let cur = null;
    (lines || []).forEach((l) => {
      const m = l.match(/^###\s+(.*)$/);
      if (m) { cur = { head: m[1], lines: [] }; out.push(cur); }
      else if (cur) cur.lines.push(l);
    });
    return out;
  }
  const field = (lines, name) => { const l = lines.find((x) => x.startsWith('**' + name + ':**')); return l ? l.split(':**')[1].trim() : ''; };

  function parseProfile(data) {
    const p = data.profile || {};
    const s = sections(p['master-profile.md']);
    const cv = sections(data.cv);
    const projectNotes = String(p['projects.md'] || '').split(/^## /m).slice(1).map((b) => {
      const [name, ...rest] = b.split('\n');
      return { name: name.trim(), body: rest.join('\n').trim() };
    });
    const answers = [];
    let group = '';
    String(p['form-answers.yml'] || '').split('\n').forEach((l) => {
      let m;
      if (!l.trim() || /^schema:/.test(l)) return;
      if ((m = l.match(/^(\w+):\s*\{(.*)\}\s*$/))) {
        group = m[1];
        m[2].split(/,\s*(?=\w+:)/).forEach((kv) => {
          const i = kv.indexOf(':');
          answers.push({ key: group + ' · ' + kv.slice(0, i).trim().replace(/_/g, ' '), value: kv.slice(i + 1).trim().replace(/^"|"$/g, '') });
        });
      } else if ((m = l.match(/^(\w+):\s*$/))) group = m[1];
      else if ((m = l.match(/^\s+(\w+):\s*(.*)$/))) answers.push({ key: group + ' · ' + m[1].replace(/_/g, ' '), value: m[2].replace(/^"|"$/g, '') });
      else if ((m = l.match(/^(\w+):\s*(.*)$/))) answers.push({ key: m[1].replace(/_/g, ' '), value: m[2].replace(/^"|"$/g, '') });
    });
    const contactRows = rows(s['Contact']);
    const contact = {};
    ['Name', 'Email', 'Phone', 'Location', 'LinkedIn', 'GitHub', 'Work rights'].forEach((k) => {
      const r = contactRows.find((x) => x[0] === k); contact[k] = r ? r[1] : '';
    });
    return {
      exists: Object.keys(p).length > 0,
      contact,
      headlines: rows(s['Headlines']).map((r) => ({ track: r[0], headline: r[1] })),
      summary: '',
      experience: blocks(s['Experience']).map((b) => {
        const [employer, place] = b.head.split(' — ');
        return { employer, place: place || '', dates: field(b.lines, 'Dates'), title: field(b.lines, 'Canonical title'), variants: field(b.lines, 'Approved variants'), bullets: bullets(b.lines) };
      }),
      projects: bullets(s['Projects']).map((t) => {
        const m = t.match(/^\*\*(.+?)\*\*\s*—\s*(.*)$/);
        return m ? { name: m[1], text: m[2] } : { name: t, text: '' };
      }),
      projectNotes,
      education: blocks(s['Education']).map((b) => ({ head: b.head, dates: field(b.lines, 'Dates'), bullets: bullets(b.lines) })),
      skills: (s['Key Skills keyword pool'] || s['Key Skills'] || []).join(' ').split(',').map((x) => x.trim()).filter(Boolean),
      technical: bullets(cv['Technical Skills']).map((t) => t.replace(/\*\*/g, '')),
      neverClaim: bullets(s['Facts that are NOT available']),
      writing: bullets(sections('## x\n' + String(p['writing-preferences.md'] || ''))['x']),
      phrasing: String(p['phrasing-bank.md'] || '').replace(/^# .*\n+/, ''),
      answers,
      cv: data.cv || '',
      cvFile: '',
      evidence: [],
      privateNotes: [],
      history: Object.keys(p).map((f, i) => ({ file: f, at: data.today, why: 'Imported', text: p[f], version: i + 1 }))
    };
  }

  /* ---------- load ---------- */
  RC.load = function (data) {
    const extra = window.RC_EXTRA || {};
    const settings = clone(data.settings || {});
    const sources = (settings.sources || []).map((s) => Object.assign({ enabled: s.enabled !== false }, s));
    const tracks = (settings.tracks || []).map((name) => ({ name, searching: true, roles: (extra.roles || {})[name] || [], positioning: (extra.positioning || {})[name] || null }));
    const apps = data.applications.map((a, i) => {
      const app = clone(a);
      app.key = 'a' + (i + 1);
      app.documents = app.documents || {};
      app.events = app.events || [];
      app.contacts = app.contacts || [];
      app.gaps = app.gaps || [];
      app.attached = {};
      app.history = [];
      app.versions = (data.scenario === 'daily' && extra.versions && extra.versions[app.company]) ? clone(extra.versions[app.company]) : [];
      if (data.scenario !== 'new' && extra.preparation && app.company === extra.preparation.company) app.preparation = clone(extra.preparation);
      if (data.scenario !== 'new' && extra.details && extra.details[app.company]) Object.assign(app, clone(extra.details[app.company]));
      return app;
    });
    const state = RC.state = {
      scenario: data.scenario,
      today: data.today,
      now: data.now,
      tz: data.timezone,
      followUpDays: data.follow_up_days || 10,
      owner: data.owner || '',
      settings,
      sources,
      tracks,
      apps,
      profile: parseProfile(data),
      nextKey: apps.length + 1,
      undo: [],
      guardrails: { profile: 'ask', form_answers: 'ask', applications: 'ask', documents: 'ask', tracks: 'ask', settings: 'ask' },
      accepted: {},
      search: Object.assign({ places: [], remote: 'in-country', preferred_place: '' }, settings.search_area || {}),
      prefs: { arrangement: [], salary: '', visa: false, visaMonths: '', fit: 'Marginal', interest: 'Any', must: '', nice: '', avoid: '', rulesOut: '' },
      rules: Object.assign({ max_posting_age_days: '', expiry_warning_days: 5, max_contract_months: '', ambiguous_age_labels: {}, max_applicants: {} }, settings.search_rules || {}),
      docLimits: { pages: settings.resumePageTarget || 2, letterMin: settings.letterWordMin || 150, letterMax: settings.letterWordCap || 350, skillsMin: settings.keySkillsMin || 8, skillsMax: settings.keySkillsMax || 12 },
      reminders: { followUpDays: data.follow_up_days || 10, deadlines: 'off', followups: 'off', interviews: 'off', assessments: 'off' },
      machine: { editor: 'vim', workspace: '~/Rolecall', downloads: '~/Downloads', lastBackup: '' },
      updates: { automatic: null, checked: '', version: '1.0.0' },
      downloaded: {},
      unread: [],
      notices: [],
      handoff: null,
      client: data.scenario === 'new' ? null : { name: String((extra.client || {}).name || 'claude-code').replace(/^claude-code$/, 'Claude Code'), at: data.today },
      nextEvent: 1,
      doneToday: []
    };
    state.apps.forEach((a) => a.events.forEach((e) => { e.id = 'e' + state.nextEvent++; }));
    return state;
  };

  /* ---------- derived facts ---------- */
  const S = () => RC.state;
  RC.app = (key) => S().apps.find((a) => a.key === key);
  RC.localDay = (at) => D.fromStamp(at, S().tz);
  /* The history is only ever added to. "Recorded by mistake" adds an entry marked corrects, and the entry before it stops counting. */
  RC.log = (a) => a.status_log.reduce((out, l) => { if (l.corrects) out.pop(); else out.push(l); return out; }, []);
  RC.beforeThis = (a) => { const l = RC.log(a); return l.length > 1 && l[l.length - 1].status === a.status ? l[l.length - 2].status : null; };
  RC.lastMove = (a) => { const l = RC.log(a); return l.length ? l[l.length - 1] : null; };
  RC.statusDay = (a) => RC.localDay((RC.lastMove(a) || {}).at) || a.added;
  RC.reached = (a, status) => a.status === status || RC.log(a).some((l) => l.status === status);
  RC.sentLog = (a) => RC.log(a).find((l) => l.status === 'Applied') || RC.log(a).find((l) => SENT.includes(l.status));
  RC.wasSent = (a) => SENT.includes(a.status) || RC.log(a).some((l) => SENT.includes(l.status));
  RC.sentDay = (a) => { const l = RC.sentLog(a); return l ? RC.localDay(l.at) : null; };
  RC.isFiltered = (a) => a.status === 'Dismissed' && !!a.filter;
  RC.isActive = (a) => !['Rejected', 'Withdrawn', 'Dismissed'].includes(a.status);

  RC.group = (a) => {
    if (a.status === 'Lead') return 'leads';
    if (a.status === 'Shortlisted' || a.status === 'Draft') return 'preparing';
    if (a.status === 'Applied') return 'waiting';
    if (a.status === 'Interviewing' || a.status === 'Offer' || a.status === 'Accepted') return 'talking';
    if (a.status === 'Rejected' || a.status === 'Withdrawn') return 'closed';
    return RC.isFiltered(a) ? 'filtered' : 'dismissed';
  };

  /* Follow-up due: the glossary's rule. */
  RC.followUp = (a) => {
    if (a.status !== 'Applied' && a.status !== 'Interviewing') return null;
    const base = RC.lastContact(a);
    if (!base) return null;
    if (a.next_step && a.next_step.at.slice(0, 10) >= S().today) return null;
    if (a.status === 'Interviewing' && a.events.some((e) => !e.outcome && (e.at || '').slice(0, 10) >= S().today)) return null;
    const due = D.add(base, S().followUpDays);
    return { due, isDue: due <= S().today, base };
  };

  /* An interview is still going for 90 minutes after it starts, or may be running late. Its briefing stays the next thing to open. */
  const minutes = (t) => Number(t.slice(0, 2)) * 60 + Number(t.slice(3, 5));
  RC.underway = (x) => { if (x.kind !== 'interview' || !x.time || x.day !== S().today) return false; const n = minutes(S().now.slice(11, 16)) - minutes(x.time); return n >= 0 && n < 90; };
  /* Has this booked moment gone by? A day with no time passes at midnight. */
  RC.passed = (x) => !RC.underway(x) && ( x.day < S().today || (x.day === S().today && !!x.time && x.time <= S().now.slice(11, 16)));

  /* Everything dated on one Application, from today on, plus overdue booked work. */
  RC.dated = (a) => {
    const out = [];
    const today = S().today;
    if (a.status === 'Interviewing' || a.status === 'Offer') {
      a.events.forEach((e) => {
        const day = (e.at || '').slice(0, 10);
        if (!day || e.outcome) return;
        out.push({ app: a, kind: e.kind === 'assessment' ? 'assessment' : e.kind === 'other' ? 'step' : 'interview', day, time: e.at.length > 10 ? e.at.slice(11, 16) : '', title: e.title, place: e.place, event: e });
        /* Some dates carry work due before them, or after. It shows on Today in its own right. */
        if (e.deadline) out.push({ app: a, kind: 'step', day: e.deadline, time: '', title: 'Due for ' + e.title, place: '', deadline: true });
      });
    }
    if (a.next_step && !['Rejected', 'Withdrawn', 'Dismissed', 'Accepted'].includes(a.status)) {
      const day = a.next_step.at.slice(0, 10);
      const time = a.next_step.at.length > 10 ? a.next_step.at.slice(11, 16) : '';
      const match = out.find((x) => x.day === day && x.time === time);
      if (!match) {
        const reply = a.status === 'Offer';
        const sendWork = /^send/i.test(a.next_step.what);
        out.push({ app: a, kind: reply ? 'reply' : sendWork ? 'send' : time ? 'interview' : 'step', day, time, title: a.next_step.what, place: '' });
      }
    }
    if (UNSENT.includes(a.status) && a.closes) out.push({ app: a, kind: 'closes', day: a.closes, time: '', title: a.status === 'Draft' ? 'Application closes' : a.status === 'Shortlisted' ? 'Closes. Not drafted yet' : 'Ad closes. Not decided yet', place: '' });
    return out.filter((x) => x.day >= today || x.kind !== 'closes').sort((x, y) => (x.day + (x.time || '99')).localeCompare(y.day + (y.time || '99')));
  };
  /* After you accept, the jobs you had saved by then stop asking for anything. An interview still booked stays, because they expect you. */
  RC.won = () => S().apps.find((a) => a.status === 'Accepted') || null;
  RC.over = (a) => { const w = RC.won(); return !!w && a !== w && (a.added || '') <= RC.statusDay(w); };
  RC.offers = () => S().apps.filter((a) => a.status === 'Offer' && !RC.over(a)).sort((x, y) => ((x.next_step || {}).at || '9').localeCompare((y.next_step || {}).at || '9') || x.company.localeCompare(y.company));
  RC.agenda = () => S().apps.filter(RC.isActive).flatMap(RC.dated).filter((x) => !RC.over(x.app) || (x.kind === 'interview' && !RC.passed(x))).sort((x, y) => (x.day + (x.time || '99')).localeCompare(y.day + (y.time || '99')) || x.app.company.localeCompare(y.app.company));
  /* Booked for a job that has since ended. */
  RC.calledOff = (a) => ['Rejected', 'Withdrawn', 'Dismissed'].includes(a.status);
  /* Once you accept, these still expect to hear from you. */
  RC.stillOpen = (won) => S().apps.filter((a) => a !== won && RC.over(a) && ['Offer', 'Interviewing', 'Applied'].includes(a.status)).sort((x, y) => ['Offer', 'Interviewing', 'Applied'].indexOf(x.status) - ['Offer', 'Interviewing', 'Applied'].indexOf(y.status) || x.company.localeCompare(y.company));
  RC.unsentLeft = (won) => S().apps.filter((a) => a !== won && UNSENT.includes(a.status) && RC.over(a));
  RC.expired = () => S().apps.filter((a) => !RC.over(a) && UNSENT.includes(a.status) && a.closes && a.closes < S().today);
  RC.followUps = () => S().apps.filter((a) => !RC.over(a)).map((a) => ({ a, f: RC.followUp(a) })).filter((x) => x.f && x.f.isDue).sort((x, y) => x.f.due.localeCompare(y.f.due));
  /* A Lead's ad passes your own age limit soon. The day it does, a sweep would skip it. */
  RC.ageLeft = (a) => {
    const r = S().rules, max = Number(r.max_posting_age_days), warn = Number(r.expiry_warning_days);
    if (!max || !warn || a.status !== 'Lead' || !a.posted) return null;
    const left = D.diff(D.add(a.posted, max - 1), S().today);
    return left >= 1 && left <= warn ? left : null;
  };
  RC.nextDated = (a) => RC.dated(a).find((x) => !RC.passed(x)) || null;
  /* Days since either side last did something. */
  /* An interview you recorded, and work you sent, are contact too. */
  RC.lastContact = (a) => [RC.statusDay(a), a.followed_up].concat(a.events.filter((e) => e.outcome && e.at).map((e) => e.at.slice(0, 10)), a.history.filter((h) => /^Done: /.test(h.text)).map((h) => h.day)).filter((d) => d && d <= S().today).sort().pop();

  /* Documents */
  RC.needsLetter = (a) => a.cover_letter_requirement !== 'omitted';
  RC.docState = (a, slot) => {
    if (a.attached[slot]) return 'attached';
    const key = slot === 'resume' ? 'resume' : 'cover_letter';
    if (!a.documents[key]) return 'missing';
    return a.built ? 'built' : 'written';
  };
  RC.isReady = (a) => ['resume', 'cover'].every((s) => (s === 'cover' && !RC.needsLetter(a)) || ['built', 'attached'].includes(RC.docState(a, s)));
  RC.fileName = (a, slot) => a.attached[slot] || (S().owner || 'Owner') + ' ' + (slot === 'resume' ? 'Resume' : '') + (slot === 'resume' ? ' ' : '') + a.company + ' ' + a.title + (slot === 'cover' ? ' Cover Letter' : '') + '.pdf';

  const norm = (s) => String(s || '').toLowerCase().replace(/\(.*?\)/g, '').replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
  RC.duplicateOf = (company, title, except) => {
    if (!norm(company) || !norm(title)) return null;
    return S().apps.find((a) => a.key !== except && norm(a.company) === norm(company) && norm(a.title) === norm(title)) || null;
  };
  /* The same check for a whole list, in one pass. */
  RC.duplicates = () => {
    const seen = {}, out = {};
    S().apps.forEach((a) => { const k = norm(a.company) + '|' + norm(a.title); (seen[k] = seen[k] || []).push(a); });
    Object.values(seen).forEach((l) => { if (l.length > 1) l.forEach((a) => { out[a.key] = l.find((x) => x !== a); }); });
    return out;
  };

  /* The figure they offered. Recorded by the owner, or found in the owner's own note and offered back. */
  RC.offerInNote = (a) => {
    if (a.status !== 'Offer' || a.offer_pay) return null;
    const line = String(a.documents.notes || '').split('\n').find((l) => /offer/i.test(l) && /\$\s?\d{2,3},\d{3}/.test(l));
    return line ? { pay: Number(line.match(/\$\s?(\d{2,3},\d{3})/)[1].replace(',', '')), line: line.replace(/^[-\s]+/, '') } : null;
  };

  /* Stats, following the glossary. */
  RC.stats = (track) => {
    const all = S().apps.filter((a) => !track || a.track === track);
    const sent = all.filter(RC.wasSent);
    const cutoff = D.add(S().today, -S().followUpDays);
    const eligible = sent.filter((a) => (RC.sentDay(a) || S().today) <= cutoff);
    const responded = eligible.filter((a) => ['Interviewing', 'Offer', 'Accepted'].some((s) => RC.reached(a, s)));
    return { all, sent, eligible, responded, tooRecent: sent.length - eligible.length, rate: eligible.length ? Math.round(responded.length / eligible.length * 100) : null };
  };

  /* ---------- changes, each with an inverse ---------- */
  RC.change = function (label, apply) {
    const undo = apply();
    /* A demonstration of a refused save: the change is taken back, and can be tried again. */
    if (RC.trouble && RC.trouble !== 'locked') {
      undo();
      const why = RC.trouble;
      if (why === 'full') RC.trouble = null;
      return RC.failedNow = { label, failed: why, retry: () => RC.change(label, apply) };
    }
    const entry = { label, undo, id: Date.now() + Math.random() };
    S().undo.push(entry);
    if (S().undo.length > 30) S().undo.shift();
    return entry;
  };
  RC.undo = function (id) {
    const list = S().undo;
    const i = id == null ? list.length - 1 : list.findIndex((e) => String(e.id) === String(id));
    if (i < 0) return null;
    const [e] = list.splice(i, 1);
    e.undo();
    S().doneToday = S().doneToday.filter((x) => x.id !== e.id);
    return e;
  };

  const stamp = () => S().today + 'T' + S().now.slice(11, 16);

  RC.move = function (keys, status, extra) {
    extra = extra || {};
    const apps = keys.map(RC.app).filter(Boolean);
    const label = apps.length === 1
      ? (status === 'Dismissed' ? 'Dismissed ' + apps[0].company : status === 'Applied' ? 'Recorded that you applied to ' + apps[0].company : 'Changed ' + apps[0].company + ' to ' + status)
      : (status === 'Dismissed' ? 'Dismissed ' + RC.plural(apps.length, 'application') : 'Changed ' + apps.length + ' to ' + status);
    return RC.change(label, () => shift(apps, status, extra));
  };
  function shift(apps, status, extra) {
    const before = apps.map((a) => ({ a, status: a.status, status_log: a.status_log.slice(), filter: a.filter, sent: a.sent, sentCopy: a.sentCopy, next_step: a.next_step, close_reason: a.close_reason, saidNo: a.saidNo, employer_id: a.employer_id, offer_pay: a.offer_pay, heldStep: a.heldStep, documents: a.documents, events: a.events.slice(), history: a.history.slice() }));
    apps.forEach((a) => {
      const from = a.status;
      a.status = status;
      a.status_log = a.status_log.concat({ status, at: extra.day || stamp() });
      if (status !== 'Dismissed') { a.filter = null; }
      /* An offer's next step is your reply, and only you know the date. What was booked before stays, as a date of its own. */
      if (status === 'Offer' && from !== 'Offer') {
        const n = a.next_step;
        if (n && n.what !== 'Follow up' && !a.events.some((e) => e.at === n.at)) a.events = a.events.concat({ id: 'e' + S().nextEvent++, kind: /^send/i.test(n.what) ? 'assessment' : 'interview', title: n.what, at: n.at, place: '', people: '', outcome: '', fromStep: true });
        a.heldStep = n; a.next_step = null;
      }
      if (from === 'Offer' && status === 'Interviewing' && !extra.next) a.next_step = null;
      if (extra.next) a.next_step = extra.next;
      if (extra.event) a.events = a.events.concat(Object.assign({ id: 'e' + S().nextEvent++ }, extra.event));
      if (extra.offerPay) a.offer_pay = extra.offerPay;
      if (status === 'Applied') {
        a.sent = true;
        a.sentCopy = { resume: a.documents.resume || '', cover: a.documents.cover_letter || '', files: ['resume', 'cover'].filter((s) => ['built', 'attached'].includes(RC.docState(a, s))).map((s) => RC.fileName(a, s)), day: extra.day || S().today };
        if (extra.employerId) a.employer_id = extra.employerId;
        if (extra.note) { a.documents = Object.assign({}, a.documents, { notes: (a.documents.notes ? a.documents.notes.trim() + '\n' : '') + '- ' + D.short(S().today) + ': ' + extra.note + '\n' }); }
      }
      if (status === 'Rejected' || status === 'Withdrawn') { a.close_reason = extra.reason || null; a.saidNo = !!extra.saidNo; a.heldStep = a.next_step; a.next_step = null; }
    });
    return () => before.forEach((b) => { const app = b.a, was = Object.assign({}, b); delete was.a; Object.assign(app, was); });
  }
  /* The end of a search: withdraw what you sent, dismiss what you did not, and one Undo for all of it. */
  RC.closeSearch = (won) => {
    const sent = RC.stillOpen(won), unsent = RC.unsentLeft(won);
    return RC.change('Closed the search', () => {
      const a = shift(sent, 'Withdrawn', { reason: 'took-offer' }), b = shift(unsent, 'Dismissed', {});
      return () => { b(); a(); };
    });
  };

  /* A slip is put right by adding to the history, never by editing it. Everything changed since stays. */
  RC.correct = (a) => {
    const wrong = a.status, back = RC.beforeThis(a);
    return RC.change('Put ' + a.company + ' back to ' + back + ': ' + wrong + ' was a mistake', () => {
      const b = { status: a.status, status_log: a.status_log, sent: a.sent, sentCopy: a.sentCopy, next_step: a.next_step, close_reason: a.close_reason, heldStep: a.heldStep, events: a.events };
      a.status = back;
      a.status_log = a.status_log.concat({ status: back, at: stamp(), corrects: wrong });
      if (!RC.wasSent(a)) { a.sent = false; a.sentCopy = null; }
      if (wrong === 'Rejected' || wrong === 'Withdrawn') { a.close_reason = null; if (!a.next_step && a.heldStep) a.next_step = a.heldStep; }
      if (wrong === 'Offer') { a.next_step = a.heldStep || null; a.events = a.events.filter((e) => !e.fromStep); }
      return () => Object.assign(a, b);
    });
  };

  const tagged = (entry, keys) => { if (!entry.failed) entry.follow = keys; return entry; };
  /* The follow-up recorded today, if it can still be undone on its own. */
  RC.followedToday = (a) => a.followed_up === S().today ? S().undo.slice().reverse().find((e) => e.follow && e.follow.length === 1 && e.follow[0] === a.key) || {} : null;
  RC.recordFollowUp = (a, how) => tagged(RC.change('Recorded a follow-up with ' + a.company, () => {
    const before = a.followed_up, hist = a.history.slice(), next = a.next_step;
    a.followed_up = S().today;
    if (next && next.what === 'Follow up') a.next_step = null;
    a.history = a.history.concat({ day: S().today, text: 'Followed up' + (how ? ' ' + how : '') });
    return () => { a.followed_up = before; a.history = hist; a.next_step = next; };
  }), [a.key]);
  RC.recordFollowUps = (list) => RC.change('Recorded ' + list.length + ' follow-ups', () => {
    const before = list.map((a) => ({ a, f: a.followed_up, h: a.history.slice(), n: a.next_step }));
    list.forEach((a) => { a.followed_up = S().today; a.history = a.history.concat({ day: S().today, text: 'Followed up' }); if (a.next_step && a.next_step.what === 'Follow up') a.next_step = null; });
    return () => before.forEach((b) => Object.assign(b.a, { followed_up: b.f, history: b.h, next_step: b.n }));
  });

  RC.setField = (a, name, value, label) => RC.change(label || 'Changed ' + a.company, () => {
    const before = a[name];
    a[name] = value;
    return () => { a[name] = before; };
  });

  /* Events and next step travel together: editing one must not leave the other stale. */
  RC.reschedule = function (a, item, day, time) {
    const at = day + (time ? 'T' + time : '');
    return RC.change('Rescheduled “' + item.title + '” with ' + a.company + ' to ' + D.withDay(day) + (time ? ', ' + time : ''), () => {
      const events = JSON.stringify(a.events), next = a.next_step && Object.assign({}, a.next_step), hist = a.history.slice();
      const oldAt = item.day + (item.time ? 'T' + item.time : '');
      if (item.event) { const e = a.events.find((x) => x.id === item.event.id); if (e) e.at = at; }
      if (a.next_step && a.next_step.at === oldAt) a.next_step = Object.assign({}, a.next_step, { at });
      a.history = a.history.concat({ day: S().today, text: 'Rescheduled “' + item.title + '” from ' + D.short(item.day) + (item.time ? ' ' + item.time : '') + ' to ' + D.short(day) + (time ? ' ' + time : '') });
      return () => { a.events = JSON.parse(events); a.next_step = next; a.history = hist; };
    });
  };

  RC.addApplication = function (fields) {
    const key = 'a' + S().nextKey++;
    const app = Object.assign({
      key, company: '', title: '', track: (S().tracks[0] || {}).name || '', status: 'Lead', status_log: [{ status: 'Lead', at: stamp() }],
      fit: null, interest: null, source: 'by hand', location: null, arrangement: null, about: null, filter: null, added: S().today,
      documents: {}, events: [], contacts: [], gaps: [], attached: {}, history: [], versions: [], fit_evidence: '', closes: null, posted: null, url: null, next_step: null,
      cover_letter_requirement: null, built: false, sent: false, id: 'new/' + key
    }, fields);
    const entry = RC.change('Added ' + app.company + ' as a Lead', () => {
      S().apps.unshift(app);
      return () => { S().apps = S().apps.filter((x) => x.key !== app.key); };
    });
    return { app, entry };
  };
})(window.RC);
