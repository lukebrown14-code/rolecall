/* How it is going: plain sentences first, figures behind them. No scores, no praise. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;
  const st = { track: '' }, open = new Set();

  const pct = (n) => n == null ? '—' : n + '%';

  function weeks(apps) {
    const t = RC.state.today;
    const monday = D.add(t, -((D.wd(t) + 6) % 7));
    const out = [];
    for (let i = 11; i >= 0; i--) out.push({ start: D.add(monday, -7 * i), n: 0 });
    apps.forEach((a) => {
      const d = RC.sentDay(a); if (!d) return;
      const i = out.findIndex((w) => d >= w.start && d < D.add(w.start, 7));
      if (i > -1) out[i].n++;
    });
    return out;
  }

  /* Drawn in the page's own type, so a narrow window makes the bars thinner and never the words smaller. */
  function chart(list) {
    const max = Math.max(1, ...list.map((w) => w.n)), end = list.length - 1;
    const label = 'Applications sent each week: ' + list.map((w) => D.short(w.start) + ' ' + w.n).join(', ');
    /* The chart is only as tall as its tallest bar needs. */
    return '<div class="weeks" style="--tall:' + Math.min(7.5, max * 1.875) + 'rem" role="img" aria-label="' + esc(label) + '">' + list.map((w, i) => '<div class="wk' + (i === end ? ' current' : '') + '" title="Week of ' + D.short(w.start) + ': ' + w.n + ' sent' + (i === end ? ' so far' : '') + '"><b>' + w.n + '</b><i style="--v:' + (w.n / max).toFixed(3) + '"></i>' +
      (i === end ? '<span class="tick">This week</span>' : i % 2 === 0 && i < end - 1 ? '<span class="tick' + (i % 4 ? ' half' : '') + '">' + D.short(w.start) + '</span>' : '') + '</div>').join('') + '</div>';
  }

  const letGo = (list) => { const n = list.filter((a) => a.status === 'Dismissed' && !RC.wasSent(a)).length; return n ? ' You let ' + RC.word(n) + ' go before applying.' : ''; };
  RC.views.review = (r) => {
    if (r.query.has('track')) st.track = r.query.get('track');
    const s = RC.stats(st.track || null);
    const picker = '<select aria-label="Track" data-change="review-track" data-focus="review-track">' + UI.options([['', 'All Tracks']].concat(RC.state.tracks.map((t) => [t.name, t.name])), st.track) + '</select>';
    if (!RC.state.apps.length) return { title: 'How it’s going', html: UI.viewHead('How it’s going') + UI.empty('Nothing to report yet', 'Figures appear once you have sent an application. Rolecall does not score you.', UI.btn('Add a Lead', 'add', {}, { kind: 'primary', icon: 'plus' })) };

    const tracks = RC.state.tracks.map((t) => Object.assign({ name: t.name }, RC.stats(t.name)));
    const judged = tracks.filter((t) => t.eligible.length >= 5).sort((a, b) => b.rate - a.rate);
    const thin = tracks.filter((t) => t.eligible.length < 5);
    let verdict = '';
    if (judged.length > 1) {
      const [x, y] = judged;
      const close = x.rate - y.rate < 10;
      verdict = (close ? x.name + ' and ' + y.name + ' are too close to call. ' + x.name + ' led to an interview or offer in ' : x.name + ' is doing better: ') + x.responded.length + ' of ' + x.eligible.length + ' (' + x.rate + (close ? '%), ' : '%), against ') + y.name + (close ? ' in ' : '’s ') + y.responded.length + ' of ' + y.eligible.length + ' (' + y.rate + '%).';
      if (thin.length) verdict += ' ' + thin.map((t) => t.name).join(', ') + ' has too few to compare.';
    } else verdict = 'There are not yet two Tracks with enough sent applications to compare.';

    const funnel = ['Lead', 'Draft', 'Applied', 'Interviewing', 'Offer'].map((name) => {
      const ever = s.all.filter((a) => name === 'Lead' ? RC.reached(a, 'Lead') : name === 'Draft' ? (RC.reached(a, 'Draft') || RC.wasSent(a)) : name === 'Applied' ? RC.wasSent(a) : name === 'Interviewing' ? (RC.reached(a, 'Interviewing') || RC.reached(a, 'Offer')) : RC.reached(a, 'Offer')).length;
      return { name, ever, now: s.all.filter((a) => a.status === name).length };
    });
    const top = Math.max(1, funnel[0].ever);

    const ended = s.all.filter((a) => a.status === 'Rejected' || a.status === 'Withdrawn');
    const reasons = {};
    ended.forEach((a) => { const k = a.close_reason ? (RC.CLOSE_REASONS[a.close_reason] || a.close_reason) : 'No reason recorded'; reasons[k] = (reasons[k] || 0) + 1; });
    const gaps = {};
    s.all.forEach((a) => (a.gaps || []).forEach((g) => { gaps[g.name] = (gaps[g.name] || 0) + 1; }));
    const gapRows = Object.entries(gaps).sort((a, b) => b[1] - a[1]).slice(0, 7);
    const wk = weeks(s.all);
    const last8 = wk.slice(-9, -1).reduce((n, w) => n + w.n, 0);
    const days = RC.state.followUpDays;
    const more = (id, label, html) => '<details class="more figures" data-keep="' + id + '"' + (open.has(id) ? ' open' : '') + '><summary data-focus="fig-' + id + '">' + label + '</summary>' + html + '</details>';
    const part = (title, sentence, rest) => '<section class="led"><h2 class="when">' + title + '</h2><div class="what"><p class="say">' + sentence + '</p>' + (rest || '') + '</div></section>';

    /* Nothing sent, or nothing old enough to judge: one honest sentence, and no empty charts. */
    if (!s.eligible.length) return { title: 'How it’s going', html: UI.viewHead('How it’s going', 'What the record shows. Nothing here is a score.', s.sent.length || st.track ? picker : '') + '<div class="review"><p class="statement">' + (s.sent.length ? RC.count(s.sent.length, 'application is', 'applications are') + ' too recent to judge. One counts ' + days + ' days after you send it.' : 'Nothing has been sent yet. This page starts ' + days + ' days after your first application.') + '</p></div>' };

    const ever = (name) => funnel.find((f) => f.name === name).ever, share = Object.entries(reasons).sort((a, b) => b[1] - a[1]);
    return {
      title: 'How it’s going',
      html: UI.viewHead('How it’s going', 'What the record shows. Nothing here is a score.', picker) +
        '<div class="review"><p class="statement">' + (s.eligible.length === 1 ? 'The one application old enough to count ' + (s.responded.length ? 'led' : 'has not led') + ' to an interview or offer.' : '<strong>' + s.responded.length + ' of ' + s.eligible.length + '</strong> applications led to an interview or offer (' + s.rate + '%).') + (s.tooRecent ? ' ' + RC.count(s.tooRecent, 'more is', 'more are') + ' too recent to count.' : '') + '</p>' +
        '<div class="ledger">' +
        part('Each week', 'You sent ' + (last8 / 8).toFixed(1).replace(/\.0$/, '') + ' a week over the last eight full weeks.', chart(wk)) +
        (st.track || tracks.length < 2 ? '' : part('By Track', esc(verdict), more('tracks', 'Show the figures', '<table class="plain-table"><thead><tr><th scope="col">Track</th><th scope="col" class="num">Sent</th><th scope="col" class="num">Counted</th><th scope="col" class="num">Responses</th><th scope="col" class="num">Rate</th></tr></thead><tbody>' + tracks.map((t) => '<tr><th scope="row">' + esc(t.name) + '</th><td class="num">' + t.sent.length + '</td><td class="num">' + t.eligible.length + '</td><td class="num">' + t.responded.length + '</td><td class="num">' + pct(t.rate) + '</td></tr>').join('') + '</tbody></table>'))) +
        part('How far', 'You saved ' + RC.word(ever('Lead')) + ' and sent ' + RC.word(ever('Applied')) + '. ' + (ever('Interviewing') ? (ever('Interviewing') === 1 ? 'One' : 'Of those, ' + RC.word(ever('Interviewing'))) + ' reached an interview' + (ever('Offer') ? ', and ' + RC.word(ever('Offer')) + ' had an offer.' : '. No offers yet.') : 'None has reached an interview yet.') + letGo(s.all), more('far', 'Show each step', '<table class="plain-table"><thead><tr><th scope="col">Status</th><th scope="col" class="num">Ever reached</th><th scope="col" class="num">There now</th></tr></thead><tbody>' + funnel.map((f) => '<tr><th scope="row">' + f.name + '</th><td class="num">' + f.ever + '</td><td class="num">' + f.now + '</td></tr>').join('') + '</tbody></table>')) +
        (ended.length ? part('Why they ended', (ended.length === 1 ? 'One has closed' + (ended[0].close_reason ? ': ' + esc(share[0][0].toLowerCase()) + '.' : ', with no reason recorded.') : 'So far ' + RC.word(ended.length) + ' have closed. ' + (share[0][0] === 'No reason recorded' ? 'Most have no reason recorded.' : 'The most common reason was “' + esc(share[0][0].toLowerCase()) + '”, ' + RC.times(share[0][1]) + '.')), more('ended', 'Show every reason', '<ul class="tally">' + share.map(([k, n]) => '<li><span>' + esc(k) + '</span><strong>' + n + '</strong></li>').join('') + '</ul>') + '<p><a href="#/apps/closed">Read the closed ones</a></p>') : '') +
        (gapRows.length ? part('Gaps', esc(gapRows[0][0]) + (gapRows[0][1] === 1 ? ' came up once' : ' came up most: ' + RC.word(gapRows[0][1]) + ' ads asked for it') + '. Your Profile does not cover it.', more('gaps', 'Show the others', '<ul class="tally">' + gapRows.map(([k, n]) => '<li><a href="#/apps/all?gap=' + encodeURIComponent(k) + (st.track ? '&amp;track=' + encodeURIComponent(st.track) : '') + '">' + esc(k) + '</a><strong>' + n + '</strong></li>').join('') + '</ul>')) : '') +
        '</div></div>',
      after: (main) => main.querySelectorAll('details[data-keep]').forEach((d) => d.addEventListener('toggle', () => { if (d.open) open.add(d.dataset.keep); else open.delete(d.dataset.keep); }))
    };
  };
  RC.actions['review-track'] = (d, el) => { st.track = el.value; RC.clearQuery(); RC.render(); };
})(window.RC);
