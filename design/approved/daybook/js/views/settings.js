/* Settings: one directory that shows what each page is set to. Changes save as you make them. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui;
  const S = () => RC.state;
  const filters = { type: '', kind: '' };
  const checking = {};
  let client = 'claude';

  const GUARDS = [
    ['profile', 'Profile', 'Your Profile and the facts in it.', 'change your Profile and the facts in it'],
    ['form_answers', 'Form answers', 'The answers you reuse on application forms.', 'change or remove the answers you reuse on application forms'],
    ['applications', 'Applications', 'Details, Status, Interest, notes and events, and dismissing by a search rule.', 'change an application’s details, Status, Interest, notes and events, or dismiss it'],
    ['documents', 'Documents and files', 'Deleting a document or CV, attaching and removing files, bringing back earlier versions.', 'delete a document, replace or remove an attached file, or bring back an earlier version'],
    ['tracks', 'Tracks', 'Your Tracks, their role families and how each presents you.', 'add, change or delete your Tracks and role families'],
    ['settings', 'Search and settings', 'Where and how Rolecall searches, job boards, document limits and the Template.', 'change where and how Rolecall searches, your job boards and document limits']
  ];
  const MODES = [['block', 'Block'], ['ask', 'Ask each time'], ['allow', 'Allow']];

  const change = (label, obj, key, value) => RC.change(label, () => { const before = obj[key]; obj[key] = value; return () => { obj[key] = before; }; });
  const saved = (e) => UI.done(e, 'Saved: ' + e.label.charAt(0).toLowerCase() + e.label.slice(1) + '.');

  const guardSummary = () => { const v = Object.values(S().guardrails); return v.every((x) => x === v[0]) ? 'All ' + MODES.find((m) => m[0] === v[0])[1].toLowerCase() : v.filter((x) => x === 'block').length + ' blocked, ' + v.filter((x) => x === 'ask').length + ' ask'; };
  const enabled = () => S().sources.filter((s) => s.enabled).length;

  /* The first two groups work on their own. The last exists only for people who use an AI client. */
  const PAGES = () => [
    ['Your job search', [['tracks', 'Tracks', S().tracks.map((t) => t.name).join(', ') || 'None yet'], ['reminders', 'Reminders', 'Follow up after ' + S().followUpDays + ' days']]],
    ['This computer', [['appearance', 'Appearance', (RC.prefs.theme === 'system' ? 'Matches the system' : RC.prefs.theme === 'dark' ? 'Dark' : 'Light')], ['folders', 'Folders and editor', S().machine.editor || 'System default'], ['backup', 'Backup and export', S().machine.lastBackup ? 'Backed up today' : 'No backup this session'], ['updates', 'Updates', S().updates.found ? S().updates.found.version + ' is ready' : 'Version ' + S().updates.version]]],
    ['What your AI uses', [['ai', 'About your AI', 'What it can read'], ['connect', 'Connect your AI', S().client ? S().client.name : 'Not connected'], ['guardrails', 'What it may change', guardSummary()], ['job-search', 'Job search', (S().search.places[0] || 'Everywhere') + (S().search.places.length > 1 ? ' and ' + (S().search.places.length - 1) + ' more' : '')], ['boards', 'Job boards', enabled() + ' of ' + S().sources.length + ' on'], ['limits', 'Ads to skip', S().rules.max_posting_age_days ? 'Older than ' + S().rules.max_posting_age_days + ' days' : 'No age limit'], ['documents', 'Document limits', S().docLimits.pages + '-page resume']], true]
  ];
  let aiOpen = null;

  const item = (title, why, control, cls) => '<div class="setting ' + (cls || '') + '"><div><h3>' + title + '</h3>' + (why ? '<p>' + why + '</p>' : '') + '</div><div class="setting-control">' + control + '</div></div>';
  const num = (id, value, unit, obj, key, label, opts) => '<span class="num-field"><input class="input num" type="number" min="' + ((opts || {}).min || 0) + '" max="' + ((opts || {}).max || 100000) + '" id="' + id + '" value="' + esc(value) + '" data-change="set-num" data-obj="' + obj + '" data-key="' + key + '" data-label="' + esc(label) + '" data-focus="' + id + '" aria-label="' + esc(label) + '"><span>' + unit + '</span></span>';
  const seg = (name, legend, choices, value, obj, key) => UI.segmented(name, legend, choices, value, 'data-change="set-choice" data-obj="' + obj + '" data-key="' + key + '" data-label="' + esc(legend) + '"');
  const textIn = (id, value, ph, obj, key, label) => '<input class="input" id="' + id + '" value="' + esc(value) + '" placeholder="' + esc(ph) + '" data-change="set-text" data-obj="' + obj + '" data-key="' + key + '" data-label="' + esc(label) + '" data-focus="' + id + '" aria-label="' + esc(label) + '">';
  const sw = (checked, action, data, label, on) => '<label class="switch"><input type="checkbox" role="switch" data-change="' + action + '" ' + data + (checked ? ' checked' : '') + '><span aria-hidden="true"></span><em>' + (checked ? on || 'On' : 'Off') + '<span class="sr">, ' + esc(label) + '</span></em></label>';

  /* What a search can be told. Job search sets these for everything; a Track can have its own. Each is [name, why, control]. */
  const PARTS = {
    thresholds: (o) => [['Lowest Fit to keep', 'How well a role matches your Profile.', seg(o.id + 'minfit', 'Lowest Fit to keep', ['Poor', 'Marginal', 'Good', 'Strong'], o.p.fit, o.po, 'fit')],
      ['Lowest Interest to keep', 'How much you want it.', seg(o.id + 'minint', 'Lowest Interest to keep', ['Any', 'Low', 'Medium', 'High'], o.p.interest, o.po, 'interest')]],
    location: (o) => [['Places', 'Only roles in these places count. Leave empty for everywhere.', '<ul class="chips">' + o.s.places.map((x, i) => '<li>' + esc(x) + '<button type="button" data-action="place-remove" data-obj="' + o.so + '" data-i="' + i + '" data-focus="' + o.id + 'pl-' + i + '" aria-label="Remove ' + esc(x) + '">' + icon('x') + '</button></li>').join('') + '</ul><form class="inline-add" data-submit="place-add" data-obj="' + o.so + '"><input class="input" placeholder="Add a place" aria-label="Add a place" data-focus="' + o.id + 'pl-add"><button class="btn" type="submit">Add</button></form>'],
      ['Preferred place', 'Listed first. It never hides a role.', seg(o.id + 'pref-place', 'Preferred place', [['', 'None']].concat(o.s.places.map((x) => [x, x])), o.s.preferred_place, o.so, 'preferred_place')],
      ['Remote roles', 'Which remote roles count.', seg(o.id + 'remote', 'Remote roles', [['in-places', 'In my places'], ['in-country', 'In my country'], ['anywhere', 'Anywhere'], ['none', 'None']], o.s.remote, o.so, 'remote')]],
    arrangement: (o) => [['Work arrangement', 'None chosen means any.', ['on-site', 'hybrid', 'remote'].map((v) => '<label class="toggle-chip"><input type="checkbox" data-change="arr-toggle" data-obj="' + o.po + '" data-v="' + v + '" data-focus="' + o.id + 'arr-' + v + '"' + (o.p.arrangement.includes(v) ? ' checked' : '') + '><span>' + v.charAt(0).toUpperCase() + v.slice(1) + '</span></label>').join('')]],
    salary: (o) => [['Salary you want', 'In your own words. Leave empty for no limit.', textIn(o.id + 'salary', o.p.salary, 'At least AUD 140,000 a year', o.po, 'salary', 'Salary you want')]],
    sources: (o) => [['Job boards', 'Only these are searched for this Track.', S().sources.map((x, i) => '<label class="toggle-chip"><input type="checkbox" data-change="own-board" data-track="' + esc(o.track) + '" data-v="' + esc(x.name) + '" data-focus="' + o.id + 'bd-' + i + '"' + (o.boards.includes(x.name) ? ' checked' : '') + '><span>' + esc(RC.sourceName(x.name)) + '</span></label>').join('') || '<span class="muted">No job boards yet.</span>']],
    search: (o) => [['Must have', 'Every role has to meet this.', textIn(o.id + 'must', o.p.must, 'Australian work rights', o.po, 'must', 'Must have')],
      ['Nice to have', 'Ranks a role higher.', textIn(o.id + 'nice', o.p.nice, 'A product team with shared on-call', o.po, 'nice', 'Nice to have')],
      ['Avoid', 'Ranks a role lower.', textIn(o.id + 'avoid', o.p.avoid, 'Frequent travel', o.po, 'avoid', 'Avoid')],
      ['Rules a role out', 'The role is dropped.', textIn(o.id + 'rulesout', o.p.rulesOut, 'Mandatory relocation', o.po, 'rulesOut', 'Rules a role out')]]
  };
  /* The same answers in a few words, for a Track that has not changed them. */
  const REMOTE = { 'in-places': 'remote in those places', 'in-country': 'remote in your country', anywhere: 'remote anywhere', none: 'no remote' };
  const inWords = {
    thresholds: () => S().prefs.fit + ' fit, ' + (S().prefs.interest === 'Any' ? 'any' : S().prefs.interest) + ' Interest',
    location: () => (S().search.places.join(', ') || 'Everywhere') + '; ' + REMOTE[S().search.remote],
    arrangement: () => S().prefs.arrangement.join(', ') || 'Any',
    salary: () => S().prefs.salary || 'No limit',
    sources: () => S().sources.filter((x) => x.enabled).map((x) => RC.sourceName(x.name)).join(', ') || 'None on',
    search: () => [S().prefs.must && 'must have ' + S().prefs.must, S().prefs.avoid && 'avoid ' + S().prefs.avoid].filter(Boolean).join('; ') || 'Nothing set'
  };
  const OWN = [['location', 'Places and remote roles'], ['arrangement', 'Work arrangement'], ['salary', 'Salary you want'], ['sources', 'Job boards'], ['thresholds', 'Lowest Fit and Interest'], ['search', 'What to look for']];
  const pick = (id, label) => '<button type="button" class="btn" data-action="pick-folder" data-to="' + id + '" data-focus="pk-' + id + '">' + label + '</button>';
  const list = (l) => '<ul class="say-list">' + l.map((x) => '<li>' + x + '</li>').join('') + '</ul>';

  const pages = {
    'job-search': () => {
      const o = { s: S().search, p: S().prefs, so: 'search', po: 'prefs', id: '' }, p = S().prefs, F = PARTS;
      return '<p class="intro">Used when your AI client, or a sweep, looks for roles. It never hides what you have already saved.</p>' +
        [].concat(F.location(o), F.arrangement(o), F.salary(o)).map((x) => item(x[0], x[1], x[2])).join('') +
        item('I need visa sponsorship', '', sw(p.visa, 'set-switch', 'data-obj="prefs" data-key="visa" data-label="Visa sponsorship" data-focus="visa"', 'I need visa sponsorship', 'Yes')) +
        (p.visa ? item('Longest contract my visa allows', 'Leave empty if there is no limit.', num('visam', p.visaMonths, 'months', 'prefs', 'visaMonths', 'Longest contract my visa allows')) : '') +
        [].concat(F.thresholds(o), F.search(o)).map((x) => item(x[0], x[1], x[2])).join('') +
        item('Automatic rule-outs', 'An ad that says any of these is dropped. View only here.', (S().settings.blockers || []).length ? '<ul class="plain-list">' + S().settings.blockers.map((b) => '<li>' + esc(b[1].charAt(0).toUpperCase() + b[1].slice(1)) + '</li>').join('') + '</ul>' : '<span class="muted">None. No ad is dropped by itself.</span>');
    },
    boards: () => {
      const list = S().sources.filter((s) => (!filters.type || s.type === filters.type) && (!filters.kind || (s.kind || '') === (filters.kind === 'unset' ? '' : filters.kind)));
      const r0 = S().rules;
      const how = { api: 'Searched automatically', browser: 'Searched by your AI client in a browser', manual: 'Checked by hand' };
      const access = { works: ['ok', 'Reachable'], 'login wall': ['part', 'Needs a sign-in'], 403: ['part', 'Refuses automated visits'], cloudflare: ['part', 'Blocks automated visits'], unknown: ['none', 'Not checked'] };
      return '<p class="intro">Where roles are looked for. Turning one off keeps what you already saved from it.</p>' +
        '<div class="toolbar"><select aria-label="How it is searched" data-change="board-filter" data-key="type" data-focus="bf-type">' + UI.options([['', 'Any method'], ['api', 'Automatic'], ['browser', 'Browser'], ['manual', 'By hand']], filters.type) + '</select><select aria-label="What it is" data-change="board-filter" data-key="kind" data-focus="bf-kind">' + UI.options([['', 'Any kind'], ['company', 'Company board'], ['job_board', 'Job board'], ['unset', 'Not set']], filters.kind) + '</select><span class="count-line">' + list.length + ' of ' + S().sources.length + '</span>' + UI.btn('Add a board', 'board-edit', {}, { kind: 'primary', icon: 'plus', focus: 'board-add' }) + '</div>' +
        (list.length ? '<ul class="boards">' + list.map((s) => {
          const i = S().sources.indexOf(s); const a = access[s.access] || access.unknown;
          return '<li class="' + (s.enabled ? '' : 'off') + '"><div class="board-main"><h3>' + esc(RC.sourceName(s.name)) + '</h3><p class="meta">' + (s.kind === 'company' ? 'Company board' : s.kind === 'job_board' ? 'Job board' : 'Kind not set') + ' · ' + (how[s.type] || s.type) + (s.targets ? ' · ' + RC.plural(s.targets.length, 'company', 'companies') : '') + (r0.max_applicants[s.name] ? ' · up to ' + r0.max_applicants[s.name] + ' applicants' : '') + (s.last_swept ? ' · last searched ' + RC.date.short(s.last_swept) : '') + '</p>' + (s.notes ? '<p class="meta">' + esc(s.notes) + '</p>' : '') +
            '<p class="access"><span class="tag ' + a[0] + '">' + (checking[s.name] ? '<span class="spinner" aria-hidden="true"></span>Checking…' : a[1]) + '</span>' + UI.btn('Check now', 'board-check', { i }, { kind: 'small quiet', disabled: !!checking[s.name], focus: 'chk-' + i, label: 'Check access to ' + s.name + ' (goes online)' }) + UI.btn('Edit', 'board-edit', { i }, { kind: 'small quiet', focus: 'be-' + i, label: 'Edit ' + s.name }) + UI.btn('Remove', 'board-remove', { i }, { kind: 'small quiet', focus: 'br-' + i, label: 'Remove ' + s.name }) + '</p></div>' +
            '<div class="board-side">' + sw(s.enabled, 'board-toggle', 'data-i="' + i + '" data-focus="sw-' + i + '"', 'search ' + s.name, 'Searching') + '</div></li>';
        }).join('') + '</ul>' : UI.empty(S().sources.length ? 'No boards match' : 'No job boards yet', S().sources.length ? 'Change the filters.' : 'Add the places you look for work.', ''));
    },
    limits: () => {
      const r = S().rules;
      return '<p class="intro">Which ads your AI client leaves out when it searches. Roles you already have stay.</p>' +
        item('Skip ads older than', 'Leave empty for no limit. This one works without AI too: a Lead shows a warning as its ad nears the limit. <a href="#/settings/reminders">Change the warning</a>', num('age', r.max_posting_age_days, 'days', 'rules', 'max_posting_age_days', 'Skip ads older than')) +
        item('Longest contract', 'Longer contracts are filtered out.', num('contract', r.max_contract_months, 'months', 'rules', 'max_contract_months', 'Longest contract')) +
        item('Most applicants', 'Only for boards that state a count. <a href="#/settings/boards">Edit a board</a> to add another.', Array.from(new Set(['linkedin'].concat(Object.keys(r.max_applicants).filter((k) => r.max_applicants[k])))).map((k, i) => num(i ? 'applicants-' + i : 'applicants', r.max_applicants[k] || '', 'on ' + RC.sourceName(k), 'applicants', k, 'Most applicants on ' + RC.sourceName(k))).join('')) +
        item('Vague ad ages', 'Some boards only say “30+ days ago”. Choose what to do with each wording.', '<ul class="ages">' + Object.entries(r.ambiguous_age_labels || {}).map(([k, v]) => '<li><span>“' + esc(k) + '”</span>' + UI.segmented('age-' + k.replace(/\W/g, ''), 'Ads that say ' + k, [['keep', 'Keep'], ['discard', 'Skip']], v, 'data-change="age-choice" data-k="' + esc(k) + '"') + '<button type="button" class="btn small quiet" data-action="age-remove" data-k="' + esc(k) + '">Remove</button></li>').join('') + '</ul><form class="inline-add" data-submit="age-add"><input class="input" placeholder="1mo ago" aria-label="Add a wording" data-focus="age-add"><button type="submit" class="btn">Add</button></form>');
    },
    tracks: (name) => {
      if (name) return trackPage(name);
      return '<p class="intro">A Track groups similar roles. Each can search differently.</p>' + (S().tracks.length ? '<ul class="boards">' + S().tracks.map((t, i) => {
        const apps = S().apps.filter((a) => a.track === t.name);
        return '<li class="' + (t.searching ? '' : 'off') + '"><div class="board-main"><h3><a href="#/settings/tracks/' + encodeURIComponent(t.name) + '">' + esc(t.name) + '</a></h3><p class="meta">' + apps.length + ' applications: ' + apps.filter(RC.isActive).length + ' active, ' + apps.filter((a) => a.status === 'Rejected' || a.status === 'Withdrawn').length + ' closed, ' + apps.filter((a) => a.status === 'Dismissed').length + ' dismissed</p><p class="access">' + (i > 0 ? UI.btn('Move up', 'track-up', { i }, { kind: 'small quiet', icon: 'up', focus: 'tu-' + i }) : '') + '</p></div><div class="board-side">' + sw(t.searching, 'track-toggle', 'data-i="' + i + '" data-focus="tt-' + i + '"', 'search for ' + t.name, 'Searching') + '</div></li>';
      }).join('') + '</ul>' : '<p class="muted">No Tracks yet. A Track is optional to begin with.</p>') + unlisted() + UI.btn('Add a Track', 'track-edit', {}, { icon: 'plus', focus: 'tr-add' });
    },
    documents: () => {
      const d = S().docLimits;
      return '<p class="intro">Rolecall warns when a built document falls outside these.</p>' +
        item('Resume length', 'From 1 to 10 pages.', num('pages', d.pages, 'pages at most', 'docLimits', 'pages', 'Resume length', { min: 1, max: 10 })) +
        item('Cover letter length', '', num('lmin', d.letterMin, 'to', 'docLimits', 'letterMin', 'Cover letter minimum words') + num('lmax', d.letterMax, 'words', 'docLimits', 'letterMax', 'Cover letter maximum words')) +
        item('Key skills on a resume', '', num('smin', d.skillsMin, 'to', 'docLimits', 'skillsMin', 'Fewest key skills') + num('smax', d.skillsMax, 'skills', 'docLimits', 'skillsMax', 'Most key skills')) +
        item('Template', 'The design documents are built with.', '<span>The one that ships with Rolecall</span>') +
        item('Making PDFs', 'Needs Pandoc and Typst, two free programs.', '<span class="tag ok">' + icon('check') + 'Both found</span> <span class="muted">(simulated)</span>');
    },
    ai: () => {
      const row = (to, l, why) => '<div><dt>' + (to ? '<a href="#/' + to + '">' + l + '</a>' : l) + '</dt><dd>' + why + '</dd></div>';
      const group = (h, rows) => '<h3>' + h + '</h3><dl class="defs">' + rows.join('') + '</dl>';
      return '<p class="intro">Rolecall has no AI of its own. You can connect one you already use, such as Claude or Codex, to find jobs, judge your fit and write documents.</p>' +
        '<p>Not using AI? <strong>Skip this part</strong>, here and in Profile. ' + (S().client ? '' : 'Nothing is connected, so nothing reads these pages. ') + 'You can still save ads, track applications and attach your own files.</p>' +
        group('To write documents and judge your fit, it reads', [
          row('profile/experience', 'Experience, projects and education', 'What you have done. These and Evidence are the facts a document may use.'),
          row('profile/evidence', 'Evidence', 'Figures and feedback a document may also use.'),
          row('profile/skills', 'Skills', 'What a resume’s skills are chosen from.'),
          row('profile/headlines', 'Headlines and summary', 'Your title line for each Track, and an opening paragraph.'),
          row('profile/writing', 'Writing rules', 'What no document may say, and how it should sound.'),
          row('profile/contact', 'Contact', 'Name, email and phone, for the top of each document.'),
          row('settings/documents', 'Document limits', 'How long a resume or cover letter may be.')]) +
        group('To find jobs, it reads', [
          row('settings/tracks', 'Tracks', 'The roles you want, and how to present you for each.'),
          row('settings/job-search', 'Job search', 'The places, pay and work rights it searches with.'),
          row('settings/boards', 'Job boards', 'Where it looks.'),
          row('settings/limits', 'Ads to skip', 'Which results it leaves out.')]) +
        group('It can also read', [
          row('profile/answers', 'Reusable answers', 'Everything you saved there, such as your address, work rights and declarations.'),
          row('', 'Your applications', 'Their ads, notes and documents.')]) +
        group('Rolecall never shows it', [row('profile/private', 'Private notes', 'Only you see them.')]) +
        group('You control it here', [row('settings/connect', 'Connect your AI', 'Add Rolecall to your AI client.'), row('settings/guardrails', 'What it may change', 'Block it, have it ask, or let it go ahead. This covers changes, not reading.')]);
    },
    guardrails: () => {
      const g = S().guardrails;
      const all = Object.values(g).every((v) => v === g.profile) ? g.profile : '';
      const row = (id, name, covers, value) => item(name, covers, UI.segmented('g-' + id, name, MODES, value, 'data-change="guard" data-g="' + id + '"'));
      return '<p class="intro">What your AI client may change. <strong>Block</strong> refuses it. <strong>Ask each time</strong> has the client ask you first. <strong>Allow</strong> lets it go ahead. Saving Leads and writing documents always goes ahead.</p>' +
        GUARDS.map((x) => row(x[0], x[1], x[2], g[x[0]])).join('') + row('all', 'All six at once', all ? 'You can still change one afterwards.' : 'Mixed now: the six are not all the same.', all) +
        '<h3 class="minor">Always protected</h3><p class="muted">Allow does not lift any of these.</p>' + list([
          '<strong>Links in your Profile.</strong> Rolecall never opens one your AI client added until you have checked it.',
          '<strong>Your Status history.</strong> It only ever grows.',
          '<strong>Your applications.</strong> An AI client can never delete one.',
          '<strong>Backups and Workspaces.</strong> An AI client cannot make, restore or switch them.',
          '<strong>Your newer changes.</strong> An AI client that read an older copy cannot save over them.',
          '<strong>The changes that matter most,</strong> such as deleting a Track. Your AI client has to confirm that you asked. Rolecall cannot check that you did.',
          '<strong>Sending an application.</strong> Your AI client needs your approval before it sends one to an employer.']) +
        '<h3 class="minor">What this cannot stop</h3>' + list(['Some AI clients can answer “Ask each time” by themselves. Only Block rests on Rolecall alone.', 'An AI client that can open your Workspace files can change them without Rolecall.']);
    },
    connect: () => {
      const cmds = { claude: ['Claude Code', 'claude mcp add --scope user rolecall -- rolecall mcp --dir ' + S().machine.workspace], codex: ['Codex', 'codex mcp add rolecall -- rolecall mcp --dir ' + S().machine.workspace], gemini: ['Gemini CLI', 'gemini mcp add --scope user rolecall rolecall mcp --dir ' + S().machine.workspace], opencode: ['opencode', 'opencode mcp add rolecall -- rolecall mcp --dir ' + S().machine.workspace] };
      return '<p class="intro">Optional. Rolecall works fully without one. An AI client can save Leads, assess Fit and write documents.</p>' +
        item('Last connection', '', S().client ? '<span>' + esc(S().client.name) + ' connected on ' + RC.date.short(S().client.at) + '</span>' : '<span class="muted">Nothing has connected yet.</span>') +
        item('Your AI client', '', seg_client(cmds)) +
        item('Add the Rolecall server', 'Run this in a terminal. To switch folders, remove the old entry first.', '<pre class="command" tabindex="0">' + esc(cmds[client][1]) + '</pre>' + UI.btn('Copy command', 'copy', { text: cmds[client][1], what: 'the command' }, { kind: 'primary', icon: 'copy', focus: 'copy-cmd' })) +
        item('Add the Rolecall skill', 'It teaches the client how to use the server.', '<pre class="command" tabindex="0">rolecall plugin install ' + client + '</pre>' + UI.btn('Copy command', 'copy', { text: 'rolecall plugin install ' + client, what: 'the command' }, { icon: 'copy', focus: 'copy-skill' })) +
        item('Then', '', '<span>Start a new session and ask it to list your saved Leads.</span>');
    },
    appearance: () => item('Theme', '', UI.segmented('theme', 'Theme', [['system', 'Match the system'], ['light', 'Light'], ['dark', 'Dark']], RC.prefs.theme, 'data-change="theme"')) +
      item('Text size', 'Everything scales together.', UI.segmented('textsize', 'Text size', [['100', 'Standard'], ['120', 'Large, 120%']], String(RC.prefs.textSize), 'data-change="textsize"')),
    reminders: () => {
      const r = S().reminders;
      const alert = (k, l, why) => item(l, why, '<select class="input alert-when" aria-label="Alert for ' + l.toLowerCase() + '" data-change="set-choice" data-obj="reminders" data-key="' + k + '" data-label="' + l + ' alerts" data-focus="al-' + k + '">' + UI.options([['off', 'Off'], ['0', 'At the time'], ['15', '15 minutes before'], ['60', '1 hour before'], ['1440', '1 day before']], r[k]) + '</select>');
      return '<p class="intro">When Rolecall reminds you on this computer.</p>' + item('Follow up after', 'Days after you apply with no news. From 1 to 90.', num('fud', S().followUpDays, 'days', 'follow', 'followUpDays', 'Follow up after', { min: 1, max: 90 })) +
        item('Warn before an ad expires', (S().rules.max_posting_age_days ? 'Marks a Lead as its ad nears your limit of ' + S().rules.max_posting_age_days + ' days.' : 'Off until you set an age limit.') + ' <a href="#/settings/limits">Change the limit</a>', num('warn', S().rules.expiry_warning_days, 'days before', 'rules', 'expiry_warning_days', 'Warn before an ad expires')) +
        '<h3 class="minor">Alerts</h3><p class="muted">A notification from your computer, while Rolecall is open. A date with no time counts as 09:00. If your computer blocks notifications, everything still shows on Today.</p>' + alert('deadlines', 'Deadlines', 'When a saved ad closes, or reaches your age limit.') + alert('followups', 'Follow-ups', 'When it is time to ask a company for news.') + alert('interviews', 'Interviews', 'When an interview starts.') + alert('assessments', 'Assessments', 'When a test or take-home task is due.');
    },
    folders: () => item('Workspace folder', 'All your applications live here.', '<code>' + esc(S().machine.workspace) + '</code>' + UI.btn('Open another Workspace…', 'choose-folder', {}, { focus: 'ws-switch' })) +
      item('Downloads folder', 'Where Rolecall saves files you download.', '<code>' + esc(S().machine.downloads) + '</code>' + UI.btn('Change…', 'downloads-folder', {}, { focus: 'dl-folder' })) +
      item('Open files with', 'A command that starts your editor.', textIn('editor', S().machine.editor, 'code --wait', 'machine', 'editor', 'Open files with') + (/^(vi|vim|nvim|nano|emacs -nw)$/.test(S().machine.editor) ? '<p class="notice warn">' + icon('warn') + '<span>' + esc(S().machine.editor) + ' runs in a terminal, so Rolecall cannot open files with it. Choose an editor with its own window, such as <code>code --wait</code>.</span></p>' : '')) +
      item('Changed files outside Rolecall?', 'Read the Workspace again from disk.', UI.btn('Reload files', 'reload-files', {}, { icon: 'refresh', focus: 'reload' })),
    backup: () => '<p class="notice">' + icon('lock') + '<span>Backups and exports hold private data and are not encrypted. Keep them somewhere private.</span></p>' +
      item('Back up', 'A full copy you can restore from. Choose a new folder outside the Workspace.', '<form data-submit="backup" class="stack"><label class="sr" for="bk">New backup folder</label><input class="input" id="bk" placeholder="/home/you/Backups/rolecall" data-focus="bk"><p class="error-text" id="bk-error" hidden></p><div class="row"><button type="submit" class="btn primary">Save backup</button>' + pick('bk', 'Choose a folder…') + '</div></form>' + (S().machine.lastBackup ? '<p class="meta">' + icon('check') + ' Saved to ' + esc(S().machine.lastBackup) + ' (simulated)</p>' : '')) +
      item('Restore a copy', 'Makes a new Workspace from a backup. The current one is left alone.', '<form data-submit="backup-restore" class="stack"><label for="rs">Backup folder</label><input class="input" id="rs" placeholder="/home/you/Backups/rolecall" data-focus="rs"><p class="error-text" id="rs-error" hidden></p><label for="rd">New Workspace folder</label><input class="input" id="rd" placeholder="/home/you/Rolecall restored" data-focus="rd"><p class="error-text" id="rd-error" hidden></p><div class="row"><button type="submit" class="btn">Restore into the new folder</button>' + pick('rs', 'Find the backup…') + '</div></form>') +
      item('Export to read or share', 'A ZIP: your applications as JSON and CSV, your Profile as Markdown, and copies of your documents. It holds contact details and notes. You cannot restore from it; use a backup for that.', UI.btn('Download the ZIP', 'export', {}, { icon: 'download', focus: 'export' })) +
      item('Use the default folder', 'Backs up first, then copies to <code>~/.rolecall/workspace</code>. Pause AI clients before you do.', UI.btn('Copy to the default folder', 'copy-default', {}, { focus: 'copydef' })) +
      item('Backup from before this version', 'Saved before this version first opened your Workspace. Rolecall never removes it.', '<code>~/.rolecall/backups/before-1.0.0</code>') +
      item('Who can read your files', '', '<span>Only your account on this computer. Before version 1.0.0, other accounts could read some of them.</span>'),
    updates: () => {
      const u = S().updates, f = u.found;
      return item('This version', '', '<span>Rolecall ' + u.version + '</span>' + UI.btn(u.checking ? 'Checking…' : 'Check for updates', 'update-check', {}, { icon: 'refresh', focus: 'up-check', disabled: !!u.checking }) + (u.checked && !f ? '<span class="muted">Up to date.</span>' : '')) +
        item('Look for updates by itself', 'GitHub will see your internet address. Nothing about you or your applications is sent.', sw(!!u.automatic, 'update-auto', 'data-focus="up-auto"', 'look for updates by itself')) +
        (f ? '<section class="side-block update-card"><h3>What changes in Rolecall ' + f.version + '</h3><p class="meta">Released ' + RC.date.short(f.day) + '. An example, for the prototype.</p>' + list(f.notes) + '<p>Close Rolecall, then run this in a terminal. Your Workspace is backed up first.</p><pre class="command" tabindex="0">' + f.command + '</pre><p class="row">' + UI.btn('Copy command', 'copy', { text: f.command, what: 'the command' }, { kind: 'primary', icon: 'copy', focus: 'up-copy' }) + '</p></section>' : '');
    }
  };
  /* Where a page is kept decides whether it follows you to another computer. */
  const KEPT = { appearance: 1, folders: 1, updates: 1, connect: 1 };
  const kept = (id) => id === 'ai' || id === 'backup' ? '' : '<p class="meta kept">' + (id === 'reminders' ? 'The days are kept in your Workspace. Alerts are kept on this computer.' : KEPT[id] ? 'Kept on this computer. It does not move with your Workspace.' : 'Kept in your Workspace, so it moves with it.') + '</p>';
  /* A Track an application uses, but this page does not list: typed in by hand, or brought by an AI client. */
  function unlisted() {
    const names = Array.from(new Set(S().apps.map((a) => a.track).filter((n) => n && !S().tracks.some((t) => t.name === n))));
    return names.length ? '<section class="side-block"><h3>In use, but not listed</h3><ul class="boards">' + names.map((n, i) => '<li><div class="board-main"><h3>' + esc(n) + '</h3><p class="meta">' + RC.plural(S().apps.filter((a) => a.track === n).length, 'application') + '</p></div><div class="board-side">' + UI.btn('Add to Tracks', 'track-adopt', { n }, { kind: 'small', focus: 'ad-' + i, label: 'Add ' + n + ' to Tracks' }) + '</div></li>').join('') + '</ul></section>' : '';
  }
  const seg_client = (cmds) => UI.segmented('client', 'AI client', Object.entries(cmds).map(([k, v]) => [k, v[0]]), client, 'data-change="client"');

  function trackPage(name) {
    const t = S().tracks.find((x) => x.name === name);
    if (!t) return '<p class="muted">No Track called ' + esc(name) + '.</p>';
    const over = t.overrides || {}, o = Object.assign({ track: name, so: 'own.search|' + esc(name), po: 'own.prefs|' + esc(name), id: 'own-' }, t.own && { s: t.own.search, p: t.own.prefs, boards: t.own.boards });
    const users = S().apps.filter((a) => a.track === name).length;
    return '<a class="back" href="#/settings/tracks">' + icon('back') + 'Tracks</a>' +
      '<p class="intro">' + (users ? '<a href="#/apps/all?track=' + encodeURIComponent(name) + '">' + RC.plural(users, 'application') + '</a> ' + (users === 1 ? 'uses' : 'use') + ' this Track. ' : 'No application uses this Track yet. ') + 'It searches as your job search does, unless you change something here.</p>' +
      OWN.map(([c, label]) => item(label, over[c] ? '' : 'Now: ' + esc(inWords[c]()) + '.', UI.segmented('ov-' + c, label + ' for ' + name, [['same', 'Same as job search'], ['different', 'Different']], over[c] ? 'different' : 'same', 'data-change="override" data-track="' + esc(name) + '" data-c="' + c + '"') + (over[c] ? '<div class="own">' + PARTS[c](o).map((x) => '<div><h4>' + x[0] + '</h4><div class="setting-control">' + x[2] + '</div></div>').join('') + '</div>' : ''))).join('') +
      item('Target roles', 'The job titles this Track looks for.', (t.roles.length ? '<ul class="roles">' + t.roles.map((r, i) => '<li><strong>' + esc(r.titles.join(', ')) + '</strong><span class="meta">' + esc(r.category + ' · ' + r.priority + ' · searched as ' + r.terms.join(', ')) + '</span><span class="meta">Evidence: ' + esc(r.evidence) + ' Gap: ' + esc(r.gaps) + '</span>' + UI.btn('Edit role', 'role-edit', { track: name, i }, { kind: 'small quiet', focus: 'role-' + i }) + '</li>').join('') + '</ul>' : '<p class="muted">No roles yet.</p>') + UI.btn('Add a role', 'role-edit', { track: name }, { kind: 'small', icon: 'plus', focus: 'role-add' })) +
      item('How to present you', 'Emphasis, tone and what to leave out.', (t.positioning ? '<dl class="defs"><div><dt>Emphasis</dt><dd>' + esc(t.positioning.emphasis) + '</dd></div><div><dt>Tone</dt><dd>' + esc(t.positioning.tone) + '</dd></div><div><dt>Leave out</dt><dd>' + esc(t.positioning.restrictions) + '</dd></div></dl>' : '<p class="muted">Not written.</p>') + UI.btn(t.positioning ? 'Edit' : 'Write it', 'pitch-edit', { track: name }, { kind: 'small', icon: 'edit', focus: 'pitch' })) +
      item('This Track', users ? 'It can be removed once no application uses it.' : 'No application uses it, so it can be removed.', UI.btn('Rename', 'track-edit', { track: name }, { kind: 'small', focus: 'tr-ren' }) + UI.btn('Remove', 'track-remove', { track: name }, { kind: 'small quiet', focus: 'tr-rm', disabled: !!users }));
  }

  RC.views.settings = (r) => {
    const id = pages[r.parts[1]] ? r.parts[1] : S().client ? 'job-search' : 'tracks';
    const sub = id === 'tracks' ? r.parts[2] : null;
    const all = PAGES();
    const label = sub || all.flatMap((g) => g[1]).find((p) => p[0] === id)[1];
    const side = '<nav class="sub-nav" aria-label="Settings pages" data-scroll="subnav">' + all.map(([h, items, ai]) => (ai ? '<details class="ai-part" data-ai-part' + (items.some((p) => p[0] === id) || (aiOpen === null ? !!S().client : aiOpen) ? ' open' : '') + '><summary data-focus="ai-part"><strong>' + h + '</strong><span>' + (S().client ? 'Skip it if you do it all yourself' : 'Not in use. Skip it') + '</span></summary><ul>' : '<h2>' + h + '</h2><ul>') + items.map(([k, l, v]) => '<li><a href="#/settings/' + k + '"' + (k === id ? ' aria-current="page"' : '') + ' data-focus="ss-' + k + '">' + l + '<span class="value">' + esc(v) + '</span></a></li>').join('') + '</ul>' + (ai ? '</details>' : '')).join('') + '</nav>';
    return {
      title: label + ', Settings', cls: 'fill',
      html: UI.viewHead('Settings', 'Changes save as you make them, and can be undone.') + '<div class="sectioned">' + side + '<div class="section-body" data-scroll="settings"><h2 class="section-title">' + esc(label) + '</h2>' + pages[id](sub) + kept(id) + '</div></div>',
      after: (main) => { const d = main.querySelector('[data-ai-part]'); if (d) d.addEventListener('toggle', () => { aiOpen = d.open; }); }
    };
  };

  /* ---------- changes ---------- */
  const objOf = (n) => n === 'follow' ? S() : n === 'applicants' ? S().rules.max_applicants : /^own\./.test(n) ? S().tracks.find((t) => t.name === n.split('|')[1]).own[n.slice(4).split('|')[0]] : S()[n];
  const forTrack = (n) => /^own\./.test(n || '') ? ' for ' + n.split('|')[1] : '';
  RC.actions['set-num'] = (d, el) => {
    const raw = el.value.trim(), v = raw === '' ? '' : Number(raw);
    const min = Number(el.min || 0), max = Number(el.max || 1e9);
    if (v !== '' && (!Number.isFinite(v) || v < min || v > max)) { el.setAttribute('aria-invalid', 'true'); UI.toast(d.label + ' must be from ' + min + ' to ' + max + '.', null, { error: true }); return; }
    if (d.obj === 'follow' && v === '') { UI.toast('Follow-ups need a number of days.', null, { error: true }); RC.render(); return; }
    saved(change(d.label + ' ' + (v === '' ? 'has no limit' : 'set to ' + v), objOf(d.obj), d.key, v));
  };
  RC.actions['set-choice'] = (d, el) => saved(change(d.label + ' set to ' + (el.value || 'none'), objOf(d.obj), d.key, el.value));
  RC.actions['set-text'] = (d, el) => saved(change(d.label + ' changed', objOf(d.obj), d.key, el.value.trim()));
  RC.actions['set-switch'] = (d, el) => saved(change(d.label + (el.checked ? ' on' : ' off'), objOf(d.obj), d.key, el.checked));
  RC.actions['arr-toggle'] = (d, el) => { const o = objOf(d.obj); saved(change('Work arrangement changed' + forTrack(d.obj), o, 'arrangement', el.checked ? o.arrangement.concat(d.v) : o.arrangement.filter((x) => x !== d.v))); };
  RC.actions['place-add'] = (d, form) => { const v = form.querySelector('input').value.trim(); if (!v) return; const o = objOf(d.obj); if (o.places.includes(v)) { UI.toast(v + ' is already listed.'); return; } form.querySelector('input').value = ''; saved(change('Added ' + v + ' to places' + forTrack(d.obj), o, 'places', o.places.concat(v))); };
  RC.actions['place-remove'] = (d) => { const o = objOf(d.obj), p = o.places[Number(d.i)]; saved(change('Removed ' + p + ' from places' + forTrack(d.obj), o, 'places', o.places.filter((x) => x !== p))); };

  RC.actions['board-toggle'] = (d, el) => { const s = S().sources[Number(d.i)]; const e = change((el.checked ? 'Turned on ' : 'Turned off ') + s.name, s, 'enabled', el.checked); UI.done(e, el.checked ? s.name + ' is on. It will be searched next time.' : s.name + ' is off. It will not be searched.'); };
  RC.actions['board-filter'] = (d, el) => { filters[d.key] = el.value; RC.render(); };
  RC.actions['board-check'] = (d) => {
    const s = S().sources[Number(d.i)];
    checking[s.name] = true; RC.render();
    setTimeout(() => { delete checking[s.name]; if (RC.route().name === 'settings') RC.render(); UI.toast('Checked ' + s.name + ': no change (simulated; nothing went online).'); }, 1400);
  };
  RC.actions['board-remove'] = (d) => { const s = S().sources[Number(d.i)]; UI.confirm('Remove ' + s.name + '?', 'It will not be searched again. Roles you saved from it stay.', 'Remove board', () => { const e = RC.change('Removed the ' + s.name + ' board', () => { const before = S().sources.slice(); S().sources = before.filter((x) => x !== s); return () => { S().sources = before; }; }); UI.done(e); }, true); };
  RC.actions['board-edit'] = (d) => {
    const s = d.i != null ? S().sources[Number(d.i)] : null;
    UI.dialog({
      title: s ? 'Edit ' + s.name : 'Add a job board',
      body: UI.field('Name', '<input class="input" id="b-name" value="' + esc(s ? s.name : '') + '">', { id: 'b-name' }) + UI.field('Address', '<input class="input" id="b-url" type="url" placeholder="https://…" value="' + esc(s ? s.url || '' : '') + '">', { id: 'b-url', optional: true }) + UI.field('How it is searched', '<select class="input" id="b-type">' + UI.options([['api', 'Automatically'], ['browser', 'By your AI client, in a browser'], ['manual', 'By hand']], s ? s.type : 'manual') + '</select>', { id: 'b-type' }) + UI.field('What it is', '<select class="input" id="b-kind">' + UI.options([['', 'Not set'], ['company', 'Company board'], ['job_board', 'Job board']], s ? s.kind : '') + '</select>', { id: 'b-kind' }) + '<details class="more"><summary>More: how it is reached, companies, applicant limit</summary><div class="grid2">' + UI.field('Platform', '<select class="input" id="b-plat">' + UI.options([['', 'Not set'], ['greenhouse', 'Greenhouse'], ['ashby', 'Ashby'], ['lever', 'Lever'], ['smartrecruiters', 'SmartRecruiters'], ['michaelpage', 'Michael Page']], s && s.platform) + '</select>', { id: 'b-plat' }) + UI.field('Access', '<select class="input" id="b-access">' + UI.options([['unknown', 'Not checked'], ['works', 'Reachable'], ['login wall', 'Needs a sign-in'], ['403', 'Refuses automated visits'], ['cloudflare', 'Blocks automated visits']], (s && s.access) || 'unknown') + '</select>', { id: 'b-access' }) + UI.field('Companies on it, separated by commas', '<input class="input" id="b-targets" value="' + esc(((s && s.targets) || []).join(', ')) + '">', { id: 'b-targets', optional: true, span: true }) + UI.field('Most applicants', '<input class="input" id="b-max" type="number" min="1" value="' + esc((s && S().rules.max_applicants[s.name]) || '') + '">', { id: 'b-max', optional: true, span: true, hint: 'Only for a board that states a count.' }) + '</div></details>' + UI.field('Notes', '<textarea class="input" id="b-notes" rows="2">' + esc(s ? s.notes || '' : '') + '</textarea>', { id: 'b-notes', optional: true }),
      actions: '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save</button>',
      onSubmit: (form) => {
        const v = (id) => form.querySelector('#' + id).value.trim();
        if (!v('b-name')) return UI.fieldError(form, 'b-name', 'Name the board.');
        if (S().sources.some((x) => x !== s && x.name.toLowerCase() === v('b-name').toLowerCase())) return UI.fieldError(form, 'b-name', 'A board with that name exists.');
        const data = { name: v('b-name'), url: v('b-url'), type: v('b-type'), kind: v('b-kind'), notes: v('b-notes'), platform: v('b-plat') || null, access: v('b-access'), targets: v('b-targets') ? v('b-targets').split(',').map((x) => x.trim()).filter(Boolean) : null };
        const e = RC.change((s ? 'Edited the ' : 'Added the ') + data.name + ' board', () => { const before = JSON.stringify(S().sources), caps = S().rules.max_applicants; if (s) Object.assign(s, data); else S().sources.push(Object.assign({ enabled: true }, data)); S().rules.max_applicants = Object.assign({}, caps, { [data.name]: Number(v('b-max')) || '' }); return () => { S().sources = JSON.parse(before); S().rules.max_applicants = caps; }; });
        UI.closeDialog(); UI.done(e);
        return null;
      }
    });
  };
  RC.actions['age-choice'] = (d, el) => saved(change('“' + d.k + '” ads are ' + (el.value === 'keep' ? 'kept' : 'skipped'), S().rules.ambiguous_age_labels, d.k, el.value));
  RC.actions['age-remove'] = (d) => { const o = Object.assign({}, S().rules.ambiguous_age_labels); delete o[d.k]; saved(change('Removed “' + d.k + '”', S().rules, 'ambiguous_age_labels', o)); };
  RC.actions['age-add'] = (d, form) => { const v = form.querySelector('input').value.trim(); if (!v) return; const o = Object.assign({}, S().rules.ambiguous_age_labels, { [v]: 'keep' }); form.querySelector('input').value = ''; saved(change('Added “' + v + '”', S().rules, 'ambiguous_age_labels', o)); };

  RC.actions['track-toggle'] = (d, el) => { const t = S().tracks[Number(d.i)]; saved(change((el.checked ? 'Searching for ' : 'Paused ') + t.name, t, 'searching', el.checked)); };
  RC.actions['track-up'] = (d) => { const i = Number(d.i); const e = RC.change('Moved ' + S().tracks[i].name + ' up', () => { const before = S().tracks.slice(); const list = before.slice(); [list[i - 1], list[i]] = [list[i], list[i - 1]]; S().tracks = list; return () => { S().tracks = before; }; }); UI.done(e); };
  /* A Track's own answers begin as a copy of the job search, so turning one on changes nothing by itself. */
  RC.actions.override = (d, el) => {
    const t = S().tracks.find((x) => x.name === d.track), label = OWN.find((x) => x[0] === d.c)[1];
    saved(RC.change(label + ' for ' + d.track + ' set to ' + (el.value === 'same' ? 'the same as job search' : 'different'), () => {
      const was = t.overrides, own = t.own;
      t.overrides = Object.assign({}, was, { [d.c]: el.value !== 'same' });
      t.own = own || { search: JSON.parse(JSON.stringify(S().search)), prefs: JSON.parse(JSON.stringify(S().prefs)), boards: S().sources.filter((x) => x.enabled).map((x) => x.name) };
      return () => { t.overrides = was; t.own = own; };
    }));
  };
  RC.actions['own-board'] = (d, el) => { const t = S().tracks.find((x) => x.name === d.track); saved(change((el.checked ? 'Added ' : 'Removed ') + d.v + ' for ' + d.track, t.own, 'boards', el.checked ? t.own.boards.concat(d.v) : t.own.boards.filter((x) => x !== d.v))); };
  RC.actions['track-adopt'] = (d) => UI.done(RC.change('Added ' + d.n + ' to Tracks', () => { const before = S().tracks; S().tracks = before.concat({ name: d.n, searching: true, roles: [], positioning: null }); return () => { S().tracks = before; }; }));
  RC.actions['downloads-folder'] = () => saved(change('Downloads folder changed', S().machine, 'downloads', S().machine.downloads === '~/Downloads' ? '~/Documents/Applications' : '~/Downloads'));
  RC.actions['pick-folder'] = (d) => { const i = document.getElementById(d.to); i.value = d.to === 'bk' ? '/home/casey/Backups/rolecall-10-dec' : '/home/casey/Backups/rolecall'; i.focus(); UI.say('Folder chosen (simulated).'); };
  RC.actions['update-auto'] = (d, el) => { const on = el.type === 'checkbox' ? el.checked : !!d.on; UI.done(change('Automatic update checks ' + (on ? 'on' : 'off'), S().updates, 'automatic', on)); };
  RC.actions['update-check'] = () => {
    S().updates.checking = true; RC.render();
    setTimeout(() => { Object.assign(S().updates, { checking: false, checked: S().today, found: { version: '1.1.0', day: '2026-12-08', command: 'curl -fsSL https://example.com/rolecall/install.sh | sh', notes: ['Follow-ups can be put off to a day you choose.', 'Backups finish sooner on large Workspaces.', 'Fixes a wrong day when your computer changes time zone.'] } }); RC.render(); UI.toast('Rolecall 1.1.0 is ready (simulated; nothing went online).'); }, 1200);
  };
  RC.actions['track-edit'] = (d) => {
    const t = d.track ? S().tracks.find((x) => x.name === d.track) : null;
    UI.dialog({
      title: t ? 'Rename ' + t.name : 'Add a Track',
      body: UI.field('Name', '<input class="input" id="t-name" value="' + esc(t ? t.name : '') + '" placeholder="Platform">', { id: 't-name', hint: t && S().apps.some((a) => a.track === t.name) ? RC.plural(S().apps.filter((a) => a.track === t.name).length, 'application') + ' will change with it.' : '' }),
      actions: '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save</button>',
      onSubmit: (form) => {
        const v = form.querySelector('#t-name').value.trim();
        if (!v) return UI.fieldError(form, 't-name', 'Name the Track.');
        if (S().tracks.some((x) => x !== t && x.name.toLowerCase() === v.toLowerCase())) return UI.fieldError(form, 't-name', 'You already have a Track with that name.');
        const e = RC.change(t ? 'Renamed ' + t.name + ' to ' + v : 'Added the ' + v + ' Track', () => {
          const before = JSON.stringify(S().tracks), old = t && t.name, moved = S().apps.filter((a) => a.track === old);
          if (t) { t.name = v; moved.forEach((a) => { a.track = v; }); } else S().tracks.push({ name: v, searching: true, roles: [], positioning: null });
          return () => { S().tracks = JSON.parse(before); moved.forEach((a) => { a.track = old; }); };
        });
        UI.closeDialog();
        if (t) RC.go('#/settings/tracks/' + encodeURIComponent(v));
        UI.done(e);
        return null;
      }
    });
  };
  RC.actions['track-remove'] = (d) => UI.confirm('Remove ' + d.track + '?', 'No application uses it.', 'Remove Track', () => { const e = RC.change('Removed the ' + d.track + ' Track', () => { const before = S().tracks.slice(); S().tracks = before.filter((t) => t.name !== d.track); return () => { S().tracks = before; }; }); RC.go('#/settings/tracks'); UI.done(e); }, true);
  RC.actions['role-edit'] = (d) => {
    const t = S().tracks.find((x) => x.name === d.track), r = d.i != null ? t.roles[Number(d.i)] : null;
    const input = (id, v) => '<input class="input" id="' + id + '" value="' + esc(v || '') + '">';
    UI.dialog({
      title: r ? 'Edit role' : 'Add a role to ' + t.name, wide: true,
      body: '<div class="grid2">' + UI.field('Titles, separated by commas', input('r-titles', r && r.titles.join(', ')), { id: 'r-titles', span: true }) + UI.field('Family', input('r-cat', r && r.category), { id: 'r-cat' }) + UI.field('Priority', '<select class="input" id="r-pri">' + UI.options([['primary', 'Primary'], ['secondary', 'Secondary'], ['stretch', 'Stretch']], r && r.priority) + '</select>', { id: 'r-pri' }) + UI.field('Search terms', input('r-terms', r && r.terms.join(', ')), { id: 'r-terms', span: true }) + UI.field('Your evidence', input('r-ev', r && r.evidence), { id: 'r-ev', span: true, optional: true }) + UI.field('Your gaps', input('r-gap', r && r.gaps), { id: 'r-gap', span: true, optional: true }) + '</div>',
      actions: '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save role</button>',
      onSubmit: (form) => {
        const v = (id) => form.querySelector('#' + id).value.trim(), split = (s) => s.split(',').map((x) => x.trim()).filter(Boolean);
        if (!v('r-titles')) return UI.fieldError(form, 'r-titles', 'Add at least one title.');
        const data = { titles: split(v('r-titles')), category: v('r-cat'), priority: v('r-pri'), terms: split(v('r-terms')), evidence: v('r-ev'), gaps: v('r-gap') };
        const e = RC.change((r ? 'Edited a role in ' : 'Added a role to ') + t.name, () => { const before = JSON.stringify(t.roles); if (r) Object.assign(r, data); else t.roles.push(data); return () => { t.roles = JSON.parse(before); }; });
        UI.closeDialog(); UI.done(e);
        return null;
      }
    });
  };
  RC.actions['pitch-edit'] = (d) => {
    const t = S().tracks.find((x) => x.name === d.track), p = t.positioning || {};
    UI.dialog({
      title: 'How to present you for ' + t.name,
      body: ['emphasis:Emphasis', 'tone:Tone', 'restrictions:Leave out'].map((x) => { const [k, l] = x.split(':'); return UI.field(l, '<textarea class="input" id="pp-' + k + '" rows="2">' + esc(p[k] || '') + '</textarea>', { id: 'pp-' + k }); }).join(''),
      actions: '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save</button>',
      onSubmit: (form) => { const data = {}; ['emphasis', 'tone', 'restrictions'].forEach((k) => { data[k] = form.querySelector('#pp-' + k).value.trim(); }); const e = change('Edited how ' + t.name + ' presents you', t, 'positioning', data); UI.closeDialog(); UI.done(e); }
    });
  };

  const setGuards = (ids, mode, label) => {
    const e = RC.change(label, () => { const before = Object.assign({}, S().guardrails); ids.forEach((id) => { S().guardrails[id] = mode; }); return () => { S().guardrails = before; }; });
    UI.done(e, label + '. Applies to the next change.');
  };
  RC.actions.guard = (d, el) => {
    const mode = el.value;
    const list = d.g === 'all' ? GUARDS : GUARDS.filter((g) => g[0] === d.g);
    const name = d.g === 'all' ? 'all six' : list[0][1];
    const label = mode === 'block' ? 'Blocked AI changes to ' + name : mode === 'ask' ? 'AI changes to ' + name + ' now ask you first' : 'Allowed AI changes to ' + name;
    const ids = list.map((g) => g[0]);
    if (mode === 'allow' && ids.some((id) => S().guardrails[id] !== 'allow')) {
      RC.render();
      UI.confirm('Allow without asking?', 'Your AI client could then ' + list.map((g) => g[3]).join('; ') + ', without asking you. A mistake or a misleading job ad could make it do so.', 'Accept the risk and allow', () => setGuards(ids, mode, label), true);
      return;
    }
    setGuards(ids, mode, label);
  };
  RC.actions.client = (d, el) => { client = el.value; RC.render(); };
  RC.actions.theme = (d, el) => { RC.setTheme(el.value); RC.render(); };
  RC.actions.textsize = (d, el) => { RC.setTextSize(Number(el.value)); RC.render(); };
  RC.actions['reload-files'] = () => UI.toast('Read the Workspace again (simulated: nothing changed).');
  const pathError = (form, id, message) => { const p = form.querySelector('#' + id + '-error'), i = form.querySelector('#' + id); p.hidden = !message; p.innerHTML = message ? icon('warn') + '<span>' + message + '</span>' : ''; if (message) { i.setAttribute('aria-invalid', 'true'); i.focus(); } else i.removeAttribute('aria-invalid'); };
  RC.actions.backup = (d, form) => { const v = form.querySelector('#bk').value.trim(); if (!/^(\/|~\/|[A-Za-z]:\\)/.test(v)) return pathError(form, 'bk', 'Enter a full path to a new folder, such as /home/you/Backups/rolecall.'); if (v.startsWith(S().machine.workspace)) return pathError(form, 'bk', 'That is inside the Workspace. Choose a folder outside it.'); S().machine.lastBackup = v; RC.render(); UI.toast('Backup saved (simulated; no file was written).'); return null; };
  RC.actions['backup-restore'] = (d, form) => { const v = form.querySelector('#rs').value.trim(); if (!/^(\/|~\/|[A-Za-z]:\\)/.test(v)) return pathError(form, 'rs', 'Enter the full path of a backup folder.'); pathError(form, 'rs', ''); const to = form.querySelector('#rd').value.trim(); if (!/^(\/|~\/|[A-Za-z]:\\)/.test(to)) return pathError(form, 'rd', 'Enter the full path of a new folder for the restored Workspace.'); if (to === S().machine.workspace) return pathError(form, 'rd', 'That is the Workspace you have open. Choose a new folder.'); UI.confirm('Restore into a new Workspace?', 'Rolecall makes a new folder from <code>' + esc(v) + '</code> and leaves the current one alone.', 'Restore', () => UI.toast('Restored (simulated; nothing was written).')); return null; };
  RC.actions.export = () => UI.toast('Saved rolecall-export.zip to ' + S().machine.downloads.split('/').pop() + ' (simulated; no file was written).');
  RC.actions['copy-default'] = () => UI.confirm('Copy to the default folder?', 'Rolecall backs up, copies and checks the copy. Your original stays open.', 'Copy', () => UI.toast('Copied (simulated; nothing was written).'));
})(window.RC);
