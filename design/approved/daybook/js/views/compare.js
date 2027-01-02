/* Compare the live ones: same rows, same pay scale, one line of dates. */
(function (RC) {
  'use strict';
  const esc = RC.esc, icon = RC.icon, UI = RC.ui, D = RC.date;
  const off = new Set();
  let menuOpen = false;

  /* In the order they happen, so what comes after your reply date is on its right. */
  const live = () => RC.state.apps.filter((a) => a.status === 'Offer' || a.status === 'Interviewing').sort((a, b) => dateOf(a).localeCompare(dateOf(b)) || a.company.localeCompare(b.company));
  const dateOf = (a) => { const n = RC.dated(a).find((x) => x.day >= RC.state.today); return n ? n.day + (n.time || '99') : a.next_step ? a.next_step.at : '9'; };

  const offers = (a) => {
    const jd = String(a.documents.jd || '');
    const part = jd.split(/^## What we offer\s*$/m)[1];
    return part ? part.split(/^## /m)[0].split('\n').map((l) => l.replace(/^- /, '').trim()).filter(Boolean) : [];
  };
  const noteLines = (a) => String(a.documents.notes || '').split('\n').map((l) => l.trim()).filter((l) => l && !/^#/.test(l)).map((l) => l.replace(/^- /, ''));

  /* The reply date splits the page: what you will know before it, and what comes too late. */
  function split(list) {
    const offer = list.find((a) => a.status === 'Offer' && a.next_step && a.next_step.at.slice(0, 10) >= RC.state.today);
    if (!offer) return null;
    const day = offer.next_step.at.slice(0, 10), of = (a) => dateOf(a).slice(0, 10);
    const by = list.filter((a) => a === offer || (of(a).length === 10 && of(a) <= day)), after = list.filter((a) => !by.includes(a) && of(a).length === 10), none = list.filter((a) => !by.includes(a) && !after.includes(a));
    return { offer, day, by, after, none, start: after[0] || none[0] };
  }
  RC.views.compare = () => {
    const all = live();
    const list = all.filter((a) => !off.has(a.key)), s = split(list), at = (a) => s && a === s.start ? ' class="after-reply"' : '';
    if (!all.length) return { title: 'Compare', html: UI.viewHead('Compare') + UI.empty('Nothing live to compare', 'Offers and interviews appear side by side here.', '<a class="btn" href="#/apps/all">All applications</a>') };
    const lows = list.map((a) => a.pay_min || a.pay_max).filter((v) => v && v > 5000);
    const highs = list.map((a) => Math.max(a.pay_max || a.pay_min || 0, a.offer_pay || 0)).filter((v) => v && v > 5000);
    const offered = list.find((a) => a.offer_pay), noted = list.find((a) => RC.offerInNote(a));
    const lo = Math.floor((Math.min(...lows) - 8000) / 10000) * 10000, hi = Math.ceil((Math.max(...highs) + 8000) / 10000) * 10000;
    const x = (v) => Math.max(0, Math.min(100, (v - lo) / (hi - lo) * 100)).toFixed(1);
    const line = offered ? '<b style="left:' + x(offered.offer_pay) + '%"></b>' : '';
    const bar = (a) => {
      const o = a.offer_pay ? '<span class="pay-figure" tabindex="-1" data-focus="paid-' + a.key + '">$' + a.offer_pay.toLocaleString('en-AU') + '</span>' : '', said = o ? '<span class="sub-line">Offered. The ad said ' + esc(RC.pay(a, true)) + '</span>' : '';
      if (!a.pay_min && !a.pay_max) return o + said || '<span class="muted">Not stated</span>';
      if ((a.pay_unit || 'year') !== 'year') return o + said + esc(RC.pay(a)) + '<span class="sub-line">Not on the yearly scale</span>';
      const min = a.pay_min || a.pay_max, max = a.pay_max || a.pay_min;
      const n = RC.offerInNote(a), most = offered && a !== offered ? (min > offered.offer_pay ? 'All above the offer' : max < offered.offer_pay ? 'All below the offer' : 'Tops out $' + Math.round((max - offered.offer_pay) / 1000) + 'k above the offer') : '';
      return (o || '<span class="pay-figure">' + esc(RC.pay(a, true)) + '</span>') + '<span class="pay-scale" aria-hidden="true"><i style="left:' + x(min) + '%;width:' + Math.max(1.5, x(max) - x(min)).toFixed(1) + '%"></i>' + line + '</span>' + said + (most ? '<span class="sub-line">' + most + '</span>' : '') + (n ? '<span class="cell-do">' + UI.btn('Record $' + n.pay.toLocaleString('en-AU'), 'use-offer', { key: a.key }, { kind: 'small', focus: 'use-offer' }) + '<span class="sub-line">from your note</span></span>' : '');
    };
    const row = (label, fn, cls) => '<tr class="' + (cls || '') + '"><th scope="row">' + label + '</th>' + list.map((a) => '<td' + at(a) + '>' + fn(a) + '</td>').join('') + '</tr>';
    const table = list.length ? '<div class="table-wrap" data-scroll="compare"><table class="compare" style="--n:' + list.length + '"><caption class="sr">Live applications side by side</caption><thead>' + (s ? '<tr class="when-row"><td></td><th scope="colgroup" colspan="' + s.by.length + '">Before ' + esc(s.offer.company) + ' needs your reply, ' + D.withDay(s.day) + '</th>' + (s.after.length ? '<th scope="colgroup" class="after-reply" colspan="' + s.after.length + '">After your reply</th>' : '') + (s.none.length ? '<th scope="colgroup"' + (s.after.length ? '' : ' class="after-reply"') + ' colspan="' + s.none.length + '">No date</th>' : '') + '</tr>' : '') + '<tr class="names"><td></td>' +
      list.map((a) => '<th scope="col"' + at(a) + '><a href="' + UI.url(a) + '">' + esc(a.company) + '</a><span>' + esc(a.title) + '</span></th>').join('') + '</tr></thead><tbody>' +
      row('Status', (a) => UI.status(a)) +
      row('Next', (a) => { const n = RC.nextDated(a); if (n) return '<strong>' + (n.day === RC.state.today ? 'Today' : D.withDay(n.day)) + (n.time ? ', ' + n.time : '') + '</strong><span class="sub-line">' + esc(n.title) + '</span>' + (a.status === 'Offer' ? '<span class="cell-do">' + UI.btn('Record your reply', 'move', { key: a.key, reply: 1 }, { kind: 'small', focus: 'cr-' + a.key }) + '</span>' : ''); return a.next_step ? '<strong class="late">' + D.withDay(a.next_step.at.slice(0, 10)) + '</strong><span class="sub-line">Overdue: ' + esc(a.next_step.what) + '</span>' : '<span class="muted">Nothing booked</span>'; }) +
      row('Pay a year<span class="sub-line">$' + lo / 1000 + 'k to $' + hi / 1000 + 'k</span>', bar, 'pay-row') +
      row('Where', (a) => esc(a.location || '—') + '<span class="sub-line">' + esc(a.arrangement || '') + '</span>') +
      row('Fit', (a) => UI.fit(a)) +
      row('Interest', (a) => UI.interestSelect(a, true)) +
      row('The ad offers', (a) => offers(a).length ? '<ul>' + offers(a).filter((o) => !/^The process/.test(o)).map((o) => '<li>' + esc(o) + '</li>').join('') + '</ul>' : '<span class="muted">Nothing listed</span>') +
      row('Gaps', (a) => a.gaps.length ? '<ul>' + a.gaps.map((g) => '<li>' + esc(g.name) + '</li>').join('') + '</ul>' : '<span class="muted">None recorded</span>') +
      row('Your notes', (a) => { const l = noteLines(a); return l.length ? '<ul class="notes-cell">' + l.map((n) => '<li>' + RC.esc(n) + '</li>').join('') + '</ul>' : '<span class="muted">None</span>'; }, 'notes-row') +
      '</tbody></table></div>' : UI.empty('Nothing chosen', 'Choose at least one from the list above.');

    return {
      title: 'Compare',
      cls: 'fill',
      html: '<a class="back page-back" href="#/apps/talking">' + icon('back') + 'Interviews & offers</a>' + UI.viewHead('Compare', '',
        '<span class="more-right" role="status"></span><details class="menu cols right" data-menu><summary class="btn small" data-focus="choose">Showing ' + list.length + ' of ' + all.length + ' ' + icon('chevron') + '</summary><fieldset><legend class="sr">Which to compare</legend>' + all.map((a) => '<label class="check"><input type="checkbox" data-change="compare-toggle" data-key="' + a.key + '" data-focus="cmp-' + a.key + '"' + (off.has(a.key) ? '' : ' checked') + '> ' + esc(a.company) + '</label>').join('') + '</fieldset></details>') +
        table,
      after: (main) => { const m = main.querySelector('details.cols'); if (menuOpen) m.open = true; m.addEventListener('toggle', () => { menuOpen = m.open; });
        const say = main.querySelector('.more-right');
        UI.sideways(main.querySelector('.table-wrap'), 'Applications side by side', (w) => { const edge = w.getBoundingClientRect().right, n = Array.from(w.querySelectorAll('.names th')).filter((c) => c.getBoundingClientRect().right > edge + 24).length, t = n ? n + ' more to the right' : ''; if (say.textContent !== t) say.textContent = t; }); }
    };
  };
  RC.actions['compare-toggle'] = (d, el) => { if (el.checked) off.delete(d.key); else off.add(d.key); RC.render(); };
})(window.RC);
