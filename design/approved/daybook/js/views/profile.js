/* Profile: the locked facts every document is written from. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;
  const P = () => RC.state.profile;
  const editing = { id: null };

  /* Two halves. "You" works on its own. Everything under "What your AI uses" exists so an AI client can write documents. The page about that is in Settings. */
  const SECTIONS = [
    ['You', [['contact', 'Contact'], ['answers', 'Reusable answers'], ['cv', 'General CV'], ['private', 'Private notes'], ['start', 'Import'], ['history', 'History']]],
    ['What your AI uses', [['headlines', 'Headlines and summary'], ['experience', 'Experience'], ['projects', 'Projects'], ['education', 'Education'], ['skills', 'Skills'], ['evidence', 'Evidence'], ['writing', 'Writing rules']], true]
  ];
  /* Parts that share a page keep their own address, which opens the page at that part. */
  const PART_OF = { summary: 'headlines', 'project-notes': 'projects', technical: 'skills', 'never-claim': 'writing', phrasing: 'writing' };
  let shownPart = '', aiOpen = null, answersPage = { page: 1 };
  UI.pagers.answers = () => answersPage;

  /* Stored keys are read back as the questions a form asks. The stored key never shows. */
  const LABELS = { legal_first: 'Legal first name', legal_last: 'Legal last name', preferred_name: 'Preferred name', street: 'Street', city: 'City or suburb', state: 'State', postcode: 'Postcode', country: 'Country', display: 'Phone, as written', compact: 'Phone, no spaces', linkedin: 'LinkedIn', github: 'GitHub', visa: 'Work rights', needs_sponsorship: 'Do you need sponsorship?', notice: 'Notice period', default: 'Any other declaration', background_check_consent: 'Background check', privacy_statement: 'Privacy statement', marketing_opt_ins: 'Marketing messages', drivers_licence: 'Driver’s licence', heard_about_us: 'How you heard about us', flexible_work: 'Flexible work', unknown_policy: 'When an answer is missing' };
  const GROUPS = { identity: 'Identity', address: 'Address', phone: 'Phone', links: 'Links', work_rights: 'Work rights', declarations: 'Declarations and consents', consents: 'Declarations and consents', questions: 'Common questions' };
  const answerParts = (key) => { const p = String(key).split(' · '), field = p[p.length - 1].replace(/ /g, '_'), group = p.length > 1 ? p[0] : ''; const years = field.match(/^years_(.+)$/); return { group: GROUPS[group] || 'Common questions', label: LABELS[field] || (years ? 'Years of ' + years[1].charAt(0).toUpperCase() + years[1].slice(1) : field.charAt(0).toUpperCase() + field.slice(1).replace(/_/g, ' ')) }; };
  const answerLabel = (key) => answerParts(key).label;
  const answerValue = (v) => ({ true: 'Yes', false: 'No', accept: 'Accept', decline: 'Decline', ask: 'Ask me' }[v] || v);
  const emptySection = (id) => {
    const p = P();
    const n = { headlines: p.headlines.length || p.summary, experience: p.experience.length, projects: p.projects.length || p.projectNotes.length, education: p.education.length, skills: p.skills.length || p.technical.length, writing: p.neverClaim.length || p.writing.length || p.phrasing, cv: p.cv || p.cvFile, answers: p.answers.length, evidence: p.evidence.length, private: p.privateNotes.length };
    return id in n && !n[id];
  };

  /* Every Profile save is undoable and adds a version that can be restored later. */
  function save(label, mutate) {
    const snapshot = JSON.stringify(P());
    return RC.change(label, () => {
      mutate(P());
      P().history.unshift({ at: RC.state.today, why: label, snapshot, version: P().history.length + 1 });
      return () => { RC.state.profile = JSON.parse(snapshot); };
    });
  }

  /* Short words sit side by side. Several can be added at once, with commas. */
  const tags = (id, items, placeholder, noun) => (items.length ? '<ul class="chips tags">' + items.map((t, i) => '<li>' + esc(t) + '<button type="button" data-action="p-remove" data-list="' + id + '" data-i="' + i + '" data-focus="rm-' + id + ':' + i + '" aria-label="Remove ' + esc(t) + '">' + icon('x') + '</button></li>').join('') + '</ul>' : '<p class="muted">None yet.</p>') +
    '<form class="inline-add" data-submit="p-add" data-list="' + id + '"><label class="sr" for="add-' + id + '">Add ' + noun + '</label><input class="input" id="add-' + id + '" placeholder="' + placeholder + '" autocomplete="off" data-focus="add-' + id + '"><button type="submit" class="btn">Add</button></form>';

  /* A page made of parts: each has a ruled heading and a line on what it is for. */
  const part = (id, title, why, html) => '<section class="side-block" id="part-' + id + '" tabindex="-1"><h2>' + title + '</h2><p class="muted part-why">' + why + '</p>' + html + '</section>';
  const editBtn = (action, i, name) => UI.btn('Edit', action, { i }, { kind: 'small quiet', icon: 'edit', focus: action + '-' + i, label: 'Edit ' + name });
  const moveBtn = (key, i, name) => i > 0 ? '<button type="button" class="btn quiet icon small" data-action="entry-up" data-key="' + key + '" data-i="' + i + '" data-focus="eup-' + key + '-' + i + '" aria-label="Move up: ' + esc(name) + '">' + icon('up') + '</button>' : '';
  const notesFor = (name) => P().projectNotes.find((n) => n.name === name);
  /* Notes can name a project the list does not have. They still get a place here. */
  const projectsAll = () => P().projects.concat(P().projectNotes.filter((n) => !P().projects.some((x) => x.name === n.name)).map((n) => ({ name: n.name, text: '', loose: true })));

  /* Evidence and private notes: a text and where it came from. */
  const RECORDS = { evidence: { key: 'evidence', one: 'evidence', add: 'Add evidence', edit: 'Edit evidence', label: 'Fact', ph: 'Cut deploy time from 45 minutes to 8', from: 'Where it comes from', fromPh: 'Performance review, June 2026', need: 'Write the fact first.' }, private: { key: 'privateNotes', one: 'a private note', add: 'Add a private note', edit: 'Edit private note', label: 'Note', ph: 'I would rather not go back to on-call', from: 'Where it comes from', fromPh: 'Call with a mentor', need: 'Write the note first.' } };
  const records = (kind) => { const R = RECORDS[kind], items = P()[R.key]; return (items.length ? '<ul class="editable">' + items.map((e, i) => '<li><span class="text">' + esc(e.text) + (e.source ? '<small>' + esc(e.source) + '</small>' : '') + '</span><span class="row-tools"><button type="button" class="btn quiet icon small" data-action="record-edit" data-kind="' + kind + '" data-i="' + i + '" data-focus="rec-' + kind + '-' + i + '" aria-label="Edit: ' + esc(e.text.slice(0, 40)) + '">' + icon('edit') + '</button><button type="button" class="btn quiet icon small" data-action="record-remove" data-kind="' + kind + '" data-i="' + i + '" data-focus="recx-' + kind + '-' + i + '" aria-label="Remove: ' + esc(e.text.slice(0, 40)) + '">' + icon('x') + '</button></span></li>').join('') + '</ul>' : '<p class="muted">None yet.</p>') + UI.btn(R.add, 'record-edit', { kind }, { icon: 'plus', focus: 'rec-add-' + kind }); };

  /* Links already here when the Workspace opens are trusted. One added later is not, until you say so. */
  const linksIn = () => { const q = P(), c = q.contact; return [...new Set((JSON.stringify([q.summary, q.experience, q.projects, q.projectNotes, q.education, q.technical, q.writing, q.phrasing, q.evidence.map((e) => e.text)]).match(/https?:\/\/[^\s"\\<>)]+/g) || []).concat([c.LinkedIn, c.GitHub].filter(Boolean).map((x) => /^https?:/.test(x) ? x : 'https://' + x)).map((x) => x.replace(/[.,;:]+$/, '')))]; };
  const trusted = () => RC.state.trustedLinks || (RC.state.trustedLinks = linksIn());
  const unchecked = () => { const t = trusted(); return linksIn().filter((l) => !t.includes(l)); };
  const linkNotice = () => { const n = unchecked().length; return n ? '<p class="notice warn">' + icon('warn') + '<span>' + (n === 1 ? 'One link in your Profile is new. ' : RC.count(n, 'link') + ' in your Profile are new. ') + 'Rolecall will not visit ' + (n === 1 ? 'it' : 'them') + ' when it builds a document, until you trust ' + (n === 1 ? 'it' : 'them') + '.</span> ' + UI.btn('Check ' + (n === 1 ? 'the link' : 'the links'), 'links-check', {}, { kind: 'small', focus: 'links-check' }) + '</p>' : ''; };

  const list = (id, items, placeholder, noun) => '<ol class="editable">' + items.map((t, i) => itemRow(id, i, t, items.length)).join('') + '</ol>' +
    '<form class="inline-add" data-submit="p-add" data-list="' + id + '"><label class="sr" for="add-' + id + '">Add ' + noun + '</label><input class="input" id="add-' + id + '" placeholder="' + placeholder + '" autocomplete="off" data-focus="add-' + id + '"><button type="submit" class="btn">Add</button></form>';

  const itemRow = (id, i, t, len) => {
    const eid = id + ':' + i;
    if (editing.id === eid) return '<li class="editing"><form data-submit="p-save" data-list="' + id + '" data-i="' + i + '"><label class="sr" for="ed">Edit</label><textarea class="input" id="ed" rows="2" data-focus="ed">' + esc(t) + '</textarea><div class="row"><button type="submit" class="btn small primary">Save</button><button type="button" class="btn small quiet" data-action="p-cancel">Cancel</button></div></form></li>';
    return '<li><span class="text">' + esc(t) + '</span><span class="row-tools">' +
      (i > 0 ? '<button type="button" class="btn quiet icon small" data-action="p-up" data-list="' + id + '" data-i="' + i + '" data-focus="up-' + eid + '" aria-label="Move up: ' + esc(t.slice(0, 40)) + '">' + icon('up') + '</button>' : '') +
      '<button type="button" class="btn quiet icon small" data-action="p-edit" data-id="' + eid + '" data-focus="edit-' + eid + '" aria-label="Edit: ' + esc(t.slice(0, 40)) + '">' + icon('edit') + '</button>' +
      '<button type="button" class="btn quiet icon small" data-action="p-remove" data-list="' + id + '" data-i="' + i + '" data-focus="rm-' + eid + '" aria-label="Remove: ' + esc(t.slice(0, 40)) + '">' + icon('x') + '</button></span></li>';
  };

  /* list ids: never, writing, skills, technical, job-N */
  const target = (p, id) => id === 'never' ? p.neverClaim : id === 'writing' ? p.writing : id === 'skills' ? p.skills : id === 'technical' ? p.technical : p.experience[Number(id.slice(4))].bullets;
  const nounOf = (id) => id === 'never' ? 'a “never claim” line' : id === 'writing' ? 'a writing preference' : id === 'skills' ? 'a skill' : id === 'technical' ? 'a technical skill line' : 'an achievement at ' + P().experience[Number(id.slice(4))].employer;

  const textSection = (id, value, label) => {
    if (editing.id === id) return '<form data-submit="p-text" data-field="' + id + '"><label class="sr" for="ed">' + label + '</label><textarea class="input prose-input" id="ed" rows="12" data-focus="ed">' + esc(value) + '</textarea><div class="row"><button type="submit" class="btn primary">Save</button><button type="button" class="btn quiet" data-action="p-cancel">Cancel</button></div></form>';
    return (value ? '<div class="prose">' + RC.md(value, { headingBase: 3 }) + '</div>' : '<p class="muted">Not written yet.</p>') + UI.btn(value ? 'Edit' : 'Write it', 'p-edit', { id }, { icon: 'edit', focus: 'edit-' + id });
  };

  const ORDER = ['Identity', 'Address', 'Phone', 'Links', 'Work rights', 'Common questions', 'Declarations and consents'];
  const ordered = () => P().answers.map((a, i) => [a, i]).sort((x, y) => ORDER.indexOf(answerParts(x[0].key).group) - ORDER.indexOf(answerParts(y[0].key).group) || x[1] - y[1]);

  const body = {
    contact: () => {
      const c = P().contact;
      const f = (k, label, type, optional) => UI.field(label, '<input class="input" id="c-' + k.replace(/ /g, '') + '" name="' + k + '" type="' + (type || 'text') + '" value="' + esc(c[k]) + '" data-focus="c-' + k + '">', { id: 'c-' + k.replace(/ /g, ''), optional });
      const part = (t) => '<h3 class="span form-part">' + t + '</h3>';
      return '<p class="intro">Your name and how to reach you, printed on every document.</p>' + (!c.Email ? '<p class="notice warn">' + icon('warn') + '<span>No email address. Documents need one before they can be sent.</span></p>' : '') +
        '<form class="grid2" data-submit="p-contact" novalidate>' + part('Identity') + f('Name', 'Name') + part('How to reach you') + f('Email', 'Email', 'email') + f('Phone', 'Phone', 'tel', true) + part('Address') + f('Location', 'Location', 'text', true) + part('Links') + f('LinkedIn', 'LinkedIn', 'text', true) + f('GitHub', 'GitHub', 'text', true) + part('Work rights') + '<div class="field span"><label for="c-Workrights">What you may say about working here <span class="muted">optional</span></label><input class="input" id="c-Workrights" name="Work rights" value="' + esc(c['Work rights']) + '" data-focus="c-wr"></div><div class="span row"><button type="submit" class="btn primary">Save contact</button></div></form>';
    },
    headlines: () => part('headlines', 'Headlines', 'The title line for each Track.', '<form class="headline-form" data-submit="p-headlines">' + (P().headlines.length ? P().headlines.map((h, i) => UI.field(h.track, '<input class="input" id="h-' + i + '" value="' + esc(h.headline) + '" data-focus="h-' + i + '">', { id: 'h-' + i })).join('') + '<div class="row"><button type="submit" class="btn primary">Save headlines</button></div>' : '<p class="muted">None yet. They come from your Tracks.</p>') + '</form>') +
      part('summary', 'Summary', 'An opening paragraph documents may adapt.', textSection('summary', P().summary, 'Summary')),
    experience: () => '<p class="intro">Each job, with approved titles and what you did. Documents take their facts from here, Projects, Education, Skills and Evidence.</p>' + (P().experience.length ? P().experience.map((job, j) =>
      '<article class="job" id="job-' + j + '"><header><h2>' + esc(job.employer) + '</h2><p class="meta">' + esc([job.title, job.dates, job.place].filter(Boolean).join(' · ')) + (job.variants ? '. Also approved as ' + esc(job.variants) : '') + '</p>' + UI.btn('Edit job', 'job-edit', { i: j }, { kind: 'small quiet', icon: 'edit', focus: 'job-' + j, label: 'Edit ' + job.employer }) + '</header>' + list('job-' + j, job.bullets, 'Add an achievement: what changed, with the number', 'an achievement at ' + job.employer) + '</article>').join('') : '<p class="muted">No jobs yet.</p>') + UI.btn('Add a job', 'job-edit', {}, { icon: 'plus', focus: 'job-add' }),
    projects: () => '<p class="intro">Things you built that are not part of a job.</p>' + (projectsAll().length ? projectsAll().map((x, i) => { const n = notesFor(x.name); return '<article class="job"><header><h2>' + esc(x.name) + '</h2>' + (x.text ? '<p class="meta">' + esc(x.text.charAt(0).toUpperCase() + x.text.slice(1)) + '</p>' : '') + '<div class="tools">' + (x.loose ? '' : moveBtn('projects', i, x.name)) + editBtn('project-edit', i, x.name) + '</div></header>' + (n && n.body ? '<div class="prose small">' + RC.md(n.body) + '</div>' : '<p class="muted">No notes.</p>') + '</article>'; }).join('') : '<p class="muted">None yet.</p>') + UI.btn('Add a project', 'project-edit', {}, { icon: 'plus', focus: 'project-add' }),
    education: () => '<p class="intro">Your degrees and courses.</p>' + (P().education.length ? P().education.map((e, i) => { const [course, school] = e.head.split(' — '); return '<article class="job"><header><h2>' + esc(course) + '</h2><p class="meta">' + esc([school, e.dates].filter(Boolean).join(' · ')) + '</p><div class="tools">' + moveBtn('education', i, course) + editBtn('course-edit', i, course) + '</div></header>' + (e.bullets.length ? '<ul>' + e.bullets.map((b) => '<li>' + esc(b) + '</li>').join('') + '</ul>' : '') + '</article>'; }).join('') : '<p class="muted">None yet.</p>') + UI.btn('Add a course', 'course-edit', {}, { icon: 'plus', focus: 'course-add' }),
    skills: () => part('skills', 'Key skills', 'What a resume’s skills are chosen from. Keep to skills you can talk about.', tags('skills', P().skills, 'Add skills, with commas between them', 'skills')) +
      part('technical', 'Technical skills', 'Grouped lines for your general CV.', list('technical', P().technical, 'Languages: …', 'a technical skill line')),

    writing: () => part('never-claim', 'Never claim', 'Facts no document may state or imply.', list('never', P().neverClaim, 'No …', 'a “never claim” line')) +
      part('writing', 'Writing preferences', 'How your documents should sound.', list('writing', P().writing, 'Add a preference', 'a writing preference')) +
      part('phrasing', 'Phrasing bank', 'Wording you have approved.', textSection('phrasing', P().phrasing, 'Phrasing bank')),
    cv: () => '<p class="intro">Your CV for no particular application.</p>' +
      part('own', 'Your own file', 'Kept as it is, for when you send one without tailoring it.', P().cvFile ? '<p class="file-line">' + icon('file') + ' ' + esc(P().cvFile) + '</p><div class="row">' + UI.btn('Read', 'cv-read', {}, { kind: 'small', focus: 'cv-read', label: 'Read ' + P().cvFile }) + UI.btn('Download', 'cv-own-download', {}, { kind: 'small quiet', icon: 'download', focus: 'cv-own-dl', label: 'Download ' + P().cvFile }) + UI.btn('Replace', 'cv-attach', {}, { kind: 'small quiet', focus: 'cv-att' }) + UI.btn('Remove', 'cv-remove', {}, { kind: 'small quiet', focus: 'cv-rm', label: 'Remove ' + P().cvFile }) + '</div>' : '<p class="muted">Nothing attached.</p>' + UI.btn('Attach a file', 'cv-attach', {}, { kind: 'small', focus: 'cv-att' })) +
      part('copy', 'Working copy', 'Written by your AI client from your Profile.', P().cv ? '<div class="row">' + UI.btn('Download PDF', 'cv-pdf', {}, { kind: 'small', icon: 'download', focus: 'cv-pdf' }) + UI.btn('Download text', 'cv-download', {}, { kind: 'small quiet', focus: 'cv-txt' }) + '</div><article class="doc-page prose">' + RC.md(P().cv, { headingBase: 3 }) + '</article>' : '<p class="muted">Not written yet. Ask your AI client to write it.</p>'),
    private: () => '<p class="intro">Notes about your career that only you see. Your AI client cannot read them, and no document uses them.</p>' + records('private'),
    answers: () => '<p class="intro">Answers you reuse on application forms. Rolecall never fills a form in for you. An AI client you connect can read them.</p>' + (P().answers.length ? '<table class="plain-table answers"><thead><tr><th scope="col">Question</th><th scope="col">Your answer</th><th><span class="sr">Actions</span></th></tr></thead><tbody>' + ordered().slice(UI.pageOf(answersPage, P().answers.length).from, UI.pageOf(answersPage, P().answers.length).to).map(([a, i], n, l) => (!n || answerParts(l[n - 1][0].key).group !== answerParts(a.key).group ? '<tr class="answer-group"><th colspan="3" scope="rowgroup">' + answerParts(a.key).group + '</th></tr>' : '') + '<tr data-answer><th scope="row">' + esc(answerLabel(a.key)) + '</th><td>' + (editing.id === 'ans:' + i ? '<form data-submit="p-answer" data-i="' + i + '"><label class="sr" for="ed">' + esc(answerLabel(a.key)) + '</label><input class="input" id="ed" value="' + esc(answerValue(a.value)) + '" data-focus="ed"></form>' : esc(answerValue(a.value)) || '<span class="muted">Empty</span>') + '</td><td class="tools"><button type="button" class="btn quiet icon small" data-action="copy" data-text="' + esc(answerValue(a.value)) + '" data-what="the answer" aria-label="Copy ' + esc(answerLabel(a.key)) + '">' + icon('copy') + '</button><button type="button" class="btn quiet icon small" data-action="p-edit" data-id="ans:' + i + '" data-focus="edit-ans-' + i + '" aria-label="Edit ' + esc(answerLabel(a.key)) + '">' + icon('edit') + '</button></td></tr>').join('') + '</tbody></table>' + UI.pages(UI.pageOf(answersPage, P().answers.length), 'answers') : '<p class="muted">No answers yet.</p>'),
    evidence: () => '<p class="intro">Facts documents may draw on, such as a figure or a piece of feedback. Keep advice and doubts in <a href="#/profile/private">Private notes</a>.</p>' + records('evidence'),
    start: () => '<p class="intro">Build the Profile from a resume you already have, or answer one question at a time.</p><section class="side-block"><h2>Import a resume</h2><p class="muted">Rolecall reads text and Markdown on this computer, 20 MB at most. Nothing is saved until you review it.</p>' + UI.btn('Choose a file', 'cv-import', {}, { focus: 'imp' }) + '<div id="import-review"></div></section><section class="side-block"><h2>Or answer a question</h2><form data-submit="p-question"><div class="field"><label for="q-a">What was your role, employer and date range?</label><textarea class="input" id="q-a" rows="3" data-focus="q-a"></textarea></div><div class="row"><button type="submit" class="btn primary">Confirm answer</button><button type="button" class="btn quiet" data-action="skip-q">Skip question</button></div></form></section>',
    history: () => '<p class="intro">Each save keeps the version before it.</p>' + (P().history.length ? '<ol class="log wide">' + P().history.map((h, i) => '<li><time>' + D.short(h.at) + '</time><span>' + esc(h.why) + (h.file ? ' <span class="muted">' + esc(h.file) + '</span>' : '') + '</span>' + (h.snapshot ? UI.btn('Restore what was there before', 'p-restore', { i }, { kind: 'small quiet', focus: 'rst-' + i }) : '') + '</li>').join('') + '</ol>' : '<p class="muted">No history yet.</p>')
  };

  /* Open when you use an AI client or are reading one of its pages; otherwise folded away. */
  const aiPartOpen = (items, id) => items.some((s) => s[0] === id) || (aiOpen === null ? !!RC.state.client : aiOpen);
  RC.views.profile = (r) => {
    const asked = r.parts[1], id = PART_OF[asked] || (body[asked] ? asked : RC.state.client ? 'experience' : 'contact');
    const g = RC.state.guardrails.profile;
    const label = SECTIONS.flatMap((s) => s[1]).find((s) => s[0] === id)[1];
    const side = '<nav class="sub-nav" aria-label="Profile sections" data-scroll="subnav">' + SECTIONS.map(([h, items, ai]) => (ai ? '<details class="ai-part" data-ai-part' + (aiPartOpen(items, id) ? ' open' : '') + '><summary data-focus="ai-part"><strong>' + h + '</strong><span>' + (RC.state.client ? 'Skip it if you write your own' : 'Not in use. Skip it') + '</span></summary><ul>' : '<h2>' + h + '</h2><ul>') + items.map(([k, l]) => '<li><a href="#/profile/' + k + '"' + (k === id ? ' aria-current="page"' : '') + ' data-focus="ps-' + k + '">' + l + (emptySection(k) ? '<span class="not-yet">Empty</span>' : '') + '</a></li>').join('') + '</ul>' + (ai ? '</details>' : '')).join('') + '</nav>';
    const isAi = SECTIONS[1][1].some((s) => s[0] === id);
    const about = ' <a href="#/settings/ai">About your AI</a></p>';
    const guard = !RC.state.client ? '<p class="guard-line"><span>No AI client is connected, so nothing reads this page.</span>' + about : '<p class="guard-line">' + icon('lock') + '<span>' + (g === 'block' ? 'Your AI client <strong>cannot</strong> change your Profile.' : g === 'ask' ? 'Your AI client <strong>asks you first</strong> before changing your Profile.' : 'Your AI client <strong>may change</strong> your Profile without asking.') + '</span> <a href="#/settings/guardrails">Change</a>' + about;
    return {
      title: label + ', Profile', cls: 'fill',
      html: UI.viewHead('Profile', 'About you. Only the first part matters if you don’t use AI.', isAi ? guard : '') + '<div class="sectioned">' + side + '<div class="section-body" data-scroll="profile"><h2 class="section-title">' + label + '</h2>' + linkNotice() + body[id]() + '</div></div>',
      after: (main) => { const d = main.querySelector('[data-ai-part]'); if (d) d.addEventListener('toggle', () => { aiOpen = d.open; }); const at = PART_OF[asked] && main.querySelector('#part-' + asked); if (at && !editing.id && shownPart !== asked) { at.scrollIntoView({ block: 'start' }); } shownPart = asked; }
    };
  };

  const rerender = () => RC.render();
  /* An edit that could not be saved stays open with what was typed. */
  const finish = (e, message) => { if (!e.failed) editing.id = null; UI.done(e, message); };
  RC.actions['p-edit'] = (d) => { editing.id = d.id; rerender(); const e = document.getElementById('ed'); if (e) { e.focus(); e.selectionStart = e.value.length; } };
  RC.actions['p-cancel'] = () => { editing.id = null; rerender(); };
  RC.actions['p-add'] = (d, form) => {
    const input = form.querySelector('input'), v = input.value.trim();
    if (!v) { input.focus(); UI.toast('Type it first.', null, { error: true }); return; }
    const noun = nounOf(d.list);
    const items = d.list === 'skills' ? v.split(',').map((x) => x.trim()).filter((x, i, l) => x && l.indexOf(x) === i && !P().skills.some((y) => y.toLowerCase() === x.toLowerCase())) : [v];
    if (!items.length) { UI.toast('That skill is already here.', null, { error: true }); return; }
    const e = save(items.length > 1 ? 'Added ' + items.length + ' skills' : 'Added ' + noun, (p) => target(p, d.list).push(...items));
    if (!e.failed) input.value = '';
    UI.done(e, items.length > 1 ? 'Saved ' + items.length + ' skills.' : 'Saved ' + noun + '.');
  };
  RC.actions['p-save'] = (d, form) => {
    const v = form.querySelector('textarea').value.trim();
    if (!v) { UI.toast('Empty lines are not saved. Use Remove instead.', null, { error: true }); return; }
    finish(save('Edited ' + nounOf(d.list), (p) => { target(p, d.list)[Number(d.i)] = v; }), 'Profile saved.');
  };
  RC.actions['p-up'] = (d) => { const i = Number(d.i); UI.done(save('Reordered a list', (p) => { const t = target(p, d.list); const [x] = t.splice(i, 1); t.splice(i - 1, 0, x); }), 'Moved up.'); };
  RC.actions['p-remove'] = (d) => UI.done(save('Removed ' + nounOf(d.list), (p) => target(p, d.list).splice(Number(d.i), 1)), 'Removed from your Profile.');
  RC.actions['p-text'] = (d, form) => { const v = form.querySelector('textarea').value; finish(save('Edited ' + d.field, (p) => { p[d.field] = v; }), 'Profile saved.'); };
  RC.actions['p-contact'] = (d, form) => {
    const values = {}; form.querySelectorAll('input').forEach((i) => { values[i.name] = i.value.trim(); });
    UI.fieldError(form, 'c-Name', ''); UI.fieldError(form, 'c-Email', '');
    if (!values.Name) return UI.fieldError(form, 'c-Name', 'Documents need your name.');
    if (!/^\S+@\S+\.\S+$/.test(values.Email)) return UI.fieldError(form, 'c-Email', values.Email ? 'That does not look like an email address.' : 'Documents need an email address.');
    UI.done(save('Edited Contact', (p) => { p.contact = values; if (!RC.state.owner) RC.state.owner = values.Name; }), 'Contact saved. Documents already built may no longer match.');
    return null;
  };
  RC.actions['p-headlines'] = (d, form) => UI.done(save('Edited Headlines', (p) => p.headlines.forEach((h, i) => { h.headline = form.querySelector('#h-' + i).value.trim(); })), 'Headlines saved.');
  RC.actions['p-answer'] = (d, form) => { const v = form.querySelector('input').value; finish(save('Edited a reusable answer', (p) => { p.answers[Number(d.i)].value = v; }), 'Answer saved.'); };
  RC.actions['p-question'] = (d, form) => {
    const v = form.querySelector('textarea').value.trim(); if (!v) { UI.toast('Answer it, or skip it.', null, { error: true }); return; }
    form.querySelector('textarea').value = '';
    UI.done(save('Added a job from your answer', (p) => p.experience.push({ employer: v.split(/[,\n]/)[0], place: '', dates: '', title: v.split(/[,\n]/).slice(1).join(',').trim(), variants: '', bullets: [] })), 'Saved. Add what you did under Experience.');
  };
  RC.actions['skip-q'] = () => UI.toast('Skipped. It will be here when you want it.');
  RC.actions['links-check'] = () => UI.dialog({
    title: 'Links to check', wide: true,
    body: '<p class="lead-in">These were added to your Profile since you last said which links are yours. Your AI client may have added one. Trust a link only if you know it, and read its address letter by letter.</p><ul class="link-list">' + unchecked().map((u, i) => '<li><label class="check"><input type="checkbox" value="' + esc(u) + '" id="lk-' + i + '"> <code>' + esc(u) + '</code></label>' + (/[^\x21-\x7e]/.test(u) ? '<p class="error-text">This address has letters that can look like others.</p>' : '') + '</li>').join('') + '</ul><p class="error-text" id="lk-error" role="alert"></p>',
    actions: '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Trust ticked links</button>',
    onSubmit: (form) => {
      const yes = [...form.querySelectorAll('input:checked')].map((x) => x.value);
      if (!yes.length) { form.querySelector('#lk-error').textContent = 'Tick a link first, or cancel.'; form.querySelector('input').focus(); return null; }
      const was = trusted().slice();
      const e = RC.change('Trusted ' + RC.count(yes.length, 'link'), () => { RC.state.trustedLinks = was.concat(yes); return () => { RC.state.trustedLinks = was; }; });
      UI.closeDialog(); UI.done(e, 'Trusted ' + RC.count(yes.length, 'link') + '.'); return null;
    }
  });
  RC.actions['entry-up'] = (d) => { const i = Number(d.i); UI.done(save('Reordered ' + (d.key === 'projects' ? 'Projects' : 'Education'), (p) => { const t = p[d.key]; const [x] = t.splice(i, 1); t.splice(i - 1, 0, x); }), 'Moved up.'); };
  /* One form for a project, a course or a record: its fields, and Remove when it exists already. */
  const entryDialog = (o) => UI.dialog({
    title: o.title, wide: true, body: '<div class="grid2">' + o.fields.map((f) => UI.field(f.label, f.rows ? '<textarea class="input" id="' + f.id + '" rows="' + f.rows + '" placeholder="' + esc(f.ph || '') + '">' + esc(f.value || '') + '</textarea>' : '<input class="input" id="' + f.id + '" value="' + esc(f.value || '') + '" placeholder="' + esc(f.ph || '') + '">', { id: f.id, span: f.span, optional: f.optional, hint: f.hint })).join('') + '</div>',
    actions: (o.remove ? '<button type="button" class="btn danger quiet push" id="entry-remove">' + o.removeLabel + '</button>' : '') + '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save</button>',
    onOpen: (form) => { const rm = form.querySelector('#entry-remove'); if (rm) rm.addEventListener('click', () => { const e = o.remove(); if (!e.failed) UI.closeDialog(); UI.done(e); }); },
    onSubmit: (form) => {
      const v = {}; o.fields.forEach((f) => { v[f.id] = form.querySelector('#' + f.id).value.trim(); });
      const bad = o.fields.find((f) => f.need && !v[f.id]); if (bad) return UI.fieldError(form, bad.id, bad.need);
      const e = o.save(v); if (!e.failed) UI.closeDialog(); UI.done(e, 'Profile saved.'); return null;
    }
  });
  RC.actions['project-edit'] = (d) => {
    const x = d.i != null ? projectsAll()[Number(d.i)] : null, n = x && notesFor(x.name);
    entryDialog({
      title: x ? 'Edit ' + x.name : 'Add a project', removeLabel: 'Remove project',
      fields: [{ id: 'e-name', label: 'Project', value: x && x.name, span: true, need: 'Enter the project’s name.' }, { id: 'e-text', label: 'What it is', value: x && x.text, rows: 2, span: true, optional: true, hint: 'One line, for a resume.' }, { id: 'e-notes', label: 'Notes', value: n && n.body, rows: 7, span: true, optional: true, hint: 'Longer detail your AI can draw on. Markdown works.' }],
      save: (v) => save((x ? 'Edited ' : 'Added ') + v['e-name'], (p) => {
        const at = x ? p.projects.findIndex((y) => y.name === x.name) : -1, item = { name: v['e-name'], text: v['e-text'] };
        if (at >= 0) p.projects[at] = item; else if (!x || item.text) p.projects.push(item);
        const k = x ? p.projectNotes.findIndex((y) => y.name === x.name) : -1, note = { name: v['e-name'], body: v['e-notes'] };
        if (k >= 0) { if (note.body) p.projectNotes[k] = note; else p.projectNotes.splice(k, 1); } else if (note.body) p.projectNotes.push(note);
      }),
      remove: x && (() => save('Removed ' + x.name + ' from Projects', (p) => { p.projects = p.projects.filter((y) => y.name !== x.name); p.projectNotes = p.projectNotes.filter((y) => y.name !== x.name); }))
    });
  };
  RC.actions['course-edit'] = (d) => {
    const x = d.i != null ? P().education[Number(d.i)] : null, [course, school] = x ? x.head.split(' — ') : ['', ''];
    entryDialog({
      title: x ? 'Edit ' + course : 'Add a course', removeLabel: 'Remove course',
      fields: [{ id: 'e-name', label: 'Course', value: course, span: true, need: 'Enter the course.' }, { id: 'e-school', label: 'School', value: school, optional: true }, { id: 'e-dates', label: 'Dates', value: x && x.dates, ph: '2016 – 2018', optional: true }, { id: 'e-more', label: 'Extra details', value: x && x.bullets.join('\n'), rows: 4, span: true, optional: true, hint: 'One on each line.' }],
      save: (v) => save((x ? 'Edited ' : 'Added ') + v['e-name'], (p) => { const item = { head: [v['e-name'], v['e-school']].filter(Boolean).join(' — '), dates: v['e-dates'], bullets: v['e-more'].split('\n').map((l) => l.trim()).filter(Boolean) }; if (x) p.education[Number(d.i)] = item; else p.education.push(item); }),
      remove: x && (() => save('Removed ' + course + ' from Education', (p) => p.education.splice(Number(d.i), 1)))
    });
  };
  RC.actions['record-edit'] = (d) => {
    const R = RECORDS[d.kind], x = d.i != null ? P()[R.key][Number(d.i)] : null;
    entryDialog({
      title: x ? R.edit : R.add, removeLabel: 'Remove',
      fields: [{ id: 'e-text', label: R.label, value: x && x.text, rows: 4, span: true, ph: R.ph, need: R.need }, { id: 'e-src', label: R.from, value: x && x.source, span: true, ph: R.fromPh, need: 'Say where it comes from, so you can check it later.' }],
      save: (v) => save((x ? 'Edited ' : 'Added ') + R.one, (p) => { const item = { text: v['e-text'], source: v['e-src'] }; if (x) p[R.key][Number(d.i)] = item; else p[R.key].push(item); }),
      remove: x && (() => save('Removed ' + R.one, (p) => p[R.key].splice(Number(d.i), 1)))
    });
  };
  RC.actions['record-remove'] = (d) => { const R = RECORDS[d.kind]; UI.done(save('Removed ' + R.one, (p) => p[R.key].splice(Number(d.i), 1)), 'Removed from your Profile.'); };
  RC.actions['p-restore'] = (d) => {
    const h = P().history[Number(d.i)];
    UI.confirm('Restore the earlier Profile?', 'This puts back the Profile as it was before “' + esc(h.why) + '”. You can undo it.', 'Restore', () => { UI.done(save('Restored an earlier Profile', () => { const keep = P().history; RC.state.profile = JSON.parse(h.snapshot); RC.state.profile.history = keep; }), 'Earlier Profile restored.'); });
  };
  RC.actions['job-edit'] = (d) => {
    const j = d.i != null ? P().experience[Number(d.i)] : null;
    const input = (id, v, ph) => '<input class="input" id="' + id + '" value="' + esc(v || '') + '" placeholder="' + ph + '">';
    UI.dialog({
      title: j ? 'Edit ' + j.employer : 'Add a job', wide: true,
      body: '<div class="grid2">' + UI.field('Employer', input('j-emp', j && j.employer, 'Company'), { id: 'j-emp' }) + UI.field('Place', input('j-place', j && j.place, 'Melbourne, AU'), { id: 'j-place', optional: true }) + UI.field('Dates', input('j-dates', j && j.dates, '2022 – Present'), { id: 'j-dates' }) + UI.field('Canonical title', input('j-title', j && j.title, 'Software Engineer'), { id: 'j-title' }) + UI.field('Approved variants', input('j-var', j && j.variants, 'Backend Engineer'), { id: 'j-var', span: true, optional: true }) + '</div>',
      actions: (j ? '<button type="button" class="btn danger quiet push" id="j-remove">Remove job</button>' : '') + '<button type="button" class="btn" data-close>Cancel</button><button type="submit" class="btn primary">Save</button>',
      onOpen: (form) => { const rm = form.querySelector('#j-remove'); if (rm) rm.addEventListener('click', () => { const e = save('Removed ' + j.employer + ' from Experience', (p) => p.experience.splice(Number(d.i), 1)); UI.closeDialog(); UI.done(e); }); },
      onSubmit: (form) => {
        const v = (id) => form.querySelector('#' + id).value.trim();
        if (!v('j-emp')) return UI.fieldError(form, 'j-emp', 'Add the employer.');
        const data = { employer: v('j-emp'), place: v('j-place'), dates: v('j-dates'), title: v('j-title'), variants: v('j-var') };
        const e = save((j ? 'Edited ' : 'Added ') + data.employer, (p) => { if (j) Object.assign(p.experience[Number(d.i)], data); else p.experience.push(Object.assign({ bullets: [] }, data)); });
        UI.closeDialog(); UI.done(e, 'Profile saved.');
        return null;
      }
    });
  };
  const pickFile = (accept, done) => { const i = document.createElement('input'); i.type = 'file'; i.accept = accept; i.addEventListener('change', () => i.files[0] && done(i.files[0])); i.click(); };
  RC.actions['cv-attach'] = () => pickFile('.pdf,.docx,.odt,.md,.txt', (f) => { const keep = (text) => UI.done(save('Attached a CV file', (p) => { p.cvFile = f.name; p.cvText = text; }), 'Attached ' + f.name + '.'); if (/\.(md|txt)$/i.test(f.name)) f.text().then(keep); else keep(''); });
  RC.actions['cv-read'] = () => UI.dialog({ title: P().cvFile, wide: true, body: P().cvText ? '<div class="prose">' + RC.md(P().cvText, { headingBase: 3 }) + '</div>' : '<p>The app shows the file’s text here. The prototype can only read .md and .txt files.</p>', actions: '<button type="button" class="btn" data-close>Close</button>' });
  RC.actions['cv-own-download'] = () => { if (P().cvText) RC.download(P().cvFile, P().cvText); else UI.toast('Downloaded ' + P().cvFile + ' (simulated).'); };
  RC.actions['cv-remove'] = () => UI.confirm('Remove ' + esc(P().cvFile) + '?', 'Rolecall’s copy goes. Your own file stays where it is. You can undo this.', 'Remove', () => UI.done(save('Removed the CV file', (p) => { p.cvFile = ''; p.cvText = ''; }), 'Removed.'), true);
  RC.actions['cv-pdf'] = () => UI.toast('Downloaded ' + (RC.state.owner || 'My') + ' Resume.pdf (simulated).');
  RC.actions['cv-download'] = () => RC.download((RC.state.owner || 'My') + ' Resume.md', P().cv);
  RC.actions['cv-import'] = () => pickFile('.txt,.md', (f) => {
    if (f.size > 20 * 1024 * 1024) { UI.toast(f.name + ' is over 20 MB.', null, { error: true }); return; }
    f.text().then((t) => {
      UI.dialog({
        title: 'Review ' + f.name, wide: true,
        body: '<p class="lead-in">Keep only what is true. Saving puts this in your Summary for now (the prototype does not split it into sections).</p><label class="sr" for="imp-t">Imported text</label><textarea class="input prose-input" id="imp-t" rows="14">' + esc(t.slice(0, 8000)) + '</textarea>',
        actions: '<button type="button" class="btn" data-close>Discard</button><button type="submit" class="btn primary">Save to Profile</button>',
        onSubmit: (form) => { const v = form.querySelector('#imp-t').value; const e = save('Imported ' + f.name, (p) => { p.summary = v; p.exists = true; }); UI.closeDialog(); UI.done(e, 'Saved. Check it under Summary.'); }
      });
    });
  });
})(window.RC);
