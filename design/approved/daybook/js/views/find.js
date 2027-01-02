/* Search: one page, results as you type. Names, people, your notes, interviews and ads, and Rolecall's own pages. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui;

  const FIELDS = [
    ['Company', (a) => a.company], ['Title', (a) => a.title], ['Person', (a) => a.contacts.map((c) => c.name + ', ' + c.role).join('; ')],
    ['Status', (a) => a.status],
    ['Your note', (a) => (a.documents.notes || '').replace(/^# Notes\s*/, '').replace(/\n+/g, ' ')],
    ['Interview', (a) => a.events.map((e) => [e.title, e.outcome, e.place].filter(Boolean).join('. ')).join('; ')],
    ['Close reason', (a) => a.close_reason ? (RC.CLOSE_REASONS[a.close_reason] || a.close_reason) : ''],
    ['Gap', (a) => (a.gaps || []).map((g) => g.name + ': ' + g.detail).join('. ')], ['Fit', (a) => a.fit_evidence],
    ['Place', (a) => a.location], ['The ad', (a) => (a.documents.jd || a.about || '').replace(/[#*]+/g, '').replace(/\n+/g, ' ')]
  ];

  const STATUS = 3;

  /* Ranked: a hit in the name beats one in your notes, which beats one in an ad. */
  RC.ui.search = (q, limit) => {
    const words = UI.words(q);
    if (!words.length) return [];
    const out = [];
    RC.state.apps.forEach((a) => {
      const texts = FIELDS.map((f) => f[1](a) || ''), flat = texts.map(UI.plain);
      const where = words.map((w) => flat.findIndex((t) => UI.wordAt(t, w) > -1));
      if (where.includes(-1)) return;
      /* Ranked by the furthest place it had to look, and shown with the passage that holds most of the words. */
      const rank = Math.max(...where);
      const hits = flat.map((t, i) => [i, i < 2 || i === STATUS ? 0 : words.filter((w) => UI.wordAt(t, w) > -1).length]).sort((x, y) => y[1] - x[1])[0];
      out.push({ a, rank, field: FIELDS[hits[0]][0], hit: rank < 2 || !hits[1] ? '' : UI.snippet(texts[hits[0]], words) });
    });
    out.sort((x, y) => x.rank - y.rank || x.a.company.localeCompare(y.a.company));
    return limit ? out.slice(0, limit) : out;
  };

  /* Pages that a search for a word like "backup" should lead to. */
  const PAGES = [
    ['Today', '#/today', 'today agenda due late'], ['Leads', '#/leads', 'leads decide shortlist dismiss'], ['Dismissed Leads', '#/leads/dismissed', 'dismissed restore'], ['Filtered Leads', '#/leads/filtered', 'filtered search rule'],
    ['Preparing', '#/apps/preparing', 'preparing draft resume cover letter documents'], ['Waiting to hear', '#/apps/waiting', 'waiting follow up applied silence'], ['Interviews & offers', '#/apps/talking', 'interviews offers'], ['Closed applications', '#/apps/closed', 'closed rejected withdrawn'],
    ['Compare', '#/compare', 'compare offers pay side by side'], ['How it’s going', '#/review', 'review response rate tracks statistics gaps'],
    ['Profile', '#/profile', 'profile experience achievements skills resume facts'], ['Reusable answers', '#/profile/answers', 'answers forms notice period visa work rights'], ['Never claim', '#/profile/never-claim', 'never claim writing rules phrasing'], ['Private notes', '#/profile/private', 'private notes context'], ['Skills', '#/profile/skills', 'key technical skills'], ['Projects', '#/profile/projects', 'projects notes'], ['Education', '#/profile/education', 'education degree course'],
    ['About your AI', '#/settings/ai', 'ai uses reads profile facts settings skip private'], ['Job search settings', '#/settings/job-search', 'places remote salary visa'], ['Job boards', '#/settings/boards', 'job boards sources'], ['What your AI client may change', '#/settings/guardrails', 'ai client guardrails block allow ask'], ['Connect an AI client', '#/settings/connect', 'connect ai client mcp claude codex'],
    ['Appearance', '#/settings/appearance', 'appearance theme dark light text size'], ['Reminders', '#/settings/reminders', 'reminders alerts follow up days warn expires expiry'], ['Backup and export', '#/settings/backup', 'backup back up export restore copy zip private'], ['Updates', '#/settings/updates', 'updates update version release new'], ['Folders and editor', '#/settings/folders', 'folders downloads workspace editor switch'], ['Document limits', '#/settings/documents', 'document limits pages words pdf pandoc typst'], ['Tracks', '#/settings/tracks', 'tracks roles titles'], ['Help', '#/help', 'help words meaning']
  ];
  const pagesFor = (q) => PAGES.filter((p) => q.length > 1 && q.split(/\s+/).every((w) => (p[0] + ' ' + p[2]).toLowerCase().split(/\s+/).some((t) => t.startsWith(w)))).slice(0, 4);

  const resultRow = (x) => '<li data-row data-key="' + x.a.key + '" data-href="' + UI.url(x.a) + '"><span class="r-main"><a href="' + UI.url(x.a) + '" data-rowfocus data-focus="sr-' + x.a.key + '">' + esc(x.a.company) + '</a><span>' + esc(x.a.title) + '</span></span>' + UI.status(x.a) + (x.hit ? '<span class="r-hit"><em>' + x.field + '</em> ' + x.hit + '</span>' : '') + '</li>';

  RC.actions.find = () => RC.go('#/search');

  let q = '';
  const paged = { page: 1 };
  UI.pagers.search = () => paged;
  RC.views.search = (r) => {
    if (r.query.has('q')) q = r.query.get('q');
    const t = q.trim(), found = RC.ui.search(t), pages = pagesFor(t.toLowerCase());
    const top = found.filter((x) => x.rank < 4), rest = found.filter((x) => x.rank >= 4);
    const all = top.concat(rest), page = UI.pageOf(paged, all.length), here = all.slice(page.from, page.to);
    const list = (title, l) => { const rows = l.filter((x) => here.includes(x)); return rows.length ? '<section class="result-group"><h2>' + title + ' <span class="count">' + l.length + '</span></h2><ul class="results">' + rows.map(resultRow).join('') + '</ul></section>' : ''; };
    return {
      title: 'Search',
      keys: top.concat(rest).map((x) => x.a.key),
      html: UI.viewHead('Search') +
        '<div class="search-page" role="search"><div class="search-box big">' + icon('search') + '<input type="search" value="' + esc(q) + '" aria-label="Search names, people, your notes, interviews and ads" placeholder="A company, a person, or something you noted" data-input="search-q" data-focus="search-q" autocomplete="off" spellcheck="false"></div>' +
        '<p class="count-line" role="status">' + (t ? found.length ? RC.plural(found.length, 'match', 'matches') : 'Nothing found' : '') + '</p></div>' +
        '<div class="search-body">' + (!t ? '<p class="muted">Looks through every application, open and closed: names, people, your notes, interviews, gaps, places and the ads you saved.</p>' :
          (pages.length ? '<section class="result-group"><h2>In Rolecall</h2><ul class="page-hits">' + pages.map((p) => '<li><a href="' + p[1] + '">' + esc(p[0]) + '</a></li>').join('') + '</ul></section>' : '') +
          list(rest.length && top.length ? 'By name' : 'Matches', top.length ? top : rest) + (top.length ? list('Mentioned in notes, interviews and ads', rest) : '') + UI.pages(page, 'search') +
          (!found.length && !pages.length ? UI.empty('Nothing matches “' + t + '”', 'Try one word, a first name, or a place.', RC.state.apps.length ? UI.btn('Clear', 'search-clear', {}, {}) : UI.btn('Add a Lead', 'add', {}, { kind: 'primary', icon: 'plus' })) : '')) + '</div>',
      after: (main, first) => { if (first && !(document.activeElement && document.activeElement.closest('.results'))) { const i = main.querySelector('input[type=search]'); i.focus(); i.select(); } }
    };
  };
  RC.actions['search-q'] = (d, el) => { q = el.value; paged.page = 1; if (RC.route().query.has('q')) RC.clearQuery(); RC.render(); };
  RC.actions['search-clear'] = () => { q = ''; RC.clearQuery(); RC.render(); document.querySelector('#main input[type=search]').focus(); };
})(window.RC);
